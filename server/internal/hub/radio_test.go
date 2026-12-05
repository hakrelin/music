package hub

import (
	"testing"

	"github.com/hakrelin/music/server/internal/model"
)

const zunArtist = "上海アリス幻樂団"

func mkTrack(id, album, artist string) model.Track {
	return model.Track{ID: id, Source: "wy", Name: "t" + id, Album: album, Artist: artist}
}

func itoa(i int) string {
	if i < 10 {
		return string(rune('0' + i))
	}
	return string(rune('A' + i - 10))
}

// 纯随机：每次都能补满 target，且不重复。
func TestPickRadioBatchFillsWithoutDuplicates(t *testing.T) {
	var pool []model.Track
	for i := 0; i < 20; i++ {
		pool = append(pool, mkTrack("t"+itoa(i), "album-"+itoa(i%3), "artist-"+itoa(i%5)))
	}
	for round := 0; round < 30; round++ {
		picked := pickRadioBatch(pool, map[string]bool{}, "", 8)
		if len(picked) != 8 {
			t.Fatalf("第 %d 轮只挑了 %d 首", round, len(picked))
		}
		seen := map[string]bool{}
		for _, p := range picked {
			if seen[p.ID] {
				t.Fatalf("第 %d 轮出现重复曲目 %s", round, p.ID)
			}
			seen[p.ID] = true
		}
	}
}

// 纯随机：顺序应该每次都不一样（不是固定按专辑/歌手排）。
func TestPickRadioBatchOrderIsRandom(t *testing.T) {
	var pool []model.Track
	for i := 0; i < 12; i++ {
		pool = append(pool, mkTrack("t"+itoa(i), "album", zunArtist))
	}
	firsts := map[string]int{}
	for round := 0; round < 40; round++ {
		picked := pickRadioBatch(pool, map[string]bool{}, "", 4)
		firsts[picked[0].ID]++
	}
	if len(firsts) < 3 {
		t.Fatalf("40 轮里第一首只有 %d 种，随机性不足：%v", len(firsts), firsts)
	}
}

// 不再干预"原曲 / 同人"的分布：允许连续同类（只要求不重复）。
func TestPickRadioBatchAllowsSameClassAdjacent(t *testing.T) {
	var pool []model.Track
	for i := 0; i < 10; i++ {
		pool = append(pool, mkTrack("o"+itoa(i), "OST", zunArtist))
	}
	// 同人只有一首：如果还做交替，这首会被强行夹在原曲之间
	pool = append(pool, mkTrack("d0", "同人", "someone"))
	picked := pickRadioBatch(pool, map[string]bool{}, "", 5)
	if len(picked) != 5 {
		t.Fatalf("挑了 %d 首", len(picked))
	}
	orig := 0
	for _, p := range picked {
		if p.Artist == zunArtist {
			orig++
		}
	}
	if orig < 4 {
		t.Fatalf("纯随机下应该有 4~5 首原曲，实际 %d", orig)
	}
}

// 已经在队列里的曲目、以及上一首，不能被重复补进来。
func TestPickRadioBatchDedupAndSkipLast(t *testing.T) {
	pool := []model.Track{
		mkTrack("1", "A", "a"), mkTrack("2", "B", "b"),
		mkTrack("3", "A", "a"), mkTrack("4", "B", "b"),
	}
	existing := map[string]bool{"wy:1": true}
	picked := pickRadioBatch(pool, existing, "2", 3)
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

// 池子不够大时就补多少算多少，不能报错也不能死循环。
func TestPickRadioBatchSmallPool(t *testing.T) {
	pool := []model.Track{mkTrack("1", "A", "a")}
	if got := pickRadioBatch(pool, map[string]bool{}, "", 8); len(got) != 1 {
		t.Fatalf("小池子挑了 %d 首，want 1", len(got))
	}
	if got := pickRadioBatch(nil, map[string]bool{}, "", 8); got != nil {
		t.Fatalf("空池应返回 nil，得到 %v", got)
	}
}

// 补进来的曲目必须清空播放相关字段并分配新的 queueId。
func TestPickRadioBatchResetsFields(t *testing.T) {
	pool := []model.Track{{
		ID: "9", Source: "wy", Name: "n", Album: "A",
		URL: "http://x", Nick: "someone", Likes: 7, QueueID: "old",
	}}
	picked := pickRadioBatch(pool, map[string]bool{}, "", 1)
	if len(picked) != 1 {
		t.Fatalf("挑了 %d 首", len(picked))
	}
	got := picked[0]
	if got.URL != "" || got.Nick != "" || got.Likes != 0 || got.QueueID == "" || got.QueueID == "old" {
		t.Fatalf("字段没重置干净：%+v", got)
	}
}
