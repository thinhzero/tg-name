#!/bin/sh
# Cài Go nếu thiếu, build binary tgname, rồi chạy. Không cần Python.
set -eu

DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
cd "$DIR"

GO_MIN_MINOR=21
GO_VERSION=1.23.4
GO_TARBALL="go${GO_VERSION}.linux-amd64.tar.gz"
GO_URL="https://go.dev/dl/${GO_TARBALL}"
GO_LOCAL="$DIR/.go"
BIN="$DIR/tgname"

have_go() {
    command -v go >/dev/null 2>&1 && return 0
    [ -x "$GO_LOCAL/bin/go" ] && return 0
    return 1
}

go_bin() {
    if command -v go >/dev/null 2>&1; then
        command -v go
    else
        printf '%s\n' "$GO_LOCAL/bin/go"
    fi
}

install_go() {
    printf '[📦] Chưa có Go, tải %s (~70MB)...\n' "$GO_VERSION"
    tmp=$(mktemp -d)
    trap 'rm -rf "$tmp"' EXIT
    if command -v curl >/dev/null 2>&1; then
        curl -fsSL "$GO_URL" -o "$tmp/go.tar.gz"
    elif command -v wget >/dev/null 2>&1; then
        wget -q "$GO_URL" -O "$tmp/go.tar.gz"
    else
        printf '[❌] Cần curl hoặc wget để tải Go.\n' >&2
        exit 1
    fi
    mkdir -p "$GO_LOCAL"
    tar -xzf "$tmp/go.tar.gz" -C "$GO_LOCAL" --strip-components=1
    printf '[✅] Go cài cục bộ tại %s (không đụng hệ thống).\n' "$GO_LOCAL"
}

if ! have_go; then
    install_go
fi

GO=$(go_bin)
printf '[🔨] Build bằng %s (%s)...\n' "$GO" "$("$GO" version)"
printf '[ℹ️] Lần build đầu mất vài phút (tải + biên dịch gotd/td).\n'

"$GO" build -trimpath -ldflags='-s -w' -o "$BIN" .

if [ ! -f .env ]; then
    printf '[❌] Thiếu .env. Tạo .env với API_ID, API_HASH, BOT_TOKEN, ADMIN_ID rồi chạy lại;\n' >&2
    printf '     Helper Bot sẽ hướng dẫn đăng nhập Telegram ngay trong chat.\n' >&2
    exit 1
fi

printf '[🚀] Chạy %s\n' "$BIN"
# Tự lên lại nếu tiến trình văng; Ctrl+C thoát hẳn (exit 0).
# Tạm tắt -e trong vòng lặp: binary thoát mã khác 0 là chuyện phải xử lý, không phải lỗi script.
set +e
while :; do
    "$BIN"
    code=$?
    [ "$code" -eq 0 ] && break
    printf '[🔄] Bot thoát với mã %s, chạy lại sau 5s (Ctrl+C để dừng)...\n' "$code"
    sleep 5
done
