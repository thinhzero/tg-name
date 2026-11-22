package main

// random_names: đọc name.txt, UID = sha256(text)[:12] như bản Python.

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
)

type RandomEntry struct {
	UID  string
	Text string
}

type RandomNames struct {
	path string
}

func uid(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])[:12]
}

// Entries đọc lại mỗi lần để nhận thay đổi khi sửa name.txt bằng tay.
func (r *RandomNames) Entries() []RandomEntry {
	raw, err := os.ReadFile(r.path)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []RandomEntry
	for _, line := range strings.Split(string(raw), "\n") {
		value := strings.TrimSpace(strings.TrimPrefix(line, "\ufeff"))
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, RandomEntry{UID: uid(value), Text: value})
	}
	return out
}

func (r *RandomNames) Choose() string {
	entries := r.Entries()
	if len(entries) == 0 {
		return ""
	}
	return entries[rand.Intn(len(entries))].Text
}

func (r *RandomNames) Add(text string) ([]RandomEntry, error) {
	entries := r.Entries()
	existing := map[string]bool{}
	for _, e := range entries {
		existing[e.Text] = true
	}
	var added []RandomEntry
	for _, line := range strings.Split(text, "\n") {
		value := strings.TrimSpace(line)
		if value == "" || existing[value] {
			continue
		}
		existing[value] = true
		added = append(added, RandomEntry{UID: uid(value), Text: value})
	}
	if len(added) == 0 {
		return nil, nil
	}
	return added, r.write(append(entries, added...))
}

func (r *RandomNames) Remove(id string) (*RandomEntry, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	entries := r.Entries()
	var matched []RandomEntry
	var kept []RandomEntry
	for _, e := range entries {
		if e.UID == id {
			matched = append(matched, e)
		} else {
			kept = append(kept, e)
		}
	}
	// Không xóa nếu hash trùng (rất hiếm) để tránh mất dữ liệu.
	if len(matched) != 1 {
		return nil, nil
	}
	return &matched[0], r.write(kept)
}

func (r *RandomNames) write(entries []RandomEntry) error {
	var b strings.Builder
	for _, e := range entries {
		b.WriteString(e.Text)
		b.WriteByte('\n')
	}
	tmp, err := os.CreateTemp(filepath.Dir(r.path), ".name-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.WriteString(b.String()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, r.path)
}

func (r *RandomNames) RemoveByIndex(index int) (*RandomEntry, error) {
	entries := r.Entries()
	if index < 0 || index >= len(entries) {
		return nil, fmt.Errorf("index out of range")
	}
	removed := entries[index]
	kept := append(append([]RandomEntry{}, entries[:index]...), entries[index+1:]...)
	return &removed, r.write(kept)
}
