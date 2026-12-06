package kugou

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hakrelin/music/server/internal/model"
)

// modelTrack 造一个只有 hash 的曲目，模拟从队列里拿到的点歌项。
func modelTrack(hash string) model.Track {
	return model.Track{ID: hash, Source: sourceName}
}

// newTestProvider 起一个假的酷狗服务，把各 base 指过去。
func newTestProvider(t *testing.T, handler http.HandlerFunc) *Provider {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	p := New(Config{Enabled: true, TimeoutSeconds: 5})
	p.mobileBase = srv.URL
	// 关掉 song_search_v2（指向一个连不上的地址），让用例只走 mobilecdn 分支；
	// 否则测试会去请求真实的酷狗接口。
	p.searchV2Base = "http://127.0.0.1:1"
	p.playBase = srv.URL
	p.trackerBase = srv.URL
	p.lyricBase = srv.URL
	p.lyricCdn = srv.URL
	return p
}

const searchBody = `{"status":1,"data":{"total":480,"info":[
 {"songname":"Thank you for dears.","singername":"GET IN THE RING","album_name":"AQ -永久-",
  "album_id":603513,"duration":326,"hash":"3cee6a101191996343bcf4b5de394250",
  "320hash":"447526f9cd02ce46ea346443d1711d33","privilege":8},
 {"songname":"Rendezvous","singername":"Vivienne","album_name":"Rebirth Story4",
  "album_id":"12345","duration":214.5,"hash":"4a1aaffbf40053b96bcf6f517871a5aa","privilege":0}
]}}`

const playBody = `{"errcode":0,"url":"http://fsandroid.tx.kugou.com/x/v3/abc.mp3",
 "bitRate":128,"extName":"mp3","songName":"Thank you for dears.","singerName":"GET IN THE RING",
 "albumName":"AQ -永久-","albumid":603513,"album_img":"","timeLength":326,"fileSize":5221814}`

const lyricSearchBody = `{"status":200,"candidates":[{"id":338710417,"accesskey":"32D9AAC5","song":"x","singer":"y"}]}`

func TestSearch(t *testing.T) {
	p := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasPrefix(r.URL.Path, "/api/v3/search/song") {
			t.Fatalf("意外路径 %s", r.URL.Path)
		}
		if got := r.URL.Query().Get("keyword"); got != "东方" {
			t.Fatalf("keyword = %q", got)
		}
		fmt.Fprint(w, searchBody)
	})

	tracks, total, err := p.Search(context.Background(), "东方", 1, 20)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if total != 480 || len(tracks) != 2 {
		t.Fatalf("total=%d len=%d", total, len(tracks))
	}
	first := tracks[0]
	if first.ID != "3cee6a101191996343bcf4b5de394250" || first.Source != "kg" {
		t.Fatalf("首条 id/source 不对: %+v", first)
	}
	if first.Name != "Thank you for dears." || first.Artist != "GET IN THE RING" {
		t.Fatalf("首条名称/歌手不对: %+v", first)
	}
	if first.Duration != 326 {
		t.Fatalf("时长 = %d, want 326", first.Duration)
	}
	if first.Cover != "" {
		t.Fatalf("mobilecdn 没有封面字段，不该拼占位图: %q", first.Cover)
	}
	// album_id 是字符串、duration 带小数的情况
	if tracks[1].Duration != 214 {
		t.Fatalf("第二条时长 = %d, want 214", tracks[1].Duration)
	}
	if tracks[1].Cover != "" {
		t.Fatalf("第二条封面 = %q（预期空）", tracks[1].Cover)
	}
}

func TestResolve(t *testing.T) {
	p := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		// Resolve 会先取 playInfo，缺封面时再查一次 album/info
		if strings.Contains(r.URL.Path, "album/info") {
			fmt.Fprint(w, `{"status":1,"data":{"imgurl":"http://imge.kugou.com/stdmusic/{size}/20200417/x.jpg"}}`)
			return
		}
		if r.URL.Query().Get("cmd") != "playInfo" {
			t.Fatalf("cmd = %q", r.URL.Query().Get("cmd"))
		}
		fmt.Fprint(w, playBody)
	})

	m := modelTrack("3cee6a101191996343bcf4b5de394250")
	if err := p.Resolve(context.Background(), &m); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if !strings.HasPrefix(m.URL, "https://") || !strings.Contains(m.URL, "abc.mp3") {
		t.Fatalf("URL = %q", m.URL)
	}
	if m.Duration != 326 || m.Artist != "GET IN THE RING" {
		t.Fatalf("补齐字段失败: %+v", m)
	}
	if !strings.Contains(m.Cover, "/stdmusic/480/20200417/x.jpg") {
		t.Fatalf("应从 album/info 取到真实封面: %q", m.Cover)
	}
}

func TestResolveWithoutURL(t *testing.T) {
	p := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"errcode":0,"url":""}`)
	})
	m := modelTrack("deadbeef")
	if err := p.Resolve(context.Background(), &m); err == nil {
		t.Fatal("没有地址时应当返回错误")
	}
}

func TestSearchEmptyKeyword(t *testing.T) {
	p := New(Config{})
	if _, _, err := p.Search(context.Background(), "   ", 1, 20); err == nil {
		t.Fatal("空关键词应当报错")
	}
}

func TestLyric(t *testing.T) {
	lrc := "[ti:x]\n[00:01.00]hello\n"
	encoded := base64.StdEncoding.EncodeToString([]byte("\ufeff" + lrc))

	p := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/search"):
			if r.URL.Query().Get("hash") == "" {
				t.Fatal("歌词搜索缺少 hash")
			}
			fmt.Fprint(w, lyricSearchBody)
		case strings.HasPrefix(r.URL.Path, "/download"):
			if r.URL.Query().Get("accesskey") != "32D9AAC5" {
				t.Fatalf("accesskey = %q", r.URL.Query().Get("accesskey"))
			}
			fmt.Fprintf(w, `{"status":200,"content":%q}`, encoded)
		default:
			t.Fatalf("意外路径 %s", r.URL.Path)
		}
	})

	got, err := p.Lyric(context.Background(), "3cee6a101191996343bcf4b5de394250")
	if err != nil {
		t.Fatalf("Lyric: %v", err)
	}
	if strings.Contains(got, "\ufeff") {
		t.Fatal("BOM 没有去掉")
	}
	if !strings.Contains(got, "hello") {
		t.Fatalf("歌词内容不对: %q", got)
	}
}

func TestLyricNoCandidates(t *testing.T) {
	p := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"status":200,"candidates":[]}`)
	})
	if _, err := p.Lyric(context.Background(), "x"); err == nil {
		t.Fatal("没有候选时应当报错")
	}
}

func TestPlaylistUnsupported(t *testing.T) {
	p := New(Config{})
	if _, _, err := p.Playlist(context.Background(), "1"); err == nil {
		t.Fatal("酷狗不支持歌单，应当报错")
	}
	if _, err := p.UserPlaylists(context.Background(), "1"); err == nil {
		t.Fatal("酷狗不支持用户歌单，应当报错")
	}
}
