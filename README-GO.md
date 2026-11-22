## 6. Bản Go (nhẹ, chạy nhanh)

Cùng `.env` với bản Python, đọc chung `SESSION_STRING` nên **không phải đăng nhập lại**.
Đo trên máy 2 nhân: peak RSS **4 MB** so với **71 MB** của bản Python; khởi động ~0.01 s.
Binary ~17 MB, không cần Python/venv khi chạy.

```bash
./run.sh
```

`run.sh` tự tải Go cục bộ vào `.go/` nếu máy chưa có (không đụng Python hệ thống), build
`tgname`, rồi chạy. Lần build đầu mất vài phút vì tải và biên dịch `gotd/td`.

Đăng nhập lần đầu vẫn dùng bản Python (`python name.py`) để lấy `SESSION_STRING`; sau đó
bản Go dùng lại được. Lệnh trong chat giống bản Python: `.status`, `.update`, `.name`,
`.city`, `.nameformat`, `.bioformat`, `.lastfm`, `.afk`, `.on`, `.ping`, `.pause`,
`.resume`, `.lang`, `.updaterandom`, `.lsrandom`, `.rmrandom`, `.preview`, `.weather`,
`.music`, `.help`.

Phần **chưa port** sang Go (vẫn dùng bản Python nếu cần): Helper Bot qua BotFather với
inline button, `/shell`, speedtest, whois/lookup, chuyển file, log chat, tự cập nhật Git.
Bản Go tập trung vào phần chạy 24/7: vòng lặp cập nhật profile, thời tiết, Last.fm,
random name, AFK tự trả lời và các lệnh điều khiển.

Dừng: `Ctrl+C`. Chạy nền: `nohup ./tgname > tgname.log 2>&1 &`.
