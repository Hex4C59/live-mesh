#include "livemesh/media/renderer.hpp"

#include <windows.h>

#include <array>
#include <chrono>
#include <cmath>
#include <cstdio>
#include <future>
#include <limits>
#include <system_error>
#include <utility>

namespace livemesh::media {
namespace {

std::wstring Utf8ToWide(const std::string& utf8) {
    if (utf8.empty()) return {};
    const int needed =
        MultiByteToWideChar(CP_UTF8, 0, utf8.data(), static_cast<int>(utf8.size()), nullptr, 0);
    if (needed <= 0) return {};
    std::wstring out(static_cast<std::size_t>(needed), L'\0');
    MultiByteToWideChar(CP_UTF8, 0, utf8.data(), static_cast<int>(utf8.size()), out.data(), needed);
    return out;
}

bool IsPackedBgra32(const VideoFrame& frame, std::uint32_t stride) {
    return frame.format == PixelFormat::kBgra32 && frame.width != 0 && frame.height != 0 &&
           frame.height <= static_cast<std::uint32_t>((std::numeric_limits<LONG>::max)()) &&
           stride == static_cast<std::uint64_t>(frame.width) * 4 &&
           frame.data.size() / stride >= frame.height;
}

struct ReturnFrame {
    FramePool<VideoFrame>* pool = nullptr;
    void operator()(VideoFrame* frame) const { pool->Release(frame); }
};
using PooledFrame = std::unique_ptr<VideoFrame, ReturnFrame>;

struct FrameSlot {
    VideoFrame copy;  // Reused only by the existing non-owning C2/C3 path.
    PooledFrame pooled;
    bool has_copy = false;

    const VideoFrame* Get() const { return pooled ? pooled.get() : has_copy ? &copy : nullptr; }
    void Clear() {
        pooled.reset();
        has_copy = false;
    }
};

class Win32PreviewRenderer final : public IVideoRenderer {
public:
    explicit Win32PreviewRenderer(std::string base_title)
        : base_title_(std::move(base_title)) {}

    ~Win32PreviewRenderer() override { Stop(); }

    MediaStatus Start() override {
        Stop();
        wake_.reset(CreateEventW(nullptr, FALSE, FALSE, nullptr));
        if (!wake_) {
            return MediaStatus::Error(MediaErrorCode::kPlatformError,
                                      "failed to create Win32 preview wake event");
        }

        std::promise<bool> ready;
        auto created = ready.get_future();
        try {
            ui_thread_ = std::thread([this, ready = std::move(ready)]() mutable {
                RunWindowLoop(ready);
            });
        } catch (const std::system_error&) {
            Stop();
            return MediaStatus::Error(MediaErrorCode::kPlatformError,
                                      "failed to start Win32 preview thread");
        }
        if (!created.get()) {
            Stop();
            return MediaStatus::Error(MediaErrorCode::kPlatformError,
                                      "failed to create Win32 preview window");
        }
        return MediaStatus::Ok();
    }

    void Render(const VideoFrame& frame, const PreviewStats& stats) override {
        // Legacy callers supply contiguous pixels; stride was not read here.
        if (frame.width > (std::numeric_limits<std::uint32_t>::max)() / 4 ||
            !IsPackedBgra32(frame, frame.width * 4)) return;
        std::lock_guard<std::mutex> lock(frame_mu_);
        if (IsClosed()) return;
        CountReplacement();
        pending_.copy = frame;
        pending_.pooled.reset();
        pending_.has_copy = true;
        WakeForPaint(stats);
    }

    bool RenderPooled(VideoFrame* frame, FramePool<VideoFrame>& pool,
                      const PreviewStats& stats) override {
        PooledFrame owned(frame, ReturnFrame{&pool});
        if (!owned || !IsPackedBgra32(*owned, owned->stride)) return false;
        std::lock_guard<std::mutex> lock(frame_mu_);
        if (IsClosed()) return false;
        CountReplacement();
        pending_.pooled = std::move(owned);
        pending_.has_copy = false;
        return WakeForPaint(stats);
    }

    RenderCounters GetRenderCounters() const override {
        std::lock_guard<std::mutex> lock(frame_mu_);
        return counters_;
    }

    bool IsClosed() const override { return closed_.load(std::memory_order_acquire); }

    void Stop() override {
        {
            std::lock_guard<std::mutex> lock(frame_mu_);
            closed_.store(true, std::memory_order_release);
            if (wake_) SetEvent(wake_.get());
        }
        if (ui_thread_.joinable()) ui_thread_.join();
        wake_.reset();
    }

private:
    void CountReplacement() {
        if (pending_.Get()) ++counters_.discarded;
    }

    bool WakeForPaint(const PreviewStats& stats) {
        const auto now = std::chrono::steady_clock::now();
        if (now - last_title_update_ >= std::chrono::milliseconds(250)) {
            last_title_update_ = now;
            const float db = (stats.audio_rms > 1e-6f) ? (20.0f * std::log10(stats.audio_rms)) : -96.0f;
            std::snprintf(title_.data(), title_.size(),
                          "%s | %s %ux%u %.1f/%.1ffps drop=%llu | %s %.1fdB%s",
                          base_title_.c_str(), stats.video_source.c_str(), stats.width,
                          stats.height, stats.video_capture_fps, stats.video_render_fps,
                          static_cast<unsigned long long>(stats.video_dropped + counters_.discarded),
                          stats.audio_source.c_str(), static_cast<double>(db),
                          stats.muted ? " [MUTED]" : "");
            title_dirty_ = true;
        }
        // At most one outstanding wake, independent of the producer's rate.
        if (paint_pending_) return true;
        if (!SetEvent(wake_.get())) {
            pending_.Clear();
            return false;
        }
        paint_pending_ = true;
        return true;
    }

    static LRESULT CALLBACK WindowProc(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
        auto* self = reinterpret_cast<Win32PreviewRenderer*>(GetWindowLongPtrW(hwnd, GWLP_USERDATA));
        switch (msg) {
            case WM_NCCREATE: {
                auto* cs = reinterpret_cast<CREATESTRUCTW*>(lp);
                SetWindowLongPtrW(hwnd, GWLP_USERDATA,
                                  reinterpret_cast<LONG_PTR>(cs->lpCreateParams));
                return DefWindowProcW(hwnd, msg, wp, lp);
            }
            case WM_PAINT: {
                PAINTSTRUCT ps;
                HDC hdc = BeginPaint(hwnd, &ps);
                if (self) self->Paint(hwnd, hdc);
                EndPaint(hwnd, &ps);
                return 0;
            }
            case WM_CLOSE:
                DestroyWindow(hwnd);
                return 0;
            case WM_DESTROY:
                if (self) self->CloseFrameDelivery();
                PostQuitMessage(0);
                return 0;
            default:
                return DefWindowProcW(hwnd, msg, wp, lp);
        }
    }

    void CloseFrameDelivery() {
        std::lock_guard<std::mutex> lock(frame_mu_);
        CountReplacement();
        pending_.Clear();
        displayed_.Clear();
        paint_pending_ = false;
        title_dirty_ = false;
        closed_.store(true, std::memory_order_release);
    }

    void Paint(HWND hwnd, HDC hdc) {
        bool new_frame = false;
        {
            std::lock_guard<std::mutex> lock(frame_mu_);
            if (IsClosed()) return;
            if (pending_.Get()) {
                std::swap(pending_, displayed_);
                pending_.Clear();  // The formerly displayed pooled frame is no longer used.
                new_frame = true;
            }
            paint_pending_ = false;
        }

        // Only this window thread accesses the displayed slot after the swap.
        // GDI reads the pooled pixels directly, without holding the handoff lock.
        const auto* frame = displayed_.Get();
        const bool painted = Draw(hwnd, hdc, frame);
        if (!new_frame) return;
        const auto painted_at = std::chrono::steady_clock::now();
        std::lock_guard<std::mutex> lock(frame_mu_);
        if (!painted) {
            ++counters_.discarded;
            displayed_.Clear();
            return;
        }
        counters_.last_presentation = painted_at;
        counters_.last_pts_us = frame->pts_us;
        if (++counters_.presented == 1) counters_.first_presentation = painted_at;
    }

    static bool Draw(HWND hwnd, HDC hdc, const VideoFrame* frame) {
        RECT rc{};
        GetClientRect(hwnd, &rc);
        const int dst_w = rc.right - rc.left;
        const int dst_h = rc.bottom - rc.top;
        if (dst_w <= 0 || dst_h <= 0) return false;
        if (!frame) {
            FillRect(hdc, &rc, static_cast<HBRUSH>(GetStockObject(BLACK_BRUSH)));
            return false;
        }

        BITMAPINFO bmi{};
        bmi.bmiHeader.biSize = sizeof(BITMAPINFOHEADER);
        bmi.bmiHeader.biWidth = static_cast<LONG>(frame->width);
        bmi.bmiHeader.biHeight = -static_cast<LONG>(frame->height);  // Top-down BGRA32
        bmi.bmiHeader.biPlanes = 1;
        bmi.bmiHeader.biBitCount = 32;
        bmi.bmiHeader.biCompression = BI_RGB;

        SetStretchBltMode(hdc, COLORONCOLOR);
        const int lines = StretchDIBits(hdc, 0, 0, dst_w, dst_h, 0, 0, static_cast<int>(frame->width),
                                        static_cast<int>(frame->height), frame->data.data(), &bmi,
                                        DIB_RGB_COLORS, SRCCOPY);
        return lines != 0 && lines != static_cast<int>(GDI_ERROR);
    }

    void Present(HWND hwnd) {
        std::array<char, 256> title{};
        {
            std::lock_guard<std::mutex> lock(frame_mu_);
            if (title_dirty_) {
                title = title_;
                title_dirty_ = false;
            }
        }
        if (title[0] != '\0') SetWindowTextW(hwnd, Utf8ToWide(title.data()).c_str());
        InvalidateRect(hwnd, nullptr, FALSE);
    }

    void RunWindowLoop(std::promise<bool>& ready) {
        const HINSTANCE hinst = GetModuleHandleW(nullptr);
        constexpr wchar_t kClassName[] = L"LiveMeshPreviewWindowClass";

        WNDCLASSEXW wc{};
        wc.cbSize = sizeof(WNDCLASSEXW);
        wc.lpfnWndProc = WindowProc;
        wc.hInstance = hinst;
        wc.hCursor = LoadCursorW(nullptr, MAKEINTRESOURCEW(32512));
        wc.lpszClassName = kClassName;
        RegisterClassExW(&wc);  // Multiple renderers can share the class.

        const std::wstring wtitle = Utf8ToWide(base_title_);
        HWND hwnd = CreateWindowExW(0, kClassName, wtitle.c_str(), WS_OVERLAPPEDWINDOW,
                                    CW_USEDEFAULT, CW_USEDEFAULT, 800, 480, nullptr, nullptr, hinst,
                                    this);
        if (hwnd) {
            {
                std::lock_guard<std::mutex> lock(frame_mu_);
                last_title_update_ = {};
                counters_ = {};
                closed_.store(false, std::memory_order_release);
            }
            ShowWindow(hwnd, SW_SHOW);
            UpdateWindow(hwnd);
        }
        ready.set_value(hwnd != nullptr);
        if (!hwnd) return;

        HANDLE event = wake_.get();
        while (!IsClosed()) {
            const DWORD result = MsgWaitForMultipleObjectsEx(1, &event, INFINITE, QS_ALLINPUT,
                                                             MWMO_INPUTAVAILABLE);
            if (result == WAIT_FAILED || IsClosed()) break;
            if (result == WAIT_OBJECT_0) Present(hwnd);
            MSG msg{};
            while (!IsClosed() && PeekMessageW(&msg, nullptr, 0, 0, PM_REMOVE)) {
                if (msg.message == WM_QUIT) {
                    CloseFrameDelivery();
                    break;
                }
                TranslateMessage(&msg);
                DispatchMessageW(&msg);
            }
        }
        if (IsWindow(hwnd)) DestroyWindow(hwnd);
        CloseFrameDelivery();
    }

    const std::string base_title_;
    std::atomic<bool> closed_{true};
    std::unique_ptr<void, decltype(&CloseHandle)> wake_{nullptr, CloseHandle};
    std::thread ui_thread_;

    mutable std::mutex frame_mu_;
    FrameSlot pending_;
    FrameSlot displayed_;
    RenderCounters counters_;
    bool paint_pending_ = false;
    bool title_dirty_ = false;
    std::array<char, 256> title_{};
    std::chrono::steady_clock::time_point last_title_update_{};
};

}  // namespace

std::unique_ptr<IVideoRenderer> CreateWin32PreviewRenderer(std::string title) {
    return std::make_unique<Win32PreviewRenderer>(std::move(title));
}

}  // namespace livemesh::media
