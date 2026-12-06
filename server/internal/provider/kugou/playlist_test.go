package kugou

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 搜歌单：解析 specialid / 名称 / 播放量 / 封面模板。
func TestSearchPlaylists(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/search/special" {
			t.Fatalf("意外路径 %s", r.URL.Path)
		}
		if r.URL.Query().Get("keyword") != "东方" {
			t.Fatalf("keyword = %q", r.URL.Query().Get("keyword"))
		}
		fmt.Fprint(w, `{"status":1,"data":{"total":131,"info":[
          {"specialid":8525700,"specialname":"东方国风","playcount":5584595,
           "nickname":"官方歌单","songcount":144,
           "imgurl":"http://imge.kugou.com/soft/collection/{size}/20261027/20261027093011212521.jpg"}
        ]}}`)
	}))
	defer srv.Close()

	p := New(Config{})
	p.mobileBase = srv.URL
	pls, total, err := p.SearchPlaylists(context.Background(), "东方", 1, 20)
	if err != nil {
		t.Fatalf("SearchPlaylists: %v", err)
	}
	if total != 131 || len(pls) != 1 {
		t.Fatalf("total=%d len=%d", total, len(pls))
	}
	pl := pls[0]
	if pl.ID != "8525700" || pl.Name != "东方国风" || pl.Count != 144 {
		t.Fatalf("字段不对: %+v", pl)
	}
	if !strings.HasPrefix(pl.Cover, "https://imge.kugou.com/soft/collection/480/") {
		t.Fatalf("封面没展开模板: %q", pl.Cover)
	}
}

// 歌单详情：filename 拆分、hash 小写、分页取全。
func TestPlaylistDetail(t *testing.T) {
	pageCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/special/song" {
			t.Fatalf("意外路径 %s", r.URL.Path)
		}
		pageCalls++
		fmt.Fprint(w, `{"status":1,"data":{"total":2,"info":[
          {"filename":"浅影阿 - 牡丹亭","hash":"E3DDA5DFCDC44BCF146E2BDC3916779A","duration":180,"album_id":203271867},
          {"filename":"只有歌名","hash":"37A8F50A9EC3B267C3CC6BEC633D9C4A","duration":"239"}
        ]}}`)
	}))
	defer srv.Close()

	p := New(Config{})
	p.mobileBase = srv.URL
	pl, tracks, err := p.Playlist(context.Background(), "8525700")
	if err != nil {
		t.Fatalf("Playlist: %v", err)
	}
	if len(tracks) != 2 {
		t.Fatalf("曲目数 = %d", len(tracks))
	}
	if tracks[0].Artist != "浅影阿" || tracks[0].Name != "牡丹亭" {
		t.Fatalf("filename 拆分不对: %+v", tracks[0])
	}
	if tracks[0].ID != "e3dda5dfcdc44bcf146e2bd6c3916779a"[0:32] && tracks[0].ID != "e3dda5dfcdc44bcf146e2bdc3916779a" {
		t.Fatalf("hash 没有转小写: %q", tracks[0].ID)
	}
	if tracks[0].Duration != 180 || tracks[1].Duration != 239 {
		t.Fatalf("时长不对: %+v", tracks)
	}
	if tracks[1].Artist != "" || tracks[1].Name != "只有歌名" {
		t.Fatalf("无分隔符时不该硬拆: %+v", tracks[1])
	}
	if pl.ID != "8525700" || pl.Count != 2 {
		t.Fatalf("歌单元信息不对: %+v", pl)
	}
	if pageCalls > 2 {
		t.Fatalf("分页请求过多: %d", pageCalls)
	}
}

// 支持直接贴歌单链接。
func TestParseSpecialID(t *testing.T) {
	cases := []struct{ in, want string }{
		{"8525700", "8525700"},
		{"https://www.kugou.com/yy/special/single/8525700.html", "8525700"},
		{"https://m.kugou.com/plist/list/123456?json=true", "123456"},
		{"  ", ""},
		{"abc", ""},
	}
	for _, c := range cases {
		if got := parseSpecialID(c.in); got != c.want {
			t.Fatalf("parseSpecialID(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// 非法 ID 直接报错，不发请求。
func TestPlaylistInvalidID(t *testing.T) {
	p := New(Config{})
	if _, _, err := p.Playlist(context.Background(), "not-an-id"); err == nil {
		t.Fatal("非法 ID 应当报错")
	}
}

// 空歌单报错（前端会提示）。
func TestPlaylistEmpty(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"status":1,"data":{"total":0,"info":[]}}`)
	}))
	defer srv.Close()
	p := New(Config{})
	p.mobileBase = srv.URL
	if _, _, err := p.Playlist(context.Background(), "123"); err == nil {
		t.Fatal("空歌单应当报错")
	}
}
