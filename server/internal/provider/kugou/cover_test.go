package kugou

import (
	"testing"

	"github.com/hakrelin/music/server/internal/model"
)

// 老形状（按 album_id 拼）能识别，新形状（日期目录）不误判。
func TestIsOldCoverShape(t *testing.T) {
	old := []string{
		"https://imge.kugou.com/stdmusic/480/603513.jpg",
		"http://imge.kugou.com/stdmusic/240/12345.jpg",
	}
	for _, u := range old {
		if !isOldCoverShape(u) {
			t.Fatalf("%q 应判定为老形状", u)
		}
	}
	fresh := []string{
		"https://imge.kugou.com/stdmusic/480/20260430/20260430142040146506.jpg",
		"https://imge.kugou.com/soft/collection/480/20261027/202610272005594076.jpg",
		"",
		"https://p2.music.126.net/abc.jpg",
	}
	for _, u := range fresh {
		if isOldCoverShape(u) {
			t.Fatalf("%q 不该判定为老形状", u)
		}
	}
}

// 老形状封面在取址时会被 playInfo 的真实封面替换。
func TestApplyPlayInfoReplacesOldCover(t *testing.T) {
	tr := model.Track{
		ID:    "abc",
		Cover: "https://imge.kugou.com/stdmusic/480/603513.jpg",
	}
	info := playInfo{AlbumImg: "http://imge.kugou.com/stdmusic/480/20260430/20260430142040146506.jpg"}
	prov := New(Config{})
	prov.applyPlayInfo(&tr, info, "")
	want := "https://imge.kugou.com/stdmusic/480/20260430/20260430142040146506.jpg"
	if tr.Cover != want {
		t.Fatalf("封面没被替换: %q", tr.Cover)
	}
}

// playInfo 没有封面时，老形状保持原样（等前端重新点歌刷新）。
func TestApplyPlayInfoKeepsCoverWhenNoFresh(t *testing.T) {
	old := "https://imge.kugou.com/stdmusic/480/603513.jpg"
	tr := model.Track{ID: "abc", Cover: old}
	prov := New(Config{})
	prov.applyPlayInfo(&tr, playInfo{}, "")
	if tr.Cover != old {
		t.Fatalf("不该清掉原有封面: %q", tr.Cover)
	}
}

// 空封面在 playInfo 有图时补上，并统一 https。
func TestApplyPlayInfoFillsEmptyCover(t *testing.T) {
	tr := model.Track{ID: "abc"}
	prov := New(Config{})
	prov.applyPlayInfo(&tr, playInfo{Img: "http://imge.kugou.com/stdmusic/480/x.jpg"}, "")
	if tr.Cover != "https://imge.kugou.com/stdmusic/480/x.jpg" {
		t.Fatalf("空封面没补上: %q", tr.Cover)
	}
}
