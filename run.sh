#!/bin/sh
# Cài Go nếu thiếu (hoặc quá cũ), build binary tgname, rồi chạy. Không cần Python.
set -eu

DIR=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
cd "$DIR"

GO_MIN_MINOR=25
GO_VERSION=1.25.0
GO_LOCAL="$DIR/.go"
BIN="$DIR/tgname"

detect_platform() {
	os=$(uname -s | tr '[:upper:]' '[:lower:]')
	case "$os" in
		linux*|android*) os=linux ;;
		darwin*) os=darwin ;;
		*) printf '[❌] Hệ điều hành chưa hỗ trợ tự tải Go: %s\n' "$os" >&2; exit 1 ;;
	esac
	arch=$(uname -m)
	case "$arch" in
		x86_64|amd64) arch=amd64 ;;
		aarch64|arm64) arch=arm64 ;;
		armv6l|armv7l|arm*) arch=armv6l ;;
		*) printf '[❌] Kiến trúc chưa hỗ trợ tự tải Go: %s\n' "$arch" >&2; exit 1 ;;
	esac
	printf '%s-%s\n' "$os" "$arch"
}

go_ok() {
	[ -x "$1" ] || return 1
	ver=$("$1" env GOVERSION 2>/dev/null || true)
	minor=$(printf '%s' "$ver" | sed -n 's/^go1\.\([0-9][0-9]*\).*/\1/p')
	[ -n "$minor" ] && [ "$minor" -ge "$GO_MIN_MINOR" ]
}

pick_go() {
	if command -v go >/dev/null 2>&1; then
		sys_go=$(command -v go)
		if go_ok "$sys_go"; then
			printf '%s\n' "$sys_go"
			return 0
		fi
	fi
	if go_ok "$GO_LOCAL/bin/go"; then
		printf '%s\n' "$GO_LOCAL/bin/go"
		return 0
	fi
	return 1
}

install_go() {
	plat=$(detect_platform)
	url="https://go.dev/dl/go${GO_VERSION}.${plat}.tar.gz"
	printf '[📦] Cần Go >= 1.%s, đang tải go%s (%s)...\n' "$GO_MIN_MINOR" "$GO_VERSION" "$plat"
	tmp=$(mktemp -d)
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL "$url" -o "$tmp/go.tar.gz"
	elif command -v wget >/dev/null 2>&1; then
		wget -q "$url" -O "$tmp/go.tar.gz"
	else
		rm -rf "$tmp"
		printf '[❌] Cần curl hoặc wget để tải Go.\n' >&2
		exit 1
	fi
	rm -rf "$GO_LOCAL"
	mkdir -p "$GO_LOCAL"
	tar -xzf "$tmp/go.tar.gz" -C "$GO_LOCAL" --strip-components=1
	rm -rf "$tmp"
	printf '[✅] Go cài cục bộ tại %s (không đụng hệ thống).\n' "$GO_LOCAL"
}

current_head() {
	git rev-parse HEAD 2>/dev/null || true
}

needs_build() {
	[ -x "$BIN" ] || return 0
	head=$(current_head)
	# Không có git thì dùng luôn binary đang có.
	[ -n "$head" ] || return 1
	stamp=$(cat "$DIR/.tgname.commit" 2>/dev/null || true)
	[ "$stamp" != "$head" ]
}

ensure_go() {
	if [ -z "${GO:-}" ]; then
		if ! GO=$(pick_go); then
			install_go
			GO="$GO_LOCAL/bin/go"
		fi
	fi
}

build_bin() {
	ensure_go
	printf '[🔨] Build bằng %s (%s)...\n' "$GO" "$("$GO" version)"
	# -p 1 -gcflags=all=-c=1 + GOGC=50 giữ đỉnh RAM thấp cho VPS 1-2 GB RAM.
	CGO_ENABLED=0 GOGC=50 "$GO" build -p 1 -gcflags=all=-c=1 -trimpath -ldflags='-s -w' -o "$BIN" .
	head=$(current_head)
	if [ -n "$head" ]; then
		printf '%s\n' "$head" > "$DIR/.tgname.commit"
	fi
}

if [ ! -f .env ]; then
	printf '[❌] Thiếu .env. Chạy: cp -n .env.example .env rồi điền BOT_TOKEN + ADMIN_ID\n' >&2
	printf '     (hoặc thêm API_ID + API_HASH), sau đó chạy lại ./run.sh.\n' >&2
	exit 1
fi

if needs_build; then
	printf '[ℹ️] Lần build đầu mất vài phút (tải + biên dịch gotd/td).\n'
	build_bin
fi

printf '[🚀] Chạy %s\n' "$BIN"
trap 'exit 0' INT TERM
set +e
while :; do
	"$BIN"
	code=$?
	# 0 = dừng sạch (Ctrl+C), 2 = sai session/token không tự khỏi.
	if [ "$code" -eq 0 ] || [ "$code" -eq 2 ]; then
		exit "$code"
	fi
	# 75 = chủ động restart sau /reset hoặc tự cập nhật code: chỉ build lại nếu HEAD đổi.
	if [ "$code" -eq 75 ]; then
		printf '[🔄] Khởi động lại theo yêu cầu...\n'
		if needs_build; then
			build_bin || exit 1
		fi
		continue
	fi
	printf '[🔄] Bot thoát với mã %s, chạy lại sau 5s (Ctrl+C để dừng)...\n' "$code"
	sleep 5
done
