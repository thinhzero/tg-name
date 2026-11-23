package main

// Telethon StringSession: gotd chỉ đọc được định dạng này, không ghi ra.
// Bản Python ghi SESSION_STRING sau khi đăng nhập, nên bản Go phải tự encode
// để .env còn dùng lại được (không bắt đăng nhập lại, đổi runtime không mất session).

import (
	"encoding/base64"
	"encoding/binary"
	"net"
	"strconv"

	"github.com/gotd/td/session"
	"github.com/gotd/td/telegram/dcs"
)

// telethonVersion là byte phiên bản Telethon chấp nhận ('1').
const telethonVersion = '1'

// encodeTelethonSession dựng chuỗi StringSession từ dữ liệu gotd.
func encodeTelethonSession(data *session.Data) (string, error) {
	addr := data.Addr
	if addr == "" {
		// gotd không lưu Addr khi ghi session: sau khi đăng nhập mới, data chỉ
		// có DC và auth key. Tra IP thật của DC đó, nếu không Telethon không
		// dùng lại được session.
		addr = dcAddress(data.DC)
	}
	host, portText, err := net.SplitHostPort(addr)
	if err != nil {
		host, portText = addr, "443"
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port <= 0 || port > 65535 {
		port = 443
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return "", errNotAnIP{host}
	}
	ip4 := ip.To4()

	// | DC (1) | IP (4 hoặc 16) | port (2, big endian) | auth key (256) |
	ipLen := 4
	if ip4 == nil {
		ipLen = 16
	}
	if len(data.AuthKey) != 256 {
		return "", errBadAuthKey{len(data.AuthKey)}
	}
	buf := make([]byte, 1+ipLen+2+256)
	buf[0] = byte(data.DC)
	if ip4 != nil {
		copy(buf[1:5], ip4)
	} else {
		copy(buf[1:17], ip.To16())
	}
	binary.BigEndian.PutUint16(buf[1+ipLen:3+ipLen], uint16(port))
	copy(buf[3+ipLen:], data.AuthKey)

	encoded := base64.URLEncoding.EncodeToString(buf)
	return string(telethonVersion) + encoded, nil
}

// dcAddress trả IP:port của DC chính, lấy từ bảng DC production của gotd.
func dcAddress(dc int) string {
	for _, option := range dcs.Prod().Options {
		// Bỏ qua DC media-only và IPv6: Telethon lưu một địa chỉ, và IPv4
		// chạy được ở mọi nơi. Static trùng ID nên bỏ để không lấy nhầm.
		if option.ID != dc || option.MediaOnly || option.Ipv6 || option.Static {
			continue
		}
		return net.JoinHostPort(option.IPAddress, strconv.Itoa(option.Port))
	}
	return ""
}

type errNotAnIP struct{ host string }

func (e errNotAnIP) Error() string {
	return "session address không phải IP (Telethon cần IP, không nhận tên miền): " + e.host
}

type errBadAuthKey struct{ size int }

func (e errBadAuthKey) Error() string {
	return "auth key dài " + strconv.Itoa(e.size) + " byte, Telethon cần đúng 256"
}
