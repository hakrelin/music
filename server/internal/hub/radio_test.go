package hub

import (
	"testing"

	"github.com/hakrelin/music/server/internal/model"
)

func mkTrack(id, album, artist string) model.Track {
	return model.Track{ID: id, Source: "wy", Name: "t" + id, Album: album, Artist: artist}
}

// 候选池来自两张专辑时，相邻两首不应该落在同一张专辑上。
func TestPickRadioBatchSpreadsAlbums(t *testing.T) {
	var pool []model.Track
	for i := 0; i < 8; i++ {
		pool = append(pool, mkTrack("a"+string(rune('0'+i)), "album-A", "artist-A"))
	}
	for i := 0; i < 8; i++ {
		pool = append(pool, mkTrack("b"+string(rune('0'+i)), "album-B", "artist-B"))
	}

	for round := 0; round < 20; round++ {
		picked := pickRadioBatch(pool, map[string]bool{}, "", "", 6)
		if len(picked) != 6 {
			t.Fatalf("第 %d 轮只挑了 %d 首", round, len(picked))
		}
		for i := 1; i < len(picked); i++ {
			if radioGroupKey(picked[i]) == radioGroupKey(picked[i-1]) {
				t.Fatalf("第 %d 轮出现相邻同专辑：%s / %s", round, picked[i-1].Name, picked[i].Name)
			}
		}
	}
}

// 池子里只有一张专辑时必须还能填满（不能因为避让就一直空着）。
func TestPickRadioBatchFillsWhenSingleAlbum(t *testing.T) {
	var pool []model.Track
	for i := 0; i < 5; i++ {
		pool = append(pool, mkTrack("x"+string(rune('0'+i)), "album-X", "artist-X"))
	}
	picked := pickRadioBatch(pool, map[string]bool{}, "", "", 4)
	if len(picked) != 4 {
		t.Fatalf("单专辑池只挑了 %d 首，want 4", len(picked))
	}
}

// 已经在队列里的曲目、以及上一首，不能被重复补进来。
func TestPickRadioBatchDedupAndSkipLast(t *testing.T) {
	pool := []model.Track{
		mkTrack("1", "A", "a"), mkTrack("2", "B", "b"),
		mkTrack("3", "A", "a"), mkTrack("4", "B", "b"),
	}
	existing := map[string]bool{"wy:1": true}
	picked := pickRadioBatch(pool, existing, "2", "", 3)
	for _, p := range picked {
		if p.ID == "1" {
			t.Fatal("已存在的曲目被重复补入")
		}
		if p.ID == "2" {
			t.Fatal("上一首被重复补入")
		}
	}
	if len(picked) != 2 {
		t.Fatalf("挑了 %d 首，want 2", len(picked))
	}
}

// 补进来的曲目必须清空播放相关字段并分配新的 queueId。
func TestPickRadioBatchResetsFields(t *testing.T) {
	pool := []model.Track{{
		ID: "9", Source: "wy", Name: "n", Album: "A",
		URL: "http://x", Nick: "someone", Likes: 7, QueueID: "old",
	}}
	picked := pickRadioBatch(pool, map[string]bool{}, "", "", 1)
	if len(picked) != 1 {
		t.Fatalf("挑了 %d 首", len(picked))
	}
	got := picked[0]
	if got.URL != "" || got.Nick != "" || got.Likes != 0 || got.QueueID == "" || got.QueueID == "old" {
		t.Fatalf("字段没重置干净：%+v", got)
	}
}

// 分组键：有专辑用专辑，没专辑退回歌手。
func TestRadioGroupKey(t *testing.T) {
	if k := radioGroupKey(model.Track{Album: "OST", Artist: "a"}); k != "OST" {
		t.Fatalf("专辑优先失败：%q", k)
	}
	if k := radioGroupKey(model.Track{Artist: "singer"}); k != "singer" {
		t.Fatalf("退回歌手失败：%q", k)
	}
	if k := radioGroupKey(model.Track{}); k != "" {
		t.Fatalf("空曲目应为空键：%q", k)
	}
}
