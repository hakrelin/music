package kugou

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 分享短链 → 302 到普通歌单页 → 解析出 specialid 并取到曲目。
func TestPlaylistResolvesShortLink(t *testing.T) {
	songs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/special/song" {
			t.Fatalf("意外路径 %s", r.URL.Path)
		}
		if r.URL.Query().Get("specialid") != "8525700" {
			t.Fatalf("specialid = %q", r.URL.Query().Get("specialid"))
		}
		fmt.Fprint(w, `{"status":1,"data":{"total":1,"info":[
          {"filename":"浅影阿 - 牡丹亭","hash":"E3DDA5DFCDC44BCF146E2BDC3916779A","duration":180}]}}`)
	}))
	defer songs.Close()

	// 短链服务：/abc → 302 到 www.kugou.com/yy/special/single/8525700.html
	short := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://www.kugou.com/yy/special/single/8525700.html", http.StatusFound)
	}))
	defer short.Close()

	p := New(Config{})
	p.mobileBase = songs.URL

	pl, tracks, err := p.Playlist(context.Background(), short.URL+"/abc")
	if err != nil {
		t.Fatalf("Playlist: %v", err)
	}
	if pl.ID != "8525700" || len(tracks) != 1 || tracks[0].Name != "牡丹亭" {
		t.Fatalf("解析结果不对: %+v %+v", pl, tracks)
	}
}

// 短链落到精选集（global_collection_id）时给明确提示。
func TestPlaylistShortLinkToCollection(t *testing.T) {
	short := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://m.kugou.com/share/zlist.html?global_collection_id=collection_3_591535521_253_0", http.StatusFound)
	}))
	defer short.Close()

	p := New(Config{})
	_, _, err := p.Playlist(context.Background(), short.URL+"/1eVt1e9G8V2")
	if err == nil || !strings.Contains(err.Error(), "精选集") {
		t.Fatalf("应提示精选集不支持，实际: %v", err)
	}
}

// 直接贴精选集链接/ID 同样拦下。
func TestPlaylistRejectsCollectionStrings(t *testing.T) {
	p := New(Config{})
	for _, in := range []string{
		"collection_3_591535521_253_0",
		"https://m.kugou.com/plist/list/collection_3_591535521_253_0?json=true",
	} {
		if _, _, err := p.Playlist(context.Background(), in); err == nil || !strings.Contains(err.Error(), "精选集") {
			t.Fatalf("%q 应报精选集错误，实际: %v", in, err)
		}
	}
}

// 不认识的链接给出可操作提示，而不是「ID 不合法」。
func TestPlaylistUnknownLinkHint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html>nope</html>")
	}))
	defer srv.Close()

	p := New(Config{})
	_, _, err := p.Playlist(context.Background(), srv.URL+"/whatever")
	if err == nil || !strings.Contains(err.Error(), "没找到歌单 ID") {
		t.Fatalf("提示不对: %v", err)
	}
}

// 纯数字 ID 与普通歌单链接都能直接解析。
func TestResolvePlaylistIDForms(t *testing.T) {
	p := New(Config{})
	cases := map[string]string{
		"8525700":                                                "8525700",
		"https://www.kugou.com/yy/special/single/8525700.html":   "8525700",
		"https://m.kugou.com/plist/list/123456?json=true":        "123456",
		"http://www.kugou.com/yy/special/single/539039.html?x=1": "539039",
	}
	for in, want := range cases {
		got, err := p.resolvePlaylistID(context.Background(), in)
		if err != nil {
			t.Fatalf("%q → 错误 %v", in, err)
		}
		if got != want {
			t.Fatalf("%q → %q, want %q", in, got, want)
		}
	}
}
