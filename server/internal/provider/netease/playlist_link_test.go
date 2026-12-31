package netease

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

type shareTransport func(*http.Request) (*http.Response, error)

func (f shareTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestSharePlaylistLinks(t *testing.T) {
	p := New(Config{Cookie: "MUSIC_U=test"})
	calls := 0
	p.client.Transport = shareTransport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "163cn.tv" || r.URL.Scheme != "https" || r.Header.Get("Cookie") != "" {
			t.Fatalf("unexpected request: %v", r.URL)
		}
		target := "https://music.163.com/m/playlist?id=17572244966&userid=515"
		switch r.URL.Path {
		case "/loop":
			target = "/loop"
		case "/invalid":
			target = "https://unknown.example/playlist?id=1"
		case "/song":
			target = "https://music.163.com/song?id=123"
		}
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": {target}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})
	ctx := context.Background()
	for _, input := range []string{"17572244966", "https://music.163.com/#/playlist?id=17572244966&userid=9", "https://y.music.163.com/m/playlist?id=17572244966", "https://music.163.com/playlist/17572244966", "分享歌单 https://163cn.tv/bouAjcxP （来自网易云）"} {
		id, err := p.resolvePlaylistID(ctx, input)
		if err != nil || id != 17572244966 {
			t.Errorf("%s: %d, %v", input, id, err)
		}
	}
	if calls != 1 {
		t.Fatalf("unexpected requests: %d", calls)
	}
	for _, input := range []string{"https://163cn.tv/invalid", "https://163cn.tv/song", "https://163cn.tv/loop", "https://163cn.tv.fake.test/bouAjcxP", "https://music.163.com/playlist?userid=123", "https://music.163.com/song?id=1", "https://163cn.tv/", "0", "-1"} {
		if id, err := p.resolvePlaylistID(ctx, input); err == nil {
			t.Errorf("accepted %q: %d", input, id)
		}
	}
	if calls != 6 {
		t.Errorf("redirect count: %d", calls)
	}
}
