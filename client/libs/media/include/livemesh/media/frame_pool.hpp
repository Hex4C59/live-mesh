#pragma once

#include <atomic>
#include <cassert>
#include <cstddef>
#include <cstdint>
#include <functional>
#include <limits>
#include <memory>
#include <stdexcept>
#include <vector>

namespace livemesh::media {

// Pre-allocated bounded object pool using a lock-free tagged index Treiber stack.
// Zero heap allocations in Acquire()/Release() hot paths.
template <typename T>
class FramePool {
public:
    using InitFn = std::function<void(T&)>;

    explicit FramePool(std::size_t capacity, InitFn init_fn = nullptr)
        : capacity_(capacity), slots_(capacity), next_(capacity) {
        if (capacity == 0 || capacity > 65535) {
            throw std::invalid_argument("FramePool capacity must be in [1, 65535]");
        }
        for (std::size_t i = 0; i < capacity_; ++i) {
            if (init_fn) {
                init_fn(slots_[i]);
            }
            next_[i].store((i + 1 < capacity_) ? static_cast<std::uint32_t>(i + 1) : kNullIndex,
                           std::memory_order_relaxed);
        }
        head_.store(Pack(0, 0), std::memory_order_release);
    }

    FramePool(const FramePool&) = delete;
    FramePool& operator=(const FramePool&) = delete;

    T* Acquire() {
        std::uint64_t old_head = head_.load(std::memory_order_acquire);
        while (true) {
            const std::uint32_t idx = UnpackIndex(old_head);
            if (idx == kNullIndex) {
                alloc_misses_.fetch_add(1, std::memory_order_relaxed);
                return nullptr;
            }
            // A losing concurrent Acquire may still read this link while the
            // slot is recycled. The tagged head prevents accepting a stale link;
            // making links atomic also prevents a data race on that read.
            const std::uint32_t next_idx = next_[idx].load(std::memory_order_relaxed);
            const std::uint64_t new_head = Pack(next_idx, UnpackTag(old_head) + 1);
            if (head_.compare_exchange_weak(
                    old_head, new_head, std::memory_order_acq_rel, std::memory_order_acquire)) {
                in_use_.fetch_add(1, std::memory_order_relaxed);
                return &slots_[idx];
            }
        }
    }

    void Release(T* item) {
        if (!item) {
            return;
        }
        const std::ptrdiff_t diff = item - slots_.data();
        assert(diff >= 0 && static_cast<std::size_t>(diff) < capacity_);
        const auto idx = static_cast<std::uint32_t>(diff);

        std::uint64_t old_head = head_.load(std::memory_order_acquire);
        while (true) {
            next_[idx].store(UnpackIndex(old_head), std::memory_order_relaxed);
            const std::uint64_t new_head = Pack(idx, UnpackTag(old_head) + 1);
            if (head_.compare_exchange_weak(
                    old_head, new_head, std::memory_order_acq_rel, std::memory_order_acquire)) {
                in_use_.fetch_sub(1, std::memory_order_relaxed);
                return;
            }
        }
    }

    std::size_t capacity() const { return capacity_; }
    std::size_t in_use() const { return in_use_.load(std::memory_order_acquire); }
    std::uint64_t alloc_misses() const { return alloc_misses_.load(std::memory_order_relaxed); }

private:
    static constexpr std::uint32_t kNullIndex = std::numeric_limits<std::uint32_t>::max();

    static std::uint64_t Pack(std::uint32_t index, std::uint32_t tag) {
        return (static_cast<std::uint64_t>(tag) << 32) | static_cast<std::uint64_t>(index);
    }
    static std::uint32_t UnpackIndex(std::uint64_t packed) {
        return static_cast<std::uint32_t>(packed & 0xFFFFFFFFULL);
    }
    static std::uint32_t UnpackTag(std::uint64_t packed) {
        return static_cast<std::uint32_t>(packed >> 32);
    }

    std::size_t capacity_;
    std::vector<T> slots_;
    std::vector<std::atomic<std::uint32_t>> next_;
    std::atomic<std::uint64_t> head_{0};
    std::atomic<std::size_t> in_use_{0};
    std::atomic<std::uint64_t> alloc_misses_{0};
};

// Bounded lock-free ring queue (Vyukov sequence algorithm) supporting
// race-free Drop-Oldest backpressure when consumer lags behind producer.
template <typename T>
class BoundedFrameQueue {
public:
    explicit BoundedFrameQueue(std::size_t min_capacity) {
        if (min_capacity < 2) {
            min_capacity = 2;
        }
        std::size_t cap = 1;
        while (cap < min_capacity) {
            cap <<= 1;
        }
        capacity_ = cap;
        mask_ = cap - 1;
        cells_ = std::make_unique<Cell[]>(capacity_);
        for (std::size_t i = 0; i < capacity_; ++i) {
            cells_[i].seq.store(i, std::memory_order_relaxed);
            cells_[i].data = nullptr;
        }
    }

    BoundedFrameQueue(const BoundedFrameQueue&) = delete;
    BoundedFrameQueue& operator=(const BoundedFrameQueue&) = delete;

    bool TryPush(T* item) {
        Cell* cell = nullptr;
        std::size_t pos = enqueue_pos_.load(std::memory_order_relaxed);
        while (true) {
            cell = &cells_[pos & mask_];
            const std::size_t seq = cell->seq.load(std::memory_order_acquire);
            const auto diff = static_cast<std::ptrdiff_t>(seq) - static_cast<std::ptrdiff_t>(pos);
            if (diff == 0) {
                if (enqueue_pos_.compare_exchange_weak(pos, pos + 1, std::memory_order_relaxed)) {
                    break;
                }
            } else if (diff < 0) {
                return false;  // Full
            } else {
                pos = enqueue_pos_.load(std::memory_order_relaxed);
            }
        }
        cell->data = item;
        cell->seq.store(pos + 1, std::memory_order_release);
        return true;
    }

    bool TryPop(T*& out) {
        Cell* cell = nullptr;
        std::size_t pos = dequeue_pos_.load(std::memory_order_relaxed);
        while (true) {
            cell = &cells_[pos & mask_];
            const std::size_t seq = cell->seq.load(std::memory_order_acquire);
            const auto diff =
                static_cast<std::ptrdiff_t>(seq) - static_cast<std::ptrdiff_t>(pos + 1);
            if (diff == 0) {
                if (dequeue_pos_.compare_exchange_weak(pos, pos + 1, std::memory_order_relaxed)) {
                    break;
                }
            } else if (diff < 0) {
                return false;  // Empty
            } else {
                pos = dequeue_pos_.load(std::memory_order_relaxed);
            }
        }
        out = cell->data;
        cell->data = nullptr;
        cell->seq.store(pos + mask_ + 1, std::memory_order_release);
        return true;
    }

    // Attempts to push; if full, pops the oldest element into `dropped` and retries.
    // Returns true if `item` was enqueued.
    bool PushDropOldest(T* item, T*& dropped) {
        dropped = nullptr;
        if (TryPush(item)) {
            return true;
        }
        T* evicted = nullptr;
        if (TryPop(evicted)) {
            dropped = evicted;
        }
        return TryPush(item);
    }

    std::size_t capacity() const { return capacity_; }

    std::size_t size_approx() const {
        const std::size_t enq = enqueue_pos_.load(std::memory_order_acquire);
        const std::size_t deq = dequeue_pos_.load(std::memory_order_acquire);
        return (enq >= deq) ? (enq - deq) : 0;
    }

private:
    struct Cell {
        std::atomic<std::size_t> seq{0};
        T* data = nullptr;
    };

    std::size_t capacity_ = 0;
    std::size_t mask_ = 0;
    std::unique_ptr<Cell[]> cells_;
    alignas(64) std::atomic<std::size_t> enqueue_pos_{0};
    alignas(64) std::atomic<std::size_t> dequeue_pos_{0};
};

}  // namespace livemesh::media
