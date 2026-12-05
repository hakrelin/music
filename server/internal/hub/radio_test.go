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

// 池里两类都有时，补出来的曲目必须原曲 / 同人交替。
func TestPickRadioBatchAlternatesClasses(t *testing.T) {
	var pool []model.Track
	for i := 0; i < 10; i++ {
		pool = append(pool, mkTrack("o"+itoa(i), "OST-"+itoa(i%2), zunArtist))
		pool = append(pool, mkTrack("d"+itoa(i), "同人专辑"+itoa(i), "同人歌手"+itoa(i)))
	}
	for round := 0; round < 20; round++ {
		picked := pickRadioBatch(pool, map[string]bool{}, "", "", 8)
		if len(picked) != 8 {
			t.Fatalf("第 %d 轮只挑了 %d 首", round, len(picked))
		}
		orig, other := 0, 0
		for i, p := range picked {
			if radioClass(p) == radioClassOriginal {
				orig++
			} else {
				other++
			}
			if i > 0 && radioClass(picked[i-1]) == radioClass(p) {
				t.Fatalf("第 %d 轮第 %d 首与上一首同类（%s）", round, i+1, radioClass(p))
			}
		}
		if orig != 4 || other != 4 {
			t.Fatalf("第 %d 轮配比不对：原曲 %d / 同人 %d", round, orig, other)
		}
	}
}

// 上一首是同人时，第一批应该从原曲开始（延续队尾的交替）。
func TestPickRadioBatchStartsOppositeToLast(t *testing.T) {
	pool := []model.Track{
		mkTrack("d1", "同人1", "someone"),
		mkTrack("d2", "同人2", "someone2"),
		mkTrack("o1", "OST", zunArtist),
		mkTrack("o2", "OST", zunArtist),
	}
	picked := pickRadioBatch(pool, map[string]bool{}, "", radioClassOther, 4)
	if len(picked) != 4 {
		t.Fatalf("挑了 %d 首", len(picked))
	}
	if radioClass(picked[0]) != radioClassOriginal {
		t.Fatalf("上一首是同人，第一首却是 %s", radioClass(picked[0]))
	}
}

// 池里只有一类时必须能填满，不能因为交替要求空转。
func TestPickRadioBatchFillsWithSingleClass(t *testing.T) {
	var pool []model.Track
	for i := 0; i < 6; i++ {
		pool = append(pool, mkTrack("o"+itoa(i), "OST", zunArtist))
	}
	picked := pickRadioBatch(pool, map[string]bool{}, "", radioClassOriginal, 4)
	if len(picked) != 4 {
		t.Fatalf("单类池只挑了 %d 首，want 4", len(picked))
	}
}

// 不再按专辑分组：同一张专辑的曲目允许相邻（只是随机，不再强行拆开）。
func TestPickRadioBatchDoesNotGroupByAlbum(t *testing.T) {
	var pool []model.Track
	// 全部同一张专辑、同一个同人歌手：如果还按专辑/歌手轮转，会只剩一首可选
	for i := 0; i < 8; i++ {
		pool = append(pool, mkTrack("x"+itoa(i), "同一张专辑", "同一位歌手"))
	}
	picked := pickRadioBatch(pool, map[string]bool{}, "", "", 6)
	if len(picked) != 6 {
		t.Fatalf("挑了 %d 首，want 6", len(picked))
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

func TestRadioClass(t *testing.T) {
	cases := []struct {
		artist string
		want   string
	}{
		{zunArtist, radioClassOriginal},
		{"上海アリス幻乐団", radioClassOriginal},
		{"上海爱丽丝幻乐团", radioClassOriginal},
		{"Yonder Voice", radioClassOther},
		{"幽閉サテライト", radioClassOther},
		{"", radioClassOther},
	}
	for _, c := range cases {
		if got := radioClass(model.Track{Artist: c.artist}); got != c.want {
			t.Fatalf("radioClass(%q) = %q, want %q", c.artist, got, c.want)
		}
	}
}
