package kugou

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 搜歌单要过滤掉 specialid=0 的「精选集」，否则前端点了必然报错。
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
	pls, total, err := p.SearchPlaylists(context.Background(), "纯燃", 1, 2)
	if err != nil {
		t.Fatalf("SearchPlaylists: %v", err)
	}
	if len(pls) != 2 {
		t.Fatalf("应返回 2 条，实际 %d", len(pls))
	}
	for _, pl := range pls {
		if pl.ID == "0" || strings.HasPrefix(pl.ID, "collection_") {
			t.Fatalf("精选集没被过滤: %+v", pl)
		}
	}
	if pls[0].ID != "8525700" || pls[1].ID != "539039" {
		t.Fatalf("顺序/内容不对: %+v", pls)
	}
	// 过滤掉 2 条精选集，total 相应减少
	if total != 2 {
		t.Fatalf("total = %d, want 2", total)
	}
	// 抓取量要放大（过滤后还能凑够 size）
	if gotPagesize != "6" {
		t.Fatalf("pagesize = %q, 期望放大到 6", gotPagesize)
	}
}

// 精选集 ID 直接给明确提示，不发请求。
func TestPlaylistRejectsCollectionID(t *testing.T) {
	p := New(Config{})
	_, _, err := p.Playlist(context.Background(), "collection_3_509005826_25_0")
	if err == nil || !strings.Contains(err.Error(), "精选集") {
		t.Fatalf("应提示精选集不支持: %v", err)
	}
}

// specialid 为 0 的纯数字 ID 也拒绝。
func TestPlaylistRejectsZeroID(t *testing.T) {
	p := New(Config{})
	if _, _, err := p.Playlist(context.Background(), "0"); err == nil {
		t.Fatal("ID 0 应报错")
	}
}
