# XDrop

[![CI](https://github.com/QuangNew/xdrop/actions/workflows/ci.yml/badge.svg)](https://github.com/QuangNew/xdrop/actions/workflows/ci.yml)
[![Go 1.23+](https://img.shields.io/badge/Go-1.23%2B-00ADD8?logo=go&logoColor=white)](https://go.dev/)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

Công cụ web tải **video, GIF và ảnh** từ bài đăng công khai trên **X (Twitter), TikTok, Instagram và Facebook**, đóng gói gọn trong **một tệp thực thi Go duy nhất** nhúng sẵn toàn bộ giao diện. Không cần Node.js, FFmpeg, yt-dlp, cơ sở dữ liệu hay khóa API.

---

## Tính năng nổi bật

- **Hỗ trợ 4 nền tảng qua link CDN trực tiếp (không cần FFmpeg / yt-dlp)**:
  - **X (Twitter)**: Pipeline 3 nguồn dự phòng tự động (`api.fxtwitter.com` + fallback song song **X Guest GraphQL** & `api.vxtwitter.com`) — hỗ trợ video nhiều độ phân giải, GIF, ảnh gốc, Retweet, Quote Tweet, Card/Poll/Unified Card (`.vmap`), X Article và bài gắn cờ nhạy cảm (`possibly_sensitive`).
  - **TikTok**: Video không watermark (HD + SD), bài đăng ảnh (Photo Mode slideshow), tự fallback giữa `tikwm.com` và `tnktok.com` (FixTok).
  - **Instagram**: Reels, video bài đăng và ảnh công khai qua `fxinstagram.com` + fallback `kkinstagram.com`, tự nhận diện định dạng chuyển đổi `stp=dst-jpg/webp` và thông số `efg`.
  - **Facebook**: Trích xuất trực tiếp từ HTML Relay JSON (không qua API trung gian thứ ba), hỗ trợ Reels, Watch, Video trang công khai (HD + SD kèm âm thanh) và link rút gọn `fb.watch` / `facebook.com/share/`.
- **Nhận diện link & mở rộng liên kết rút gọn linh hoạt**:
  - Hỗ trợ đầy đủ URL chuẩn, domain chia sẻ (`fxtwitter`, `vxtwitter`, `fixupx`, `fixvx`, `xcancel`, `nitter`, `tnktok`, `fxinstagram`, `kkinstagram`) và tự mở rộng liên kết rút gọn qua `/api/resolve` (`t.co`, `vt.tiktok.com`, `vm.tiktok.com`, `tiktok.com/t/`, `fb.watch`, `facebook.com/share/`, `instagram.com/share/`).
- **Tải nhanh liên tục & lịch sử 10 media gần nhất (không database)**:
  - Khi bật **Tải nhanh**, dán link vào sẽ tự động tải, **xóa trống ngay ô nhập** và chuyển tệp đã tải xuống mục **10 media gần nhất** để bạn dán liên tiếp không gián đoạn.
  - Lịch sử 10 media gần nhất được lưu trực tiếp trong `localStorage` của trình duyệt (có thể chọn lại độ phân giải, tải lại hoặc xóa), hoàn toàn không lưu dữ liệu người dùng trên máy chủ.
- **Truyền trực tiếp qua Service Worker & tiết kiệm tài nguyên**:
  - Trên HTTPS/localhost, Service Worker stream trực tiếp từ CDN chính thức (`twimg.com`, `fbcdn.net`, `cdninstagram.com`, `tiktokcdn*.com` — đều hỗ trợ `Access-Control-Allow-Origin: *`) về máy người dùng với băng thông server gần như bằng 0; hỗ trợ chế độ `XDROP_DIRECT_ONLY=1` cho Render Free hoặc dự phòng proxy kèm `HTTP Range` trên VPS.

---

## Chạy cục bộ

Yêu cầu **Go 1.23+** (không phụ thuộc thư viện ngoài):

```sh
git clone https://github.com/QuangNew/xdrop.git
cd xdrop
go run .
```

Mở [http://127.0.0.1:8080](http://127.0.0.1:8080).

### Biến môi trường

| Biến | Mặc định | Mô tả |
|---|---|---|
| `ADDR` | `127.0.0.1:8080` | Địa chỉ lắng nghe HTTP (ví dụ `0.0.0.0:10000`). |
| `XDROP_DIRECT_ONLY` | *(tắt)* | Đặt `1` để tắt đường proxy `/download/...`, chỉ tải trực tiếp từ CDN qua Service Worker (phù hợp gói miễn phí như Render Free). |

---

## Triển khai

### 1. Render (Free Blueprint)

Repo đã cấu hình sẵn [render.yaml](render.yaml) với `XDROP_DIRECT_ONLY=1`:

1. Trên [Render Dashboard](https://dashboard.render.com/), chọn **New → Blueprint** và kết nối repo này.
2. Render sẽ tự build bằng `go build -trimpath -o xdrop .` và khởi chạy trên `0.0.0.0:$PORT`.

### 2. VPS Linux (systemd + Caddy / Nginx)

Biên dịch binary tĩnh không phụ thuộc CGO:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/xdrop-linux-amd64 .
```

Cài đặt service bằng các tệp mẫu trong [deploy/](deploy/):

```sh
sudo install -m 755 dist/xdrop-linux-amd64 /usr/local/bin/xdrop
sudo install -m 644 deploy/xdrop.service /etc/systemd/system/xdrop.service
sudo systemctl daemon-reload
sudo systemctl enable --now xdrop
curl -fsS http://127.0.0.1:8080/ -o /dev/null
```

- Cấu hình [deploy/xdrop.service](deploy/xdrop.service) được tinh chỉnh sẵn cho VPS nhỏ (`1 vCPU`, `500 MB RAM` với `GOMAXPROCS=1`, `GOMEMLIMIT=128MiB`, `MemoryMax=224M`).
- Dùng [deploy/Caddyfile.example](deploy/Caddyfile.example) (hoặc Nginx với `proxy_buffering off` cho `/download/`) để bật HTTPS cho nút Dán Clipboard và Service Worker.

---

## Kiến trúc & Bảo mật

```text
├── main.go              # HTTP server, embed web/, in-flight dedupe & cache (10m, max 256)
├── media.go             # Chuẩn hóa media, chọn codec/chất lượng, parser VMAP XML
├── providers.go         # X/Twitter: FxTwitter + X Guest GraphQL + VxTwitter + /api/resolve/{code}
├── platforms.go         # TikTok, Instagram, Facebook + /api/resolve (shortlinks đa nền tảng)
├── download.go          # Proxy stream kèm HTTP Range & Content-Disposition
├── transfer.go          # Theo dõi trạng thái hoàn tất luồng tải
├── web/                 # Giao diện tĩnh nhúng trực tiếp vào binary (ES modules + SW)
│   ├── app.js           # UI, hàng đợi tải tuần tự, chế độ Tải nhanh dán liên tục
│   ├── history.mjs      # Lưu lịch sử 10 media gần nhất trong localStorage
│   ├── links.mjs        # Trích xuất link X/Twitter, domain wrapper và t.co
│   ├── network.mjs      # Timeout, retry khi mạng gián đoạn/đổi mạng
│   ├── download.mjs     # Điều phối Service Worker / proxy & chờ SW sẵn sàng
│   └── sw.js            # Stream trực tiếp từ CDN về trình quản lý tải xuống
├── deploy/              # Mẫu systemd service & Caddyfile
└── dev/                 # Bộ kiểm thử JS (links, history) & Playwright E2E
```

- **Chống SSRF & bảo vệ quyền riêng tư**: Chỉ cho phép các host CDN chính thức (`video.twimg.com`, `pbs.twimg.com`, `*.fbcdn.net`, `*.cdninstagram.com`, `*.tiktokcdn*.com`...), kiểm tra lại host sau mọi redirect, tôn trọng tài khoản riêng tư (`protected`), đặt đầy đủ `Content-Security-Policy`, `Referrer-Policy: no-referrer` và `X-Content-Type-Options: nosniff`.
- **Giới hạn**: Không hỗ trợ tài khoản riêng tư, livestream chỉ có HLS hoặc YouTube (YouTube không cấp header CORS, khóa link theo IP máy chủ và tách riêng video/âm thanh từ 480p trở lên nên bắt buộc dùng FFmpeg/yt-dlp). Chỉ tải nội dung bạn có quyền lưu trữ.

---

## Kiểm thử

```sh
go vet ./...
go test -v ./...
node --test dev/links.test.mjs dev/history.test.mjs
```

Kiểm thử trình duyệt E2E (tùy chọn, dùng dữ liệu mô phỏng với Playwright):

```sh
npm install --no-save --no-package-lock playwright
npx playwright install chromium
node dev/browser.cjs
node dev/direct.cjs
```

---

## Giấy phép

Mã nguồn phát hành theo giấy phép [MIT](LICENSE). Phông chữ Inter đi kèm [giấy phép OFL](web/fonts/OFL.txt).
