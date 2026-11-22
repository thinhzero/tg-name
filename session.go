package main

// Bọc session.TelethonSession thành JSON mà gotd Loader đọc được.

import (
	"context"
	"encoding/json"

	"github.com/gotd/td/session"
)

type sessionJSON struct {
	Version int          `json:"version"`
	Data    session.Data `json:"data"`
}

func marshalSession(data *session.Data) ([]byte, error) {
	return json.Marshal(sessionJSON{Version: 1, Data: *data})
}

// telethonStorage nạp SESSION_STRING của Telethon; không ghi đè để bản Python còn dùng.
type telethonStorage struct {
	value string
}

func (s *telethonStorage) LoadSession(context.Context) ([]byte, error) {
	data, err := session.TelethonSession(s.value)
	if err != nil {
		return nil, err
	}
	return marshalSession(data)
}

func (s *telethonStorage) StoreSession(context.Context, []byte) error {
	return nil
}
