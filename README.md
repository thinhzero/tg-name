# tg-name — Tự đổi tên và bio Telegram

Chạy bằng **tài khoản Telegram của bạn** để cập nhật tên/bio khoảng mỗi phút. Ví dụ:

```text
HzzMonet | 11:35 - 25/10 | GMT +7 | eat29
```

Tên được tách thành hai ô Telegram: **Tên (first name)** = `HzzMonet` (BASE_NAME),
**Họ (last name)** = `| 11:35 - 25/10 | GMT +7 | eat29`. Mỗi ô tối đa 64 ký tự.
Bot ghi cả hai ô, nên họ cũ được thay thế; mẫu chỉ có `{base_name}` sẽ xóa ô Họ.
Mẫu không có `{base_name}` được dùng làm toàn bộ hậu tố trong ô Họ.

`eat29` được chọn ngẫu nhiên từ các dòng trong `name.txt`. Có thể thêm thời tiết, nhạc Last.fm
và một Helper Bot riêng để điều khiển bằng nút bấm. **Helper Bot là tùy chọn.**

> Không chia sẻ `.env`, `SESSION_STRING`, file `*.session`, OTP hoặc mật khẩu 2FA.
> Session cho phép truy cập tài khoản của bạn. Repo không cung cấp API key dùng chung.

## 1. Cài đặt lần đầu

**Cần có:** Go 1.24+ (hoặc để `run.sh` tự tải), Git, kết nối mạng và tài khoản Telegram.
Các lệnh trong khối `bash` bên dưới chạy ở **terminal trên máy/VPS**, không gửi vào Telegram.

### Chạy nhanh — chỉ cần `./run.sh`

```bash
git clone https://github.com/thinhzero/tg-name.git
cd tg-name
./run.sh
```

`run.sh` tự tải Go cục bộ vào `.go/` nếu máy chưa có (không đụng gói hệ thống), build
`tgname`, rồi chạy. Lần build đầu mất vài phút vì tải và biên dịch `gotd/td`; các lần sau
chỉ vài giây. Binary ~18 MB, chạy độc lập — **không cần Python, không cần virtualenv**.

Lần đầu chưa có cấu hình, tạo `.env` từ mẫu rồi điền **BOT_TOKEN** và **ADMIN_ID**:

```bash
cp -n .env.example .env
nano .env
./run.sh
```

Sau đó mở bot trên Telegram, nhấn **Start**, bấm **Nhập API_ID / API_HASH** và nhập hai giá
trị đó ngay trong chat. Không cần nhập SĐT/OTP/2FA ở VPS — phần đăng nhập cũng làm trong chat.

`cp -n` không ghi đè `.env` đã có; nếu đã có `API_ID`/`API_HASH`/`SESSION_STRING` thì dùng luôn,
không phải đăng nhập lại.

### Android / Termux

Trong Termux, cài các công cụ cần thiết:

```bash
pkg install git curl bash
```

Rồi chạy `./run.sh` như trên. `run.sh` tải bản Go cho kiến trúc máy vào `.go/`.
Với repo đã có, chỉ vào đúng thư mục đó và chạy `./run.sh`; không cần clone lại hay nhập lại token.
Tránh đặt repo trong `/sdcard` hoặc `/storage/emulated/0`: bộ nhớ dùng chung có thể chặn thực thi
và khiến Git báo `dubious ownership`.

`/shell` tìm `bash`/`sh` trong `$PATH`, nên dùng được đường dẫn `$PREFIX/bin` của Termux.
Các lệnh như `fastfetch` cần cài bằng `pkg` nếu chưa có. Bot vẫn chỉ nhận lệnh của admin
trong chat riêng; giới hạn thời gian và output giống Linux.

### Bước 1 — Tải code

```bash
git clone https://github.com/thinhzero/tg-name.git
cd tg-name
```

### Bước 2 — Chọn cách cấu hình và đăng nhập

**Cách A — Điền thẳng `.env` rồi chạy** (không cần Helper Bot):

```bash
cp -n .env.example .env
nano .env
./run.sh
```

1. Mở https://my.telegram.org/apps, tạo ứng dụng và lấy **API_ID**, **API_HASH của riêng bạn**.
   Điền cùng `BASE_NAME`, `CITY`, `TIMEZONE`. Không có giá trị mặc định cho API.
2. Chạy `./run.sh`. Nếu chưa có `SESSION_STRING`, bật Helper Bot (điền `BOT_TOKEN` +
   `ADMIN_ID`) rồi đăng nhập trong chat — hoặc để trống và chỉ chạy Userbot sau khi đã có session.
3. Helper Bot: lấy token từ https://t.me/BotFather, `ADMIN_ID` là ID số của chính bạn.
   Để trống `BOT_TOKEN` nếu không cần bot điều khiển từ xa.
4. Thời tiết: nhập `CITY`. Có thể để trống `WEATHER_API` để dùng `wttr.in`.
5. Nhạc: nếu dùng, cần cả Last.fm username và API key riêng.
6. `NAME_FORMAT` để trống sẽ dùng mẫu mặc định (tên + giờ + GMT + random).

**Chỉ chạy một bản bot cho cùng tài khoản/session.** Nhấn `Ctrl+C` để dừng.

**Cách B — Chỉ điền BOT_TOKEN + ADMIN_ID, rồi cài toàn bộ qua chat bot:**

Không cần điền API_ID/API_HASH hoặc đăng nhập tài khoản ở terminal trước.

```bash
cp -n .env.example .env
nano .env
./run.sh
```

Trong `.env`, **chỉ điền hai dòng `BOT_TOKEN=` và `ADMIN_ID=` bằng giá trị thật của bạn**.
Để `API_ID=`, `API_HASH=`, `SESSION_STRING=` trống.

Ở bước thiếu API, bot dùng **Telegram Bot API** (HTTP) chỉ bằng token để hỏi đúng API_ID và
API_HASH, kiểm tra cặp key bằng một phiên bot trong RAM rồi lưu `.env`. Key sai **không được
lưu**, vì lưu rồi thì lần khởi động sau bot chết ngay và không còn đường sửa qua Telegram.
Lưu xong tiến trình tự chuyển sang Helper Bot đầy đủ, **không cần chạy lại ở terminal**.

Sau khi tiến trình đã chạy:

1. Dùng đúng tài khoản có ID đã điền ở `ADMIN_ID`, mở chat riêng với bot và nhấn **Start**.
   Bot đọc ID từ `.env`, **không nhận người nhắn đầu tiên làm admin**. Nếu chưa nhấn Start,
   Telegram chưa cho bot tự nhắn bạn, nên terminal sẽ nhắc mở bot.
2. Bấm **Nhập API_ID / API_HASH**. Bot lần lượt hỏi API_ID và API_HASH riêng từ
   https://my.telegram.org/apps, kiểm tra rồi lưu `.env`. Không gửi BOT_TOKEN vào chat.
3. Bot tự chuyển sang màn hình đầy đủ. Bấm **Đăng nhập Telegram**, nhập số điện thoại,
   mã xác nhận và mật khẩu 2FA nếu có.
4. Session tự lưu, bot tự chạy cập nhật profile sau khi đăng nhập. Chọn các nút
   **Tên hiển thị**, **Múi giờ**, **Mẫu tên / Bio** để tùy chỉnh tiếp.
5. Dùng `/setup` để mở lại hướng dẫn, `/cancel` để hủy thao tác nhập.
   `ADMIN_ID` không bị đổi sang ID tài khoản bạn đăng nhập.

Bot cố xóa tin nhắn chứa API_ID, API hash, OTP và 2FA sau khi xử lý, kể cả API nhập sai;
không hiện lại API_ID/API_HASH trong xác nhận hay cài đặt, không xóa giá trị đã lưu trong `.env`.
Việc xóa có thể thất bại do quyền/mạng và không thay thế bảo mật tài khoản.
Chỉ dùng bot do chính bạn vận hành.
Không chạy nhiều tiến trình cùng token.

### Bước 3 — Kiểm tra trên Telegram

Mở **Saved Messages / Tin nhắn đã lưu** của tài khoản vừa đăng nhập và tự gửi:

```text
.status
.preview
```

Các lệnh bắt đầu bằng dấu **`.`** do chính tài khoản Userbot gửi. Bạn bè gửi lệnh không
điều khiển được Userbot. Các lệnh bắt đầu bằng **`/`** chỉ dùng khi nhắn riêng Helper Bot.

## 2. Dùng đúng mẫu tên có random

Gửi **từng lệnh riêng** trong Saved Messages:

```text
.name HzzMonet
.nameformat {base_name} | HH:mm - DD/MM | {gmt} | {random}
.updaterandom sleep
.updaterandom đang ăn
.lsrandom
.update
```

- Thay `HzzMonet` bằng tên của bạn.
- Giữ nguyên `{base_name}`, `{gmt}`, `{random}` trong lệnh mẫu: bot sẽ tự điền chúng.
- `{gmt}` dùng múi giờ đã chọn; `Asia/Ho_Chi_Minh` cho kết quả `GMT +7`.
- `.update` đổi **tên/bio ngay**, không phải cập nhật mã nguồn.

### Thêm / xem / xóa random

| Việc cần làm | Lệnh trên Userbot |
| --- | --- |
| Thêm một mục | `.updaterandom nội dung mới` |
| Xem toàn bộ mục và UID | `.lsrandom` |
| Xóa một mục | `.rmrandom UID` |

Ví dụ kết quả `.lsrandom`:

```text
UID — Nội dung
a1b2c3d4e5f6 — sleep
```

Để xóa mục đó, gửi `.rmrandom a1b2c3d4e5f6`. **Dùng UID thực bot trả về**, không dùng UID
mẫu trên. UID là mã của mục random, không phải ID tài khoản Telegram.

Có thể thêm nhiều mục trong **một tin nhắn nhiều dòng**:

```text
.updaterandom uống trà
đọc sách
đang ngủ
```

Mỗi dòng là một mục; dòng trống và nội dung trùng bị bỏ qua. Lần đầu dùng, bot tự tạo
`name.txt` từ `name.example.txt` với mục mẫu `eat29`, nên thêm lại `eat29` sẽ báo đã có.
Bạn cũng có thể sửa `name.txt` trực tiếp. Bot đọc lại ở mỗi lần cập nhật và có thể chọn
lặp lại mục trước. UID không đổi khi sắp xếp/thêm/xóa mục khác; sửa nội dung sẽ đổi UID.
Nếu xóa hết mục, `{random}` trở thành chuỗi rỗng, không tự khôi phục mục mẫu.

## 3. Các lệnh thường dùng

Helper Bot chỉ nhận lệnh trong **chat riêng**, từ `ADMIN_ID` đã cấu hình. Riêng nút cấu hình
log có thể ở chat/kênh đã chọn; chỉ chủ Userbot hoặc `ADMIN_ID` được bấm để thay đổi.

| Mục đích | Userbot | Helper Bot |
| --- | --- | --- |
| Hướng dẫn | `.help` | `/help` |
| Wizard cài đặt qua nút bấm | — | `/setup` |
| Cài đặt trực quan | — | `/settings` |
| Reset, chỉ giữ BOT_TOKEN + ADMIN_ID | — | `/reset` (cần xác nhận) |
| Trạng thái | `.status` | `/status` hoặc `/start` |
| Xem trước tên và bio | `.preview` | `/preview` |
| Cập nhật tên/bio ngay | `.update` | `/update` |
| Tạm dừng / tiếp tục | `.pause` / `.resume` | `/pause` / `/resume` |
| Vắng mặt / trở lại | `.afk [thời gian] [lý do]` / `.on` | `/afk [thời gian] [lý do]` / `/on` |
| Ping và uptime | `.ping [host]` | `/ping [host]` |
| Speedtest, ẩn IP | `.speedtest` / `.speetest` / `.sp` | `/speedtest` / `/sp` |
| Chọn / bỏ đích log | `.loghere` / `.unloghere` tại chat/kênh đó | Bảng inline qua Helper Bot |
| Chỉnh loại log, chi tiết AFK | `.logconfig` (alias `.logtypes`) | Nút ✅/❌ trên bảng log |
| Tra đăng ký tên miền | `.whois example.com` | `/whois example.com` |
| Tải link file → Telegram | `.l URL` | `/l URL` |
| Hủy tải/gửi file hoặc speedtest | `.cancel` | `/cancel` (đồng thời hủy bước nhập) |
| Về Home nhanh | — | `/home` hoặc nút **🏠 Home** |
| Đổi tên cố định | `.name tên mới` | `/setname tên mới` |
| Đổi mẫu tên | `.nameformat mẫu` (alias `.setnameformat`) | `/nameformat mẫu` (không tham số: mở ô nhập) |
| Đổi mẫu bio | `.bioformat mẫu` (alias `.setbio`) | `/bioformat mẫu` (không tham số: mở ô nhập) |
| Xem bio và độ dài | `.previewbio` hoặc `.bio` | `/bio` hoặc `/previewbio` |
| Thêm random | `.updaterandom nội dung` | `/updaterandom nội dung` |
| Danh sách random | `.lsrandom` | `/lsrandom` |
| Xóa random | `.rmrandom UID` | `/rmrandom UID` |
| Đổi thành phố | `.city Hanoi` | `/setcity Hanoi` |
| Xem thời tiết | `.weather` | `/weather` |
| Đặt Last.fm username | `.lastfm username` | `/lastfm username` |
| Xem nhạc | `.music` | `/music` |
| Đổi ngôn ngữ | `.lang vi` / `.lang en` | `/lang vi` / `/lang en` |
| Kiểm tra code, hỏi trước khi cập nhật | `.updatecheck` | `/updatecheck` |
| Chạy lệnh Linux | — | `/shell uptime` hoặc `/shell lệnh` (chỉ admin) |

Trên Helper Bot, `/cancel` hủy thao tác nhập đang dang dở. Đăng nhập Telegram làm ngay trong
chat: không chuyển tiếp OTP/2FA cho ai, và bot xóa tin nhắn nhạy cảm sau khi hoàn tất.
Không gửi token/API key trong nhóm hoặc ảnh chụp màn hình.

### AFK, online và ping

```text
.afk đi ngủ
.afk 30s đi ngủ
.afk 30 đi ngủ
.on
.ping
.ping example.com
```

`.afk` bật vắng mặt: khi có người nhắn riêng, mention hoặc reply tin của bạn, Userbot trả lý do và thời
gian AFK. Mỗi người trong mỗi chat được trả lời tối đa một lần mỗi 60 giây; tin trả lời
gửi im lặng và cố tự xóa sau **10 giây mặc định**. Có thể đặt thời gian đứng trước lý do:
`.afk 30s đi ngủ` hoặc `.afk 30 đi ngủ` xóa tin tự trả lời sau 30 giây; `/afk` dùng cùng cú pháp.
Nhận số giây hoặc đơn vị `s`/`m`/`h`, từ 1 giây đến 24 giờ. Đây là thời gian xóa **tin tự trả
lời AFK**, không phải thời gian tắt AFK hay xóa tin lệnh của bạn.
Tin trong nhóm không mention/reply, tin từ bot, tin đăng nhập Telegram và tin của chính bạn không kích hoạt.
`.on` tắt AFK và xóa chính tin lệnh; không đổi trạng thái online Telegram.
AFK chỉ lưu trong lần chạy hiện tại, không tự thay tên/bio hay tạm dừng Profile Updater.

`.ping` sửa chính tin lệnh để hiện độ trễ gửi/sửa tin qua Telegram và uptime của tiến trình.
Mặc định còn chạy một gói ping **google.com**. Gửi `.ping youtube.com` thì ping **youtube.com
thay cho google.com**, không chạy cả hai. Nhận hostname/IP, timeout 5 giây; không dùng raw socket hay
thư viện `ping3`. Kết quả chỉ gồm RTT, độ trễ Telegram và uptime; **không gửi stdout/stderr
thô, IP đích hay IP được DNS phân giải**, kể cả khi lỗi. Nếu nhập IP, nhãn đích là `hidden`.
Đây là ẩn IP trong kết quả bot, không phải ẩn danh với máy chủ mạng.
Trên Termux, nếu chưa có lệnh ping: `pkg install iputils`.
Helper Bot nhận `/afk`, `/on`, `/ping` từ admin; bật AFK cần Userbot đang chạy.

### Log vào chat/kênh, bảng inline ✅/❌

Tại chat/kênh muốn nhận log, tự gửi **`.loghere`**. Cần tài khoản Userbot có quyền gửi tin ở
đích đó. **`.unloghere`** tắt log khi gọi tại đúng đích hiện tại. Cấu hình được lưu vào `.env`
và vẫn còn sau restart; `/reset` xóa cả đích log. Nên dùng kênh/nhóm riêng của bạn, không
chọn nơi có người không nên xem thông tin AFK.

**Bảng có nút inline**, không bắt tài khoản cá nhân tự tạo `Button.inline()`:

1. Cấu hình Helper Bot và bật **`/setinline`** cho bot đó trong BotFather.
2. Userbot dùng `inline_query` rồi gửi kết quả tại chat log: tin hiện **`via @HelperBot`**.
   Bot không cần là thành viên chat log để gửi kết quả theo cách này; chat phải cho dùng inline bot.
3. Nếu inline mode chưa bật hoặc chat không cho dùng, Helper Bot thử gửi trực tiếp tại đích;
   nếu không có quyền, gửi bảng riêng cho `ADMIN_ID` (admin cần nhấn Start trước).
4. Bấm **✅ bật / ❌ tắt** từng mục. Bấm tiếp chỉ sửa chính bảng đó, không gửi liên tục bảng mới.
   Chỉ `ADMIN_ID` và chủ Userbot được thay đổi. Bảng cũ sau khi cấu hình đã đổi sẽ báo mở lại.

Các loại log: `afk`, `error`, `update`, `profile`, `command`. Mặc định bật AFK/lỗi/cập nhật
code; tên-bio và lệnh là tùy chọn. Log lệnh **chỉ ghi tên lệnh, không ghi tham số**, không ghi
shell output, OTP, mật khẩu hoặc nội dung tin nhắn riêng. Có thể dùng **`.logconfig`** để mở
lại bảng hoặc `.logconfig afk,error,profile` để chọn nhanh bằng chữ khi không có Helper Bot.

**AFK + link tin gốc luôn ✅ và bị khóa**, không thể bỏ riêng khỏi các loại log. Có thể bật/tắt
chi tiết tên chat, người gửi, lý do, thời gian AFK và trạng thái. Kể cả ẩn hết chi tiết,
link vẫn còn. `.unloghere` hoặc nút cuối bảng tắt **toàn bộ** việc gửi log.

- Link trỏ đến **tin gốc**, không phải auto-reply bị xóa sau 10 giây. Log ghi từng tin AFK hợp
  lệ, kể cả tin bị cooldown nên không gửi thêm auto-reply.
- Nhóm/kênh riêng dùng `https://t.me/c/<id>/<message_id>`; chỉ tài khoản có quyền vào đó mở được.
- Chat 1–1/nhóm cơ bản dùng `tg://openmessage?...&message_id=...`. Đây là deep link phụ thuộc
  ứng dụng Telegram hỗ trợ, không phải link công khai hoặc cách vượt quyền riêng tư. Phải mở
  bằng tài khoản đang giữ cuộc trò chuyện/tin nhắn tương ứng.
- Gửi log im lặng, không có link preview, qua hàng đợi giới hạn 100 tin; lỗi mạng/quyền gửi
  không làm AFK ngừng hoạt động. Khi nghẽn có thể bỏ log cũ; bảng có số log bị bỏ và lỗi gửi gần nhất.

### Speedtest kế thừa source cũ, không lộ IP trong kết quả

Gửi **`.speedtest`**, **`.sp`**, **`.speetest`** hoặc `.speed`; Helper Bot nhận các alias `/`
tương ứng. Đo download/upload/ping và hiện ISP/máy chủ, nhưng **IP luôn `hidden`**. Không gửi
JSON thô, ảnh hoặc link chia sẻ Speedtest. Kết quả chỉ hiển thị bằng chữ, không tạo/gửi ảnh.

Dùng `speedtest-cli` trong subprocess riêng, tối đa **120 giây**, mỗi lúc một phép đo;
`.cancel`/`/cancel` trong đúng chat/chế độ sẽ hủy và dừng tiến trình thật. Dừng/restart bot cũng
dọn phép đo. Phép đo dùng băng thông thật và nhà cung cấp vẫn thấy IP kết nối; ẩn IP ở đây là
ẩn trong **tin kết quả/log**, không phải ẩn danh với máy chủ đo. Cần `speedtest-cli` trong
`$PATH` (`pip install speedtest-cli`); không cần ffmpeg/raw socket. Không tự chạy speedtest
khi bot khởi động. Lỗi HTTP 403/TLS/DNS/cấu hình/máy chủ có hướng dẫn cố định, không gửi
output lỗi thô. Lệnh `.ip`/`/ip` đã bỏ; `.up`/`/up` không được đăng ký.

### Tra tên miền và tải link file

Đây là nhóm tiện ích được chọn lọc từ source `sth` cũ và viết lại; không mang theo config,
session, token, cookie hay thư mục downloads cũ. Xem [ghi chú chuyển đổi](docs/legacy-port.md).

```text
.whois example.com
.l https://example.com/file.zip
.cancel
```

- `.whois` dùng **RDAP qua rdap.org**, không scrape trang WHOIS cũ. Có ngày đăng ký/hết hạn,
  nhà đăng ký, nameserver và trạng thái nếu registry cung cấp; không hiện liên hệ cá nhân.
  Không phải mọi đuôi tên miền đều có dữ liệu RDAP. Mỗi tra cứu có timeout 15 giây.
- `.l URL` tải **link file trực tiếp** rồi gửi lên Telegram dưới dạng tài liệu. Có thể reply tin
  chứa link và gửi `.l`. Đây không phải trình trích xuất YouTube, trang chia sẻ hay playlist.
  Mỗi lúc chỉ một tác vụ tải/gửi cho cả Userbot và Helper Bot; tối đa **100 MiB, 5 phút**.
- Progress có tốc độ, dung lượng và ETA, sửa cùng tin trạng thái thay vì gửi hàng loạt tin mới.
  `.cancel`/`/cancel` chỉ hủy tác vụ của bạn trong **đúng chat và đúng chế độ** đã khởi chạy.
  Dừng/restart bot cũng dừng tác vụ và dọn file tạm. Không ghi file tải vào thư mục source;
  tên file do server gửi được làm sạch, không thể dùng `../` để ghi đè `.env` hay session.
- Chỉ nhận HTTP/HTTPS công khai, kiểm tra cả IP DNS thực dùng và từng redirect; chặn mạng
  nội bộ/loopback/metadata, URL có tài khoản/mật khẩu và redirect hạ HTTPS xuống HTTP.
  Không dùng lệnh này để gửi link chứa token hoặc tài liệu riêng vào nhóm.

Helper Bot có `/whois`, `/l`; mỗi lệnh mở một tin kết quả riêng có **🏠 Home**. Bấm Home
trên tin progress chỉ đổi giao diện tin đó, không tự hủy tải; file vẫn có thể gửi tới sau đó. Muốn dừng thì dùng
`/cancel`. `/whois` cũng dùng được ở bước chưa nhập API; `/l` và `/sp` cần Helper đầy đủ.
Không thay đổi `.music` Last.fm.

### Helper Bot ít thông báo

**Mỗi lần gõ lệnh `/...` sẽ tạo một tin kết quả mới**, không ghi đè kết quả lệnh trước.
Ví dụ `/status`, `/settings`, `/ping`, `/sp`, `/whois`, `/l`, `/updatecheck` và `/home` đều có
tin riêng. Nếu có tiến trình như ping/tải/cập nhật, bot sửa **chính tin mới của lần gọi đó**,
không đẩy nhiều tin progress nối tiếp và không sửa tin lệnh của bạn.

**Xem trước** hiển thị riêng Tên/Họ/Bio và giới hạn từng ô; menu chính có nút **Ping · ẩn IP**.

**Bấm nút mới dùng lại tin giao diện đang bấm**: mở menu, cài đặt, xem trước, về **🏠 Home**,
xác nhận cập nhật/reset và chuyển trang đều sửa đúng tin chứa nút, kể cả đó là một tin cũ.
Các bước nhập wizard tiếp tục sửa tin đã hỏi thông tin; gọi một lệnh khác giữa chừng không
làm wizard ghi đè kết quả lệnh đó. Tin giao diện bị xóa/không sửa được mới gửi một tin thay thế.
Tin mới gửi im lặng. Quy tắc này áp dụng cả bước khởi tạo trước khi nhập API; các lệnh `.`
của Userbot vẫn sửa chính tin lệnh như trước.

**`/shell` vẫn trả một tin kết quả mới cho mỗi lần gọi**, không sửa panel hay kết quả lệnh
trước đó. Kết quả gửi im lặng, vẫn giữ lịch sử từng lệnh, kể cả khi bạn đã quay về Home.

Gõ **`/`** trong chat riêng với bot để xem danh sách lệnh và mô tả. Bot tự đăng ký gợi ý cho
đúng chat `ADMIN_ID` khi khởi động, gửi `/start` và khi đổi ngôn ngữ. Trước bước nhập API,
menu chỉ hiện các lệnh đã dùng được trong chế độ khởi tạo. Nếu Telegram chưa cập nhật danh
sách ngay, mở lại chat hoặc gửi `/start`; gợi ý không thay đổi quyền admin của các lệnh.

Mỗi màn hình có **🏠 Home**; bấm để hủy bước nhập đang chờ, đóng phiên đăng nhập tạm và về
bảng điều khiển. `/home` hoặc `/start` cũng mở lại giao diện. Tin chứa API_ID/API hash/OTP/mật khẩu
vẫn được cố xóa riêng; kết quả tác vụ cũ không ghi đè màn hình Home vừa mở.

### Nút cập nhật và lệnh Linux / Termux

Bấm **🔎 Kiểm tra cập nhật** ở menu chính hoặc **Cài đặt**: hành vi giống `/updatecheck`.
Có bản mới thì báo **số commit mới hơn** và hỏi **✅ Có, cập nhật / ❌ Không**. Chưa bấm Có
thì không clone, cài thư viện, tạo snapshot hay thay code; đã mới nhất thì chỉ báo commit.
Nút này và `/updatecheck` cũng có ở màn hình khởi tạo khi chưa nhập API.

Sau khi bản mới **khởi động lại và kết nối Telegram thành công**, bot gửi tin riêng
**“✅ Đã cập nhật xong!”**, kèm commit và đường dẫn snapshot. Nếu chưa gửi được (mạng, chưa
nhấn Start...), trạng thái được giữ để thử lại khi gửi `/start` hoặc khởi động lại; gửi thành
công thì không lặp ở lần `/start` sau. Cập nhật qua Userbot báo trong Saved Messages.
`.update-status/` chỉ lưu metadata commit/snapshot và nơi nhận, không lưu API/token/session;
thư mục này được Git ignore và không đưa vào snapshot.

Trên Linux hoặc Termux, admin nhắn riêng với bot:

```text
/shell uptime
/shell {uptime}
/shell ls -la
/shell fastfetch
/shell df -h | head
```

Hai dòng đầu đều chạy `uptime`. Với `/shell lệnh`, bot chạy lệnh shell tại thư mục repo,
trả stdout + stderr và exit code. Hỗ trợ lệnh có tham số/pipeline; không có stdin tương tác.
Không giới hạn vào `uptime`: chạy lệnh có sẵn trên máy (`fastfetch` cần được cài trước).
Mỗi lúc chỉ chạy một lệnh, timeout 30 giây; dừng nhóm tiến trình khi timeout/hủy hoặc output
vượt 64 KiB. Kết quả gửi Telegram được rút gọn để không vượt giới hạn tin nhắn.

**Đây là quyền chạy lệnh thật với quyền của tiến trình bot, không phải sandbox.** Không chạy
bot bằng root; không đưa quyền admin/token cho người khác. Bot bỏ các biến môi trường nhạy
cảm khỏi tiến trình con và cố che key/token đã biết trong kết quả, nhưng không thể bảo đảm
che được dữ liệu bí mật đã mã hóa/biến đổi. Không dùng lệnh in `.env`, session hay private key
vào chat. `/shell` chỉ chấp nhận đúng `ADMIN_ID`, chat riêng, và chỉ trên Linux/Termux; cũng dùng được
ở màn hình khởi tạo trước khi nhập API. Không tự chạy lệnh của người khác hoặc output có sẵn.

### Cài đặt bằng nút bấm và `/reset`

Mở **Cài đặt** hoặc gửi `/settings`: có các nút đăng nhập, API Telegram, tên, thành phố,
múi giờ, mẫu tên/bio, ngôn ngữ, thời tiết, username/key Last.fm, quản lý random và **Đặt lại cấu hình**.
Trong mục Random, bấm **Thêm random**, chọn trang bằng mũi tên hoặc bấm nút thùng rác cạnh
một mục và xác nhận để xóa; không cần nhớ lệnh/UID.

Muốn làm lại từ đầu, admin gửi `/reset` hoặc bấm **Đặt lại cấu hình → Xác nhận reset**:

- Chỉ admin đã cấu hình, trong chat riêng, mới được reset. Không xóa gì nếu chưa xác nhận.
  Nút xác nhận dùng một lần, hết hạn sau 5 phút; bấm **Hủy** để giữ cấu hình.
- Bot dừng cập nhật profile, đóng kết nối rồi đặt lại `.env` chỉ còn đúng **hai khóa**:
  `BOT_TOKEN` và `ADMIN_ID`, với giá trị hiện tại. Xóa cả API/key cũ, session string, thiết
  lập tên/bio và các biến cũ trong `.env`; không tạo bản sao chứa key cũ.
- Dọn các file session cục bộ `bot.session`, `helper_bot_session.session`, session đang
  cấu hình và journal/wal/shm của chúng trong repo. Không xóa symlink/session ngoài repo,
  không xóa code hoặc `name.txt`. Nếu có file ngoài repo hay lỗi quyền dọn file, kiểm tra
  thủ công; không xem reset là cách thu hồi mọi bản sao session.
- Bot tự restart vào màn hình cài đặt: nhập lại API riêng và đăng nhập Telegram bằng nút.
  `/reset` cũng dùng được ở màn hình khởi tạo khi chưa có API.
- Reset chỉ xóa cấu hình/phiên **trên máy chạy bot**, không xóa lịch sử chat, không thu hồi
  API key/token tại dịch vụ cấp key hay chấm dứt mọi phiên Telegram từ xa.

### Các từ khóa để viết mẫu tên / bio

| Từ khóa | Ý nghĩa |
| --- | --- |
| `{base_name}` | Tên cố định đã đặt bằng `.name` |
| `{random}` | Một dòng ngẫu nhiên trong `name.txt` |
| `{gmt}` | GMT của múi giờ hiện tại, ví dụ `GMT +7` |
| `HH:mm`, `HH:mm:ss` | Giờ:phút, hoặc giờ:phút:giây |
| `DD/MM`, `DD/MM/YYYY` | Ngày/tháng, hoặc ngày/tháng/năm |
| `hh`, `ampm` | Giờ 12 tiếng, AM/PM |
| `{thu}`, `{thu_ngan}` | Thứ đầy đủ / viết gọn theo ngôn ngữ |
| `{day}`, `{day_short}` | Thứ tiếng Anh đầy đủ / viết gọn |
| `{city}` | Thành phố |
| `{weather}`, `{weather_short}`, `{weather_medium}`, `{weather_full}` | Thời tiết các mức độ dài |
| `{temp}`, `{feels_like}`, `{humidity}`, `{wind}` | Nhiệt độ, cảm giác thực, độ ẩm, gió |
| `{weather_desc}`, `{weather_icon}`, `{sunrise}`, `{sunset}` | Mô tả, icon, bình minh, hoàng hôn |
| `{music}`, `{track}`, `{artist}`, `{album}`, `{scrobbles}` | Dữ liệu Last.fm |
| `{music_or_weather}` | Nhạc khi đang phát; thời tiết khi không phát |

Ví dụ đổi bio: `.bioformat {music_or_weather} ⏰ HH:mm`.
Bot cắt tên ở **64 ký tự**, bio ở **70 ký tự**. Có `ss` trong mẫu không làm bot đổi mỗi giây;
chu kỳ tự động vẫn khoảng một phút, có thể lâu hơn nếu Telegram yêu cầu chờ.

## 4. File `.env`: mục nào cần điền?

`.env.example` cố ý **để trống tất cả giá trị**. Bot tạo/ghi `.env` thật trên máy bạn khi cài qua chat.
Nếu muốn tự chỉnh, sao chép `.env.example` thành `.env` rồi điền bằng trình soạn thảo.
Không ghi key/token vào lệnh shell hoặc gửi chúng lên GitHub.

| Biến | Bắt buộc? / mặc định khi trống |
| --- | --- |
| `API_ID`, `API_HASH` | Bắt buộc cho Userbot; có thể nhập qua chat sau khi bot khởi chạy bằng token + admin |
| `SESSION_STRING` | Bot tự lưu sau khi đăng nhập trong chat; định dạng Telethon `StringSession` |
| `SESSION_NAME` | `bot` — dùng khi đăng nhập bằng file session |
| `BOT_TOKEN` | Tùy chọn; để trống thì chỉ chạy Userbot |
| `ADMIN_ID` | Bắt buộc khi dùng Helper Bot; bot chỉ nhận cấu hình từ ID số này, không tự đổi sau đăng nhập |
| `BASE_NAME` | Tên của bạn; mặc định là chữ `tên` nếu chưa đặt |
| `TIMEZONE`, `LANGUAGE` | `Asia/Ho_Chi_Minh`, `vi` |
| `NAME_FORMAT` | `{base_name} \| HH:mm - DD/MM \| {gmt} \| {random}` |
| `BIO_FORMAT` | `{weather} ⏰ HH:mm` |
| `CITY` | `Bac Ninh`; đổi sang thành phố của bạn nếu dùng thời tiết |
| `WEATHER_API` | Tùy chọn: key riêng OpenWeatherMap; không có thì dùng wttr.in |
| `LASTFM_USERNAME`, `LASTFM_API_KEY` | Tùy chọn, nhưng muốn lấy nhạc phải có cả hai |

Key Last.fm: https://www.last.fm/api/account/create. Liên kết trình nghe nhạc với Last.fm
hoặc cài scrobbler trước; bot không đăng nhập trực tiếp Spotify/Apple Music.
Key thời tiết: https://home.openweathermap.org/api_keys. Nếu cả nguồn thời tiết đều lỗi,
bot chỉ hiện tên thành phố. Sau khi sửa `.env` bằng tay, khởi động lại bot để nạp cấu hình.

## 5. Chạy nền và cập nhật

Nếu máy đã cài PM2, chạy từ thư mục repo (dừng bản terminal trước):

```bash
pm2 start ./tgname --name tg-name --cwd "$PWD"
pm2 save
```

- Xem log: `pm2 logs tg-name`.
- Khởi động lại sau khi sửa cấu hình: `pm2 restart tg-name`.
- Dừng: `pm2 stop tg-name`.

VPS hay mất mạng: `run.sh` chạy lại binary khi tiến trình thoát, còn bên trong bot tự dựng
lại client với backoff 1s → 30s mỗi khi kết nối rớt, nên mất mạng tạm thời không cần restart
thủ công. Session hết hạn thật thì bot thoát với mã 2 và báo, không thử lại vô ích.

Máy hay bị văng hoặc reboot: mở Helper Bot → **⚙️ Cài đặt** → nút **🚀 Chạy cùng hệ điều hành**.
Bot tự dựng systemd user unit (`Restart=always`, thử `enable-linger` để chạy cả trước khi đăng nhập);
trên Termux thì ghi `~/.termux/boot/start-tg-name.sh` (cần app Termux:Boot); máy không có cả hai
thì thêm dòng `@reboot` vào crontab. Bấm lại để tắt. Không cần sudo.

Gửi `.updatecheck` trên Userbot hoặc `/updatecheck` cho Helper Bot để **kiểm tra trước**.
Bot so sánh với nhánh **main** của https://github.com/thinhzero/tg-name, fetch lịch sử Git
để đếm chính xác số commit nhưng **không clone/checkout, cài thư viện hay đổi code** ở bước này.

- Có bản mới: hiện số commit và commit đích, hỏi **✅ Có, cập nhật / ❌ Không** trong cùng panel.
- Chọn **Không**, về Home hoặc không xác nhận: không áp dụng cập nhật. Xác nhận hết hạn sau 5 phút,
  dùng một lần, gắn với admin và bản bot nhận yêu cầu; không khóa/chặn các bản bot khác đang test.
- Chỉ sau khi chọn **Có**: clone tạm, build thử commit mới (dùng module cache sẵn có, không tải
  mạng), tạo snapshot code hiện tại, cập nhật fast-forward **đúng commit đã xác nhận**, rồi tự
  restart bản đang xử lý. `run.sh` build lại binary lúc khởi động.
- Trên Userbot (không gửi được nút inline), tin kết quả có lệnh `.updateconfirm TOKEN` và
  `.updatecancel TOKEN`; dùng đúng mã bot trả về, không phải token đăng nhập Telegram/GitHub.

Snapshot nằm tại **`snapshots/<thời-gian-UTC>-<commit-cũ>-<mã>/`** trong thư mục bot:

- `code/` chứa các file source/text được Git theo dõi và source mới chưa commit, không lấy file bị ignore.
- `snapshot.json` ghi commit trước/sau, danh sách file và file đã che/bỏ qua; không chứa giá trị key.
- Không sao chép `.git`, `.env` thật/bản sao, session, khóa riêng, database, archive/binary, virtualenv,
  cache, log, `name.txt` cá nhân hay các snapshot cũ. Các literal token/API/session trong source
  được nhận diện và key đã biết được che; snapshot không phải bản sao cấu hình/đăng nhập.
- Snapshot được tạo **trước khi cài thư viện/thay code**, vẫn còn sau cập nhật hoặc nếu bước sau lỗi.
  Không tạo được snapshot thì dừng. Thư mục này được Git ignore, không tự push hay tự xóa bản cũ.
- Khi phục hồi thủ công, chỉ lấy source cần thiết từ `code/`, giữ `.env`/session hiện tại; xem trường
  `redacted` trong `snapshot.json` nếu source cũ có literal khóa cần nhập lại.

`.env`, `name.txt`, session và remote `origin` được giữ nguyên. Nếu code đã sửa cục bộ,
có commit riêng hoặc file mới trùng file của bạn, bot dừng cập nhật thay vì ghi đè.
Hãy lưu/giải quyết các sửa đổi đó thủ công; **không cần `git reset --hard`**.
Build lỗi sẽ không restart và không đổi code đang chạy.
Máy cần Git, quyền ghi repo và Go toolchain (hoặc để `run.sh` tự tải).
Bot kiểm tra chính thư mục chứa mã nguồn, không phụ thuộc thư mục terminal hay biến `GIT_DIR`
được kế thừa. Lỗi thiếu `.git`, chạy trong repo cha và quyền sở hữu Git có thông báo riêng;
không tự đổi `safe.directory`, xóa file hay bắt chuyển `.env`/session sang clone khác.

Nếu bản cũ chưa có `.updatecheck`: dừng bot, chạy `git pull --ff-only`, rồi `./run.sh` lại.
Repo này công khai nên chức năng cập nhật **không cần GitHub token**.
