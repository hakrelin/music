package bilibili

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFavoriteRefs(t *testing.T) {
	p := New(Config{})
	ctx := context.Background()
	for _, s := range []string{
		"12345", "ml12345", "ML12345",
		"https://space.bilibili.com/666/favlist?fid=12345&ftype=create",
		"分享收藏夹 https://www.bilibili.com/medialist/detail/ml12345?from=app 快来听",
		"https://www.bilibili.com/list/ml12345?bvid=BV1xx411c7mD",
		"https://www.bilibili.com/medialist/play/ml12345/BV1xx411c7mD",
		"https://www.bilibili.com/h5/share/favlist?fid=12345",
	} {
		_, id, err := p.playlistRef(ctx, s)
		if err != nil || id != 12345 {
			t.Errorf("%q: %d %v", s, id, err)
		}
	}
	for _, s := range []string{"ml0", "ml9999999999999999999", "https://space.bilibili.com/999/favlist", "https://example.org/list/ml12345", "https://space.bilibili.com/9/favlist?fid=123&ftype=season"} {
		if _, _, err := p.playlistRef(ctx, s); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	video, folder, err := p.playlistRef(ctx, "https://www.bilibili.com/video/BV1xx411c7mD?p=2")
	if err != nil || folder != 0 || !strings.HasSuffix(video, "?p=2") {
		t.Fatalf("video reference changed: %s %d %v", video, folder, err)
	}
}

type favoriteTransport func(*http.Request) (*http.Response, error)

func (f favoriteTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFavoriteShortLink(t *testing.T) {
	p := New(Config{UseLogin: true, Cookie: "SESSDATA=test"})
	p.client.Transport = favoriteTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "b23.tv" || r.Header.Get("Cookie") != "" {
			t.Fatal("unexpected short link request")
		}
		target := "https://www.bilibili.com/list/ml12345"
		if r.URL.Path == "/invalid" {
			target = "https://other.example/list/ml12345"
		}
		return &http.Response{StatusCode: 302, Header: http.Header{"Location": {target}}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})
	if _, id, err := p.playlistRef(context.Background(), "【我的收藏夹】 https://b23.tv/abc123"); err != nil || id != 12345 {
		t.Fatalf("short link: %d %v", id, err)
	}
	if _, _, err := p.playlistRef(context.Background(), "https://b23.tv/invalid"); err == nil {
		t.Fatal("accepted unrelated redirect")
	}
}

func TestFavoritePage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if r.URL.Path != "/x/v3/fav/resource/list" || r.Header.Get("Cookie") != "" || q.Get("ps") != "20" || q.Get("media_id") != "12345" {
			t.Errorf("unexpected favorites request %s", r.URL)
		}
		switch q.Get("pn") {
		case "1":
			fmt.Fprint(w, `{"code":0,"data":{"info":{"id":12345,"title":"听歌 &amp; 收藏","media_count":21,"upper":{"name":"晚茶"}},"medias":[
    {"type":2,"bvid":"BV1xx411c7mD","title":"<b>春</b>","cover":"//i0.hdslb.com/a.jpg","duration":90,"upper":{"mid":345,"name":"甲"}},
    {"type":2,"bv_id":"BV1xx411c7mE","title":"夏","page":5,"duration":1234},
    {"type":2,"bvid":"BV1xx411c7mD","title":"重复"},
    {"type":2,"bvid":"BV1xx411c7mF","title":"已失效视频","attr":9},
    {"type":2,"bvid":"invalid","title":"无效"},
    {"type":12,"title":"音频"}]}}`)
		case "2":
			fmt.Fprint(w, `{"code":0,"data":{"info":{"id":12345,"media_count":21},"medias":[{"type":2,"title":"秋","bvid":"BV1xx411c7mG"}]}}`)
		default:
			t.Error("unexpected page")
		}
	}))
	defer srv.Close()
	p := New(Config{UseLogin: true, Cookie: "SESSDATA=test"})
	p.apiBase = srv.URL
	ctx := context.Background()
	pl, tracks, err := p.Playlist(ctx, "ml12345")
	if err != nil || pl.Name != "听歌 & 收藏" || pl.Creator != "晚茶" || pl.PageSize != 20 || pl.Count != 21 || pl.Skipped != 4 || len(tracks) != 2 {
		t.Fatalf("page 1: %+v %+v %v", pl, tracks, err)
	}
	if tracks[0].AlbumID != "ml12345" || len(tracks[0].Artists) != 1 || tracks[0].Artists[0].ID != "345" {
		t.Fatal("收藏夹或 UP 主 ID 丢失")
	}
	if tracks[0].PartCount != 0 || tracks[1].PartCount != 5 {
		t.Fatalf("wrong part count: %+v", tracks)
	}
	if tracks[0].Name != "春" || tracks[0].Artist != "甲" || tracks[0].Source != "bili" || tracks[0].Duration != 90 || tracks[0].Cover != "https://i0.hdslb.com/a.jpg" || tracks[1].Duration != 0 {
		t.Fatalf("tracks: %+v", tracks)
	}
	_, tracks, err = p.PlaylistPage(ctx, pl.ID, 2)
	if err != nil || len(tracks) != 1 || tracks[0].Name != "秋" {
		t.Fatalf("page 2: %+v %v", tracks, err)
	}
}

func TestFavoriteVideoParts(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/x/player/pagelist" || r.URL.Query().Get("bvid") != "BV1xx411c7mE" || r.Header.Get("Cookie") != "" {
			t.Errorf("unexpected request: %s", r.URL)
		}
		fmt.Fprint(w, `{"code":0,"data":[
			{"page":1,"cid":101,"part":"序章","duration":90},
			{"page":2,"cid":102,"part":"春 &amp; 夏","duration":180},
			{"page":3,"cid":103,"part":"演示","duration":99}]}`)
	}))
	defer srv.Close()
	p := New(Config{UseLogin: true})
	p.apiBase = srv.URL
	_, parts, err := p.Playlist(context.Background(), "parts:BV1xx411c7mE")
	if err != nil || calls != 1 || len(parts) != 3 || parts[0].ID != "BV1xx411c7mE" {
		t.Fatalf("parts: %v %d %+v", err, calls, parts)
	}
	if parts[1].ID != "BV1xx411c7mE_p2" || parts[1].PartNumber != 2 || parts[1].PartTitle != "春 & 夏" ||
		parts[1].Duration != 180 || parts[2].ID != "BV1xx411c7mE_p3" {
		t.Fatalf("bad metadata: %+v", parts)
	}
	if err := p.Resolve(context.Background(), &parts[1]); err == nil || calls != 1 {
		t.Fatal("playback still requires login")
	}
}

func TestFavoriteUnavailable(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`{"code":-403,"message":"private","data":null}`, "未公开"},
		{`{"code":0,"data":{"info":{"id":12345,"media_count":0}}}`, "空的"},
		{`{"code":-412}`, "稍后重试"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, tc.body) }))
		p := New(Config{})
		p.apiBase = srv.URL
		_, _, err := p.Playlist(context.Background(), "12345")
		srv.Close()
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.body, err)
		}
	}
}
