## 6. Bản Go (nhẹ, chạy nhanh)

Cùng `.env` với bản Python, đọc chung `SESSION_STRING` nên **không phải đăng nhập lại**.
Đo trên máy 2 nhân: peak RSS **4 MB** so với **71 MB** của bản Python; khởi động ~0.01 s.
Binary ~17 MB, không cần Python/venv khi chạy.

```bash
./run.sh
```

`run.sh` tự tải Go cục bộ vào `.go/` nếu máy chưa có (không đụng Python hệ thống), build
`tgname`, rồi chạy. Lần build đầu mất vài phút vì tải và biên dịch `gotd/td`.

Đăng nhập lần đầu: điền `API_ID`, `API_HASH`, `BOT_TOKEN`, `ADMIN_ID` vào `.env`, chạy
`./run.sh`, mở Helper Bot và bấm **Đăng nhập Telegram** — nhập SĐT, OTP, mật khẩu 2FA ngay
trong chat. Session được ghi lại vào `.env` đúng định dạng Telethon `StringSession`, nên bản
Python và bản Go dùng chung được (không phải đăng nhập lại khi đổi runtime).

Lệnh trong chat giống bản Python: `.status`, `.update`, `.name`, `.city`, `.nameformat`,
`.bioformat`, `.lastfm`, `.afk`, `.on`, `.ping`, `.pause`, `.resume`, `.lang`,
`.updaterandom`, `.lsrandom`, `.rmrandom`, `.preview`, `.weather`, `.music`, `.help`.

Helper Bot (`/start`, `/settings`, `/setup`, `/status`, `/preview`, `/weather`, `/lang`,
`/ping`, `/afk`, `/on`, `/name`, `/city`, `/lastfm`, nút inline, autostart toggle) chạy
trong cùng binary. Autostart dùng systemd user unit → Termux:Boot → crontab `@reboot`
(không cần sudo), và `ExecStart` trỏ vào binary Go chứ không phải `python name.py`.

Phần **chưa port** sang Go: `/shell`, speedtest, whois/lookup, chuyển file, log chat, tự cập
nhật Git qua chat. Bấm nút tương ứng sẽ báo "chưa có trong bản Go", không im lặng.

Dừng: `Ctrl+C`. Chạy nền: `nohup ./tgname > tgname.log 2>&1 &`.

Mất mạng: engine tự nối lại (backoff 1s → 30s), dựng client mới mỗi lần vì `client.Run`
của gotd chỉ dùng được một lần. Helper Bot và userbot là hai vòng lặp độc lập nên một bên
rớt không kéo bên kia chết. Session sai/hết hạn thì thoát ngay với mã 2 thay vì thử lại vô
ích. Chạy qua `run.sh` thì tiến trình văng cũng được chạy lại sau 5s.

Khi Telegram xoay auth key, `StoreSession` ghi lại `SESSION_STRING` mới vào `.env`, nên lần
khởi động sau vẫn dùng được key hiện hành.
