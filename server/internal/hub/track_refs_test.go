package hub

import (
	"encoding/json"
	"testing"

	"github.com/hakrelin/music/server/internal/model"
)

func TestPickRetainsProfileIDs(t *testing.T) {
	r, _ := playbackRoom(t)
	c := joinNickTest(t, r, "甲")
	r.startedAt = r.hub.Now()
	var msg inMsg
	if err := json.Unmarshal([]byte(`{"t":"pick","source":"wy","id":"42","name":"曲名","artist":"A/B","artists":[{"name":"A","id":"123"},{"name":"B","id":"456"}],"album":"专辑","albumId":"789","duration":240}`), &msg); err != nil {
		t.Fatal(err)
	}
	c.handle(&msg)
	r.mu.Lock()
	defer r.mu.Unlock()
	var snapshot struct {
		Queue []model.Track `json:"queue"`
	}
	if err := json.Unmarshal(r.snapshotPayloadLocked(), &snapshot); err != nil {
		t.Fatal(err)
	}
	last := snapshot.Queue[len(snapshot.Queue)-1]
	if last.ID != "42" || last.AlbumID != "789" || len(last.Artists) != 2 || last.Artists[1].ID != "456" {
		t.Fatal("missing profile references after pick")
	}
}
