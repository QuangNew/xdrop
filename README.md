# XDrop

Trang tải video, GIF và ảnh từ bài đăng công khai trên X (Twitter). Máy chủ Go nhúng sẵn toàn bộ giao diện, chạy bằng một tệp thực thi. Không cần Node.js, FFmpeg, cơ sở dữ liệu hay khóa API để chạy dịch vụ.

## Chạy trên máy cá nhân

Trên Windows x64, chạy `dist\xdrop.exe` rồi mở [http://127.0.0.1:8080](http://127.0.0.1:8080). Hoặc dùng Go 1.23 trở lên trong thư mục mã nguồn.

```sh
go run .
```

Đặt biến môi trường `ADDR` để thay địa chỉ lắng nghe. Mỗi lần sửa tệp trong `web/`, hãy khởi động lại bằng `go run .` hoặc biên dịch lại vì máy chủ nhúng các tệp này lúc biên dịch.

## Cách tải

- **Thông thường** — Dán liên kết, nhấn **Tải xuống**, chọn độ phân giải rồi tải từng tệp hoặc nhấn **Tải tất cả**. Trang bắt đầu tra cứu ngay khi dán để giảm thời gian chờ sau khi nhấn nút. Bước này chỉ đọc thông tin bài đăng và chưa tải video.
- **Tải nhanh** — Bật công tắc, chọn chất lượng rồi nhấn **Dán** hoặc dán trực tiếp để tự tải.
- **Thứ tự tải** — Trang đọc các bài đăng song song, sau đó tải từng tệp riêng theo thứ tự liên kết và thứ tự tệp trong bài. Trang chờ luồng dữ liệu của tệp hiện tại kết thúc trước khi yêu cầu tệp tiếp theo. Giữ tab mở và cho phép tải nhiều tệp khi trình duyệt hỏi. Trạng thái **Đã gửi** cho biết dữ liệu đã chuyển đến trình duyệt. Nếu trình duyệt chặn lưu, nhấn nút tải ở từng hàng còn thiếu.
- **Chất lượng** — Mặc định ưu tiên 1080p, sau đó chọn bản cao nhất dưới 1080p. Nếu chỉ có các bản lớn hơn 1080p, chọn bản gần 1080p nhất. Hai lựa chọn còn lại dùng bản cao nhất hoặc thấp nhất. Độ phân giải tính theo cạnh ngắn nên video dọc 1080 × 1920 được tính là 1080p. Chỉ dùng các MP4 thực tế mà X cung cấp. Ảnh dùng kích thước gốc và GIF động của X được lưu ở dạng MP4.
- **Nhiều liên kết** — Mỗi lượt nhận tối đa 5 mã bài đăng khác nhau và tối đa 4 tệp mỗi bài. Văn bản thừa và liên kết trùng bị loại ngay trên trình duyệt. Hỗ trợ dạng `x.com/user/status/…`, `twitter.com/user/status/…` và `x.com/i/web/status/…`. Nếu bài chỉ trích dẫn bài khác có media, ứng dụng dùng media của bài được trích dẫn.
- **Clipboard trên điện thoại** — Nút Dán cần HTTPS hoặc localhost và quyền đọc clipboard. [Clipboard API](https://developer.mozilla.org/en-US/docs/Web/API/Clipboard/read) chỉ trả về các mục mà trình duyệt cung cấp. Trang không truy cập được lịch sử riêng của bàn phím. Nếu có 5 mục riêng lẻ, hãy tắt Tải nhanh, dán từng mục vào ô rồi nhấn Tải xuống. Khi bị từ chối quyền, nhấn giữ ô nhập và dùng Dán của hệ điều hành.

## Mạng gián đoạn

Trong lúc đọc bài đăng, giữ tab mở để tự tiếp tục khi có mạng. Mỗi liên kết có trạng thái riêng. Nếu kết nối đổi mà trình duyệt vẫn báo online, trang tự thử lại tối đa 4 lần với thời gian chờ tăng dần. Lỗi tạm thời của dịch vụ nguồn được thử lại một lần. Bấm **Thử lại** ở hàng lỗi để chỉ đọc lại bài đó. Xóa ô nhập sẽ hủy chờ. Trang không lưu liên kết khi đóng hay tải lại tab.

Khi đang offline, danh sách tải chờ đến khi có mạng. Nếu một tệp bị lỗi, các tệp sau vẫn được tải. Nhấn **Tải phần còn lại** để lấy các tệp chưa gửi thành công hoặc các tệp vừa thay đổi chất lượng. Nếu trang không xác nhận được trạng thái của lượt tải hiện tại, trang tạm dừng để bạn kiểm tra các tệp đã nhận. Sau khi trình duyệt nhận tệp, trình quản lý tải xuống của thiết bị phụ trách việc lưu. Máy chủ chuyển tiếp [HTTP Range](https://developer.mozilla.org/en-US/docs/Web/HTTP/Guides/Range_requests) để trình duyệt có thể tải tiếp nếu nguồn hỗ trợ.

## Triển khai VPS Linux

Bản biên dịch sẵn `dist/xdrop-linux-amd64` dành cho Linux x86-64. Kiểm tra bằng `uname -m`. Nếu cần tự biên dịch, có thể chạy các lệnh sau trên máy phát triển để tiết kiệm RAM cho VPS. Đổi `amd64` thành `arm64` nếu VPS là AArch64.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/xdrop-linux-amd64 .
```

Trên PowerShell, dùng các lệnh sau.

```powershell
$env:CGO_ENABLED = '0'
$env:GOOS = 'linux'
$env:GOARCH = 'amd64'
go build -trimpath -ldflags="-s -w" -o dist/xdrop-linux-amd64 .
```

Chép thư mục `dist/` và `deploy/` lên VPS có systemd và chứng chỉ CA hệ thống. Từ thư mục cha, chạy các lệnh sau.

```sh
sudo install -m 755 dist/xdrop-linux-amd64 /usr/local/bin/xdrop
sudo install -m 644 deploy/xdrop.service /etc/systemd/system/xdrop.service
sudo systemctl daemon-reload
sudo systemctl enable --now xdrop
curl -fsS http://127.0.0.1:8080/ -o /dev/null
```

Để dùng từ điện thoại, trỏ tên miền về VPS và đặt dịch vụ sau reverse proxy có HTTPS. Nếu dùng Caddy, thêm khối trong [Caddyfile.example](deploy/Caddyfile.example) vào cấu hình, thay `download.example.com` bằng tên miền thật và chạy `sudo systemctl reload caddy`. Nếu dùng Nginx, chuyển tiếp đến `http://127.0.0.1:8080` và tắt `proxy_buffering` cho đường dẫn tải tệp. Để kiểm tra nhật ký, dùng `journalctl -u xdrop -n 50`.

### Tài nguyên và giới hạn

- Cấu hình systemd dành cho VPS 1 vCPU, 500 MB RAM đặt `GOMAXPROCS=1`, ngưỡng mềm bộ nhớ Go `GOMEMLIMIT=128MiB` và giới hạn dịch vụ `MemoryMax=224M`.
- Máy chủ nhận mã bài đăng và tra cứu các URL media theo chất lượng qua [API công khai của FxEmbed](https://github.com/FxEmbed/FxEmbed/blob/main/docs/src/content/docs/api/introduction.mdx). Thời gian tra cứu lần đầu phụ thuộc vào dịch vụ này. Các yêu cầu cùng mã dùng chung kết quả trong 10 phút, tối đa 256 bài.
- Trên HTTPS hoặc localhost, [Service Worker](https://developer.mozilla.org/en-US/docs/Web/API/ServiceWorkerContainer/register) cho phép trình duyệt lấy tệp trực tiếp từ `video.twimg.com` và `pbs.twimg.com` theo luồng. Khi đường trực tiếp hoạt động, nội dung tệp không đi qua VPS.
- Nếu trình duyệt chưa kích hoạt Service Worker, CDN từ chối yêu cầu trực tiếp hoặc chưa phản hồi trong 5 giây, VPS sẽ truyền tệp dự phòng theo luồng. Tối đa 10 lượt tra cứu và 12 lượt truyền dự phòng đồng thời trên máy chủ. VPS không lưu media trên đĩa. Sau khi luồng tệp đã bắt đầu, nếu bị gián đoạn, hãy kiểm tra trình quản lý tải xuống trước khi thử lại.
- Không hỗ trợ tài khoản riêng tư, livestream, nội dung chỉ có HLS hoặc video nhúng từ dịch vụ khác. Chỉ tải nội dung bạn có quyền lưu.

## Kiểm thử

```sh
go test ./...
go vet ./...
node --test dev/links.test.mjs
```

Kiểm thử tương tác trong `dev/browser.cjs` dùng Playwright và Chromium trên máy phát triển. Khởi động ứng dụng, rồi chạy các lệnh dưới đây trong cửa sổ khác. Thử nghiệm dùng dữ liệu mô phỏng, bao gồm 5 liên kết, mất mạng khi đang tra cứu, thử lại khi đổi mạng, hủy tác vụ và tránh tải trùng.

```sh
npm install --no-save --no-package-lock playwright
npx playwright install chromium
node dev/browser.cjs
node dev/direct.cjs
```

Phông Inter được phân phối kèm [giấy phép OFL](web/fonts/OFL.txt).
