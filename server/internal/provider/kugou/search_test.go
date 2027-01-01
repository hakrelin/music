package kugou

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// song_search_v2 优先：能拿到真实封面模板（{size} 占位）与 HQFileHash。
func TestSearchUsesV2WithImageTemplate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/song_search_v2" {
			t.Fatalf("意外路径 %s", r.URL.Path)
		}
		if got := r.URL.Query().Get("keyword"); got != "东方" {
			t.Fatalf("keyword = %q", got)
		}
		fmt.Fprint(w, `{"status":1,"error_code":0,"data":{"total":42,"lists":[
          {"SongName":"t1","SingerName":"a1","Singers":[{"name":"a1","id":555}],"AlbumName":"al1","AlbumID":603513,
           "FileHash":"ABCDEF0123456789ABCDEF0123456789",
           "HQFileHash":"11112222333344445555666677778888",
           "Duration":214,
           "Image":"http://imge.kugou.com/stdmusic/{size}/20260525/20260525164511683414.jpg"}
        ]}}`)
	}))
	defer srv.Close()

	p := New(Config{})
	p.searchV2Base = srv.URL
	tracks, total, err := p.Search(context.Background(), "东方", 1, 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if total != 42 || len(tracks) != 1 {
		t.Fatalf("total=%d len=%d", total, len(tracks))
	}
	tr := tracks[0]
	if tr.AlbumID != "603513" || len(tr.Artists) != 1 || tr.Artists[0].ID != "555" {
		t.Fatal("酷狗歌手或专辑 ID 丢失")
	}
	if tr.ID != "abcdef0123456789abcdef0123456789" {
		t.Fatalf("hash 没有转小写: %q", tr.ID)
	}
	if tr.Duration != 214 || tr.Album != "al1" || tr.Artist != "a1" {
		t.Fatalf("字段映射不对: %+v", tr)
	}
	want := "https://imge.kugou.com/stdmusic/480/20260525/20260525164511683414.jpg"
	if tr.Cover != want {
		t.Fatalf("封面 = %q, want %q", tr.Cover, want)
	}
	// 320k hash 应该被记下来供 tracker 使用
	if hq, ok := p.lookupHQ(tr.ID); !ok || hq != "11112222333344445555666677778888" {
		t.Fatalf("320k hash 没记住: %q %v", hq, ok)
	}
}

// v2 挂了要能退回 mobilecdn，并且封面退回 album_id 模板。
func TestSearchFallsBackToMobile(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/v3/search/song") {
			fmt.Fprint(w, `{"status":1,"data":{"total":7,"info":[
              {"songname":"m1","singername":"ma","album_name":"mal","album_id":603513,
               "duration":100,"hash":"aaaabbbbccccddddeeeeffff00001111"}]}}`)
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	p := New(Config{})
	p.mobileBase = srv.URL
	p.searchV2Base = srv.URL // 走 /song_search_v2 → 404 → 回落
	tracks, total, err := p.Search(context.Background(), "x", 1, 10)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if total != 7 || len(tracks) != 1 || tracks[0].Name != "m1" {
		t.Fatalf("回落结果不对: total=%d %+v", total, tracks)
	}
	if tracks[0].Cover != "" {
		t.Fatalf("mobilecdn 没有封面字段，不该拼占位图: %q", tracks[0].Cover)
	}
}

// 封面模板处理：{size} 替换、http → https、空值返回空。
func TestCoverFromTemplate(t *testing.T) {
	p := New(Config{})
	cases := []struct{ in, want string }{
		{"http://imge.kugou.com/stdmusic/{size}/a/b.jpg", "https://imge.kugou.com/stdmusic/480/a/b.jpg"},
		{"https://imge.kugou.com/stdmusic/{size}/c.jpg", "https://imge.kugou.com/stdmusic/480/c.jpg"},
		{"", ""},
		{"not-a-url", ""},
	}
	for _, c := range cases {
		if got := p.coverFromTemplate(c.in); got != c.want {
			t.Fatalf("coverFromTemplate(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
