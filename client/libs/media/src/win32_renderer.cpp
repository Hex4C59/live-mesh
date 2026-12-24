#include "livemesh/media/renderer.hpp"

#include <windows.h>

#include <atomic>
#include <chrono>
#include <cmath>
#include <cstdio>
#include <cstring>
#include <mutex>
#include <string>
#include <thread>
#include <vector>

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

constexpr UINT kMsgPresent = WM_APP + 1;
constexpr UINT kMsgUpdateTitle = WM_APP + 2;

class Win32PreviewRenderer final : public IVideoRenderer {
public:
    explicit Win32PreviewRenderer(std::string base_title)
        : base_title_(std::move(base_title)) {}

    ~Win32PreviewRenderer() override { Stop(); }

    MediaStatus Start() override {
        Stop();
        closed_.store(false, std::memory_order_release);
        std::atomic<bool> ready{false};
        bool created_ok = false;

        ui_thread_ = std::thread([this, &ready, &created_ok]() {
            RunWindowLoop(ready, created_ok);
        });

        while (!ready.load(std::memory_order_acquire)) {
            std::this_thread::sleep_for(std::chrono::milliseconds(2));
        }
        if (!created_ok) {
            Stop();
            return MediaStatus::Error(MediaErrorCode::kPlatformError,
                                      "failed to create Win32 preview window");
        }
        return MediaStatus::Ok();
    }

    void Render(const VideoFrame& frame, const PreviewStats& stats) override {
        if (closed_.load(std::memory_order_acquire)) return;
        const HWND hwnd = hwnd_.load(std::memory_order_acquire);
        if (!hwnd) return;

        {
            std::lock_guard<std::mutex> lock(frame_mu_);
            frame_w_ = frame.width;
            frame_h_ = frame.height;
            frame_buf_.assign(frame.data.begin(), frame.data.end());
        }
        PostMessageW(hwnd, kMsgPresent, 0, 0);

        const auto now = std::chrono::steady_clock::now();
        if (now - last_title_update_ >= std::chrono::milliseconds(250)) {
            last_title_update_ = now;
            char buf[256];
            const float db = (stats.audio_rms > 1e-6f) ? (20.0f * std::log10(stats.audio_rms)) : -96.0f;
            std::snprintf(buf, sizeof(buf),
                          "%s | %s %ux%u %.1f/%.1ffps drop=%llu | %s %.1fdB%s",
                          base_title_.c_str(), stats.video_source.c_str(), stats.width,
                          stats.height, stats.video_capture_fps, stats.video_render_fps,
                          static_cast<unsigned long long>(stats.video_dropped),
                          stats.audio_source.c_str(), static_cast<double>(db),
                          stats.muted ? " [MUTED]" : "");
            {
                std::lock_guard<std::mutex> lock(title_mu_);
                pending_title_ = buf;
            }
            PostMessageW(hwnd, kMsgUpdateTitle, 0, 0);
        }
    }

    bool IsClosed() const override { return closed_.load(std::memory_order_acquire); }

    void Stop() override {
        const HWND hwnd = hwnd_.exchange(nullptr, std::memory_order_acq_rel);
        if (hwnd) {
            PostMessageW(hwnd, WM_CLOSE, 0, 0);
        }
        if (ui_thread_.joinable()) {
            ui_thread_.join();
        }
    }

private:
    static LRESULT CALLBACK WindowProc(HWND hwnd, UINT msg, WPARAM wp, LPARAM lp) {
        auto* self = reinterpret_cast<Win32PreviewRenderer*>(GetWindowLongPtrW(hwnd, GWLP_USERDATA));
        switch (msg) {
            case WM_NCCREATE: {
                auto* cs = reinterpret_cast<CREATESTRUCTW*>(lp);
                SetWindowLongPtrW(hwnd, GWLP_USERDATA,
                                  reinterpret_cast<LONG_PTR>(cs->lpCreateParams));
                return DefWindowProcW(hwnd, msg, wp, lp);
            }
            case kMsgPresent:
                InvalidateRect(hwnd, nullptr, FALSE);
                return 0;
            case kMsgUpdateTitle:
                if (self) {
                    std::string title;
                    {
                        std::lock_guard<std::mutex> lock(self->title_mu_);
                        title = self->pending_title_;
                    }
                    const std::wstring wtitle = Utf8ToWide(title);
                    SetWindowTextW(hwnd, wtitle.c_str());
                }
                return 0;
            case WM_PAINT: {
                PAINTSTRUCT ps;
                HDC hdc = BeginPaint(hwnd, &ps);
                if (self) {
                    self->Paint(hwnd, hdc);
                }
                EndPaint(hwnd, &ps);
                return 0;
            }
            case WM_CLOSE:
                DestroyWindow(hwnd);
                return 0;
            case WM_DESTROY:
                if (self) {
                    self->closed_.store(true, std::memory_order_release);
                    self->hwnd_.store(nullptr, std::memory_order_release);
                }
                PostQuitMessage(0);
                return 0;
            default:
                return DefWindowProcW(hwnd, msg, wp, lp);
        }
    }

    void Paint(HWND hwnd, HDC hdc) {
        RECT rc{};
        GetClientRect(hwnd, &rc);
        const int dst_w = rc.right - rc.left;
        const int dst_h = rc.bottom - rc.top;
        if (dst_w <= 0 || dst_h <= 0) return;

        std::lock_guard<std::mutex> lock(frame_mu_);
        if (frame_w_ == 0 || frame_h_ == 0 || frame_buf_.empty()) {
            FillRect(hdc, &rc, static_cast<HBRUSH>(GetStockObject(BLACK_BRUSH)));
            return;
        }

        BITMAPINFO bmi{};
        bmi.bmiHeader.biSize = sizeof(BITMAPINFOHEADER);
        bmi.bmiHeader.biWidth = static_cast<LONG>(frame_w_);
        bmi.bmiHeader.biHeight = -static_cast<LONG>(frame_h_);  // Top-down BGRA32
        bmi.bmiHeader.biPlanes = 1;
        bmi.bmiHeader.biBitCount = 32;
        bmi.bmiHeader.biCompression = BI_RGB;

        SetStretchBltMode(hdc, COLORONCOLOR);
        StretchDIBits(hdc, 0, 0, dst_w, dst_h, 0, 0, static_cast<int>(frame_w_),
                      static_cast<int>(frame_h_), frame_buf_.data(), &bmi, DIB_RGB_COLORS, SRCCOPY);
    }

    void RunWindowLoop(std::atomic<bool>& ready, bool& created_ok) {
        const HINSTANCE hinst = GetModuleHandleW(nullptr);
        constexpr wchar_t kClassName[] = L"LiveMeshC2PreviewWindowClass";

        WNDCLASSEXW wc{};
        wc.cbSize = sizeof(WNDCLASSEXW);
        wc.lpfnWndProc = WindowProc;
        wc.hInstance = hinst;
        wc.hCursor = LoadCursorW(nullptr, MAKEINTRESOURCEW(32512));
        wc.lpszClassName = kClassName;
        RegisterClassExW(&wc);  // Ignore already-registered error.

        const std::wstring wtitle = Utf8ToWide(base_title_);
        HWND hwnd = CreateWindowExW(0, kClassName, wtitle.c_str(), WS_OVERLAPPEDWINDOW,
                                    CW_USEDEFAULT, CW_USEDEFAULT, 800, 480, nullptr, nullptr, hinst,
                                    this);
        if (!hwnd) {
            created_ok = false;
            ready.store(true, std::memory_order_release);
            return;
        }

        hwnd_.store(hwnd, std::memory_order_release);
        ShowWindow(hwnd, SW_SHOW);
        UpdateWindow(hwnd);
        created_ok = true;
        ready.store(true, std::memory_order_release);

        MSG msg{};
        while (GetMessageW(&msg, nullptr, 0, 0) > 0) {
            TranslateMessage(&msg);
            DispatchMessageW(&msg);
        }
    }

    std::string base_title_;
    std::atomic<HWND> hwnd_{nullptr};
    std::atomic<bool> closed_{false};
    std::thread ui_thread_;

    std::mutex frame_mu_;
    std::uint32_t frame_w_ = 0;
    std::uint32_t frame_h_ = 0;
    std::vector<std::uint8_t> frame_buf_;

    std::mutex title_mu_;
    std::string pending_title_;
    std::chrono::steady_clock::time_point last_title_update_{};
};

}  // namespace

std::unique_ptr<IVideoRenderer> CreateWin32PreviewRenderer(std::string title) {
    return std::make_unique<Win32PreviewRenderer>(std::move(title));
}

}  // namespace livemesh::media
