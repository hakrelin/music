package kugou

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 搜歌单包含精选集时用 gid 作为 ID（现在精选集也能取曲目）。
func TestSearchPlaylistsSkipsCollections(t *testing.T) {
	var gotPagesize string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPagesize = r.URL.Query().Get("pagesize")
		fmt.Fprint(w, `{"status":1,"data":{"total":4,"info":[
          {"specialid":0,"specialname":"精选集A","songcount":37,"gid":"collection_3_509005826_25_0"},
          {"specialid":8525700,"specialname":"普通歌单B","songcount":144},
          {"specialid":0,"specialname":"精选集C","songcount":71},
          {"specialid":539039,"specialname":"普通歌单D","songcount":28}
        ]}}`)
	}))
	defer srv.Close()

	p := New(Config{})
	p.mobileBase = srv.URL
	pls, total, err := p.SearchPlaylists(context.Background(), "纯燃", 1, 4)
	if err != nil {
		t.Fatalf("SearchPlaylists: %v", err)
	}
	// 4 条里有一条 specialid=0 且没有 gid，无法定位，跳过 → 返回 3 条
	if len(pls) != 3 || total != 4 {
		t.Fatalf("应返回 3 条、total 4，实际 %d/%d", len(pls), total)
	}
	if pls[0].ID != "collection_3_509005826_25_0" {
		t.Fatalf("精选集应用 gid 作为 ID，实际 %q", pls[0].ID)
	}
	if pls[1].ID != "8525700" || pls[2].ID != "539039" {
		t.Fatalf("普通歌单 ID 不对: %+v", pls)
	}
	if gotPagesize != "4" {
		t.Fatalf("pagesize = %q, 期望 4", gotPagesize)
	}
}

// 精选集 ID 应该走 gateway pubsongs，而不是报错。
func TestPlaylistDispatchesCollectionToGateway(t *testing.T) {
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/pubsongs/v2/get_other_list_file_nofilt" {
			t.Fatalf("意外路径 %s", r.URL.Path)
		}
		if r.URL.Query().Get("global_collection_id") != "collection_3_509005826_25_0" {
			t.Fatalf("gid = %q", r.URL.Query().Get("global_collection_id"))
		}
		if r.URL.Query().Get("signature") == "" {
			t.Fatal("缺少 signature")
		}
		fmt.Fprint(w, `{"status":1,"data":{"count":1,"list_info":{"name":"东方project"},
          "songs":[{"name":"凋叶棕 - Insert Coin (s)","hash":"66CB3CAB25AEBB4148C20364299482D8",
                    "timelen":189074,"cover":"http://imge.kugou.com/stdmusic/{size}/a/b.jpg",
                    "singerinfo":[{"name":"凋叶棕"}]}]}}`)
	}))
	defer gw.Close()

	p := New(Config{})
	p.gatewayBase = gw.URL
	pl, tracks, err := p.Playlist(context.Background(), "collection_3_509005826_25_0")
	if err != nil {
		t.Fatalf("Playlist: %v", err)
	}
	if pl.Name != "东方project" || len(tracks) != 1 {
		t.Fatalf("结果不对: %+v %+v", pl, tracks)
	}
	tr := tracks[0]
	if tr.Artist != "凋叶棕" || tr.Name != "Insert Coin (s)" {
		t.Fatalf("歌手/歌名解析不对: %+v", tr)
	}
	if tr.Duration != 189 {
		t.Fatalf("时长 = %d（应毫秒转秒）", tr.Duration)
	}
	if !strings.HasPrefix(tr.Cover, "https://imge.kugou.com/stdmusic/480/") {
		t.Fatalf("封面模板没展开: %q", tr.Cover)
	}
}

// specialid 为 0 的纯数字 ID 也拒绝。
func TestPlaylistRejectsZeroID(t *testing.T) {
	p := New(Config{})
	if _, _, err := p.Playlist(context.Background(), "0"); err == nil {
		t.Fatal("ID 0 应报错")
	}
}
