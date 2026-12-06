package kugou

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/hakrelin/music/server/internal/model"
)

const hash128 = "3cee6a101191996343bcf4b5de394250"
const hash320 = "447526f9cd02ce46ea346443d1711d33"

// 免费曲目：搜索记下 320k hash → Resolve 走 tracker 拿 320k。
func TestResolveUsesTrackerFor320k(t *testing.T) {
	p := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v3/search/song":
			fmt.Fprintf(w, `{"status":1,"data":{"total":1,"info":[{"songname":"x","singername":"y",
              "album_id":1,"duration":100,"hash":%q,"320hash":%q}]}}`, hash128, hash320)
		case r.URL.Path == "/i/v2/":
			// key 必须是 md5(hash320 + kgcloudv2)
			sum := md5.Sum([]byte(hash320 + trackerKeySalt))
			if want := hex.EncodeToString(sum[:]); r.URL.Query().Get("key") != want {
				t.Fatalf("tracker key 不对：%q", r.URL.Query().Get("key"))
			}
			if r.URL.Query().Get("hash") != hash320 {
				t.Fatalf("tracker hash = %q", r.URL.Query().Get("hash"))
			}
			fmt.Fprint(w, `{"status":1,"bitRate":320000,"extName":"mp3","url":["http://fs.kugou.com/a.mp3"]}`)
		case r.URL.Path == "/app/i/getSongInfo.php":
			fmt.Fprint(w, `{"errcode":0,"songName":"x","singerName":"y","timeLength":100,"albumid":1}`)
		case strings.Contains(r.URL.Path, "album/info"):
			fmt.Fprint(w, `{"status":1,"data":{"imgurl":""}}`)
		default:
			t.Fatalf("意外路径 %s", r.URL.Path)
		}
	})

	tracks, _, err := p.Search(context.Background(), "x", 1, 10)
	if err != nil || len(tracks) != 1 {
		t.Fatalf("Search: %v len=%d", err, len(tracks))
	}
	tr := tracks[0]
	if err := p.Resolve(context.Background(), &tr); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if tr.URL != "https://fs.kugou.com/a.mp3" {
		t.Fatalf("URL = %q, 应该走 tracker 的 320k 地址", tr.URL)
	}
}

// 付费曲目：tracker 没地址 → 回落 128k（playInfo）。
func TestResolveFallsBackWhenTrackerDenied(t *testing.T) {
	p := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v3/search/song":
			fmt.Fprintf(w, `{"status":1,"data":{"total":1,"info":[{"songname":"x","singername":"y",
              "album_id":1,"duration":100,"hash":%q,"320hash":%q,"pay_type":3}]}}`, hash128, hash320)
		case r.URL.Path == "/i/v2/":
			fmt.Fprint(w, `{"status":2}`)
		case r.URL.Path == "/app/i/getSongInfo.php":
			fmt.Fprint(w, `{"errcode":0,"url":"http://fs.kugou.com/b.mp3","bitRate":128,
              "songName":"x","singerName":"y","timeLength":100,"albumid":1}`)
		case strings.Contains(r.URL.Path, "album/info"):
			fmt.Fprint(w, `{"status":1,"data":{"imgurl":""}}`)
		default:
			t.Fatalf("意外路径 %s", r.URL.Path)
		}
	})

	tracks, _, err := p.Search(context.Background(), "x", 1, 10)
	if err != nil || len(tracks) != 1 {
		t.Fatalf("Search: %v", err)
	}
	tr := tracks[0]
	if err := p.Resolve(context.Background(), &tr); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if tr.URL != "https://fs.kugou.com/b.mp3" {
		t.Fatalf("URL = %q, 应该回落到 128k", tr.URL)
	}
}

// 没有 320k hash 时直接走 128k，不发 tracker 请求。
func TestResolveWithoutHQHash(t *testing.T) {
	calledTracker := false
	p := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/api/v3/search/song":
			fmt.Fprintf(w, `{"status":1,"data":{"total":1,"info":[{"songname":"x","singername":"y",
              "album_id":1,"duration":100,"hash":%q}]}}`, hash128)
		case r.URL.Path == "/i/v2/":
			calledTracker = true
			fmt.Fprint(w, `{"status":1,"url":["http://fs.kugou.com/x.mp3"]}`)
		case r.URL.Path == "/app/i/getSongInfo.php":
			fmt.Fprint(w, `{"errcode":0,"url":"http://fs.kugou.com/c.mp3","timeLength":100}`)
		}
	})

	tracks, _, _ := p.Search(context.Background(), "x", 1, 10)
	tr := tracks[0]
	if err := p.Resolve(context.Background(), &tr); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if calledTracker {
		t.Fatal("没有 320k hash 时不该请求 tracker")
	}
	if tr.URL != "https://fs.kugou.com/c.mp3" {
		t.Fatalf("URL = %q", tr.URL)
	}
}

// tracker 的 url 字段既可能是数组也可能是字符串。
func TestFlexStrSlice(t *testing.T) {
	var a flexStrSlice
	if err := a.UnmarshalJSON([]byte(`["http://x/1.mp3","http://x/2.mp3"]`)); err != nil || a.first() != "http://x/1.mp3" {
		t.Fatalf("数组解析失败: %v %v", a, err)
	}
	var b flexStrSlice
	if err := b.UnmarshalJSON([]byte(`"http://y/1.mp3"`)); err != nil || b.first() != "http://y/1.mp3" {
		t.Fatalf("字符串解析失败: %v %v", b, err)
	}
	var c flexStrSlice
	if err := c.UnmarshalJSON([]byte(`null`)); err != nil || c.first() != "" {
		t.Fatalf("null 解析失败: %v %v", c, err)
	}
}

// 映射表超过上限会整体清空，不会无限增长。
func TestRememberHQCap(t *testing.T) {
	p := New(Config{})
	for i := 0; i < hqCacheLimit+10; i++ {
		p.rememberHQ(fmt.Sprintf("h%d", i), fmt.Sprintf("q%d", i))
	}
	p.hqMu.RLock()
	size := len(p.hqHashes)
	p.hqMu.RUnlock()
	if size > hqCacheLimit {
		t.Fatalf("映射表大小 %d 超过上限 %d", size, hqCacheLimit)
	}
}

var _ = model.Track{}
