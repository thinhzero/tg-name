package main

// Last.fm: bài đang nghe hoặc bài gần nhất.

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

type Music struct {
	IsPlaying bool
	Track     string
	Artist    string
	Album     string
	Scrobbles string
	Formatted string
}

func getLastfm(ctx context.Context, username, apiKey string) Music {
	username, apiKey = strings.TrimSpace(username), strings.TrimSpace(apiKey)
	if username == "" || apiKey == "" {
		return Music{}
	}
	rawURL := fmt.Sprintf("https://ws.audioscrobbler.com/2.0/?method=user.getrecenttracks&user=%s&api_key=%s&format=json&limit=1",
		url.QueryEscape(username), url.QueryEscape(apiKey))

	var data struct {
		RecentTracks struct {
			Track []struct {
				Name   string `json:"name"`
				Artist struct {
					Text string `json:"#text"`
				} `json:"artist"`
				Album struct {
					Text string `json:"#text"`
				} `json:"album"`
				Attr struct {
					NowPlaying string `json:"nowplaying"`
				} `json:"@attr"`
			} `json:"track"`
			Attr struct {
				Total string `json:"total"`
			} `json:"@attr"`
		} `json:"recenttracks"`
	}
	if err := fetchJSON(ctx, rawURL, map[string]string{"User-Agent": "TelegramProfileUpdater/1.0"}, &data); err != nil {
		logf("[LỖI Last.fm]: %v", err)
		return Music{}
	}
	tracks := data.RecentTracks.Track
	if len(tracks) == 0 {
		return Music{}
	}
	first := tracks[0]
	track := strings.TrimSpace(first.Name)
	artist := strings.TrimSpace(first.Artist.Text)
	m := Music{
		IsPlaying: first.Attr.NowPlaying == "true",
		Track:     track,
		Artist:    artist,
		Album:     strings.TrimSpace(first.Album.Text),
		Scrobbles: data.RecentTracks.Attr.Total,
	}
	icon := "🎵"
	if m.IsPlaying {
		icon = "🎧"
	}
	if track != "" && artist != "" {
		m.Formatted = fmt.Sprintf("%s %s - %s", icon, track, artist)
	} else {
		m.Formatted = track
	}
	return m
}
