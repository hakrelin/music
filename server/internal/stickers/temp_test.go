package stickers

import (
	"testing"
	"time"
)

// 聊天图片（temp）不进列表，但文件仍可访问；过期后能被清理。
func TestTempItemsHiddenFromList(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.Add("stick.png", pngBytes(t)); err != nil {
		t.Fatalf("Add: %v", err)
	}
	temp, err := s.AddTemp("chat.png", pngBytes(t))
	if err != nil {
		t.Fatalf("AddTemp: %v", err)
	}
	if !temp.Temp {
		t.Fatal("AddTemp 应当标记 Temp")
	}
	list := s.List()
	if len(list) != 1 || list[0].Temp {
		t.Fatalf("列表里不该出现聊天图片: %+v", list)
	}
	if _, ok := s.Get(temp.ID); !ok {
		t.Fatal("聊天图片仍然要能按 ID 取到（消息里要显示）")
	}
}

// CleanupTemp 只清过期的聊天图片，正常表情和新鲜图片都保留。
func TestCleanupTemp(t *testing.T) {
	s := newTestStore(t)
	keep, err := s.Add("keep.png", pngBytes(t))
	if err != nil {
		t.Fatalf("Add: %v", err)
	}
	fresh, err := s.AddTemp("fresh.png", pngBytes(t))
	if err != nil {
		t.Fatalf("AddTemp: %v", err)
	}
	old, err := s.AddTemp("old.png", pngBytes(t))
	if err != nil {
		t.Fatalf("AddTemp: %v", err)
	}
	// 手动把 old 的创建时间改到 10 天前
	s.mu.Lock()
	for i := range s.items {
		if s.items[i].ID == old.ID {
			s.items[i].Created = time.Now().Add(-10 * 24 * time.Hour).Unix()
		}
	}
	s.mu.Unlock()

	removed := s.CleanupTemp(7 * 24 * time.Hour)
	if removed != 1 {
		t.Fatalf("应当清理 1 张，实际 %d", removed)
	}
	if _, ok := s.Get(old.ID); ok {
		t.Fatal("过期聊天图片没删掉")
	}
	if _, ok := s.Get(keep.ID); !ok {
		t.Fatal("普通表情被误删")
	}
	if _, ok := s.Get(fresh.ID); !ok {
		t.Fatal("新聊天图片被误删")
	}
}
