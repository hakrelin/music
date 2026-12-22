package hub

import (
	"encoding/json"
	"testing"

	"github.com/hakrelin/music/server/internal/model"
)

func joinNickTest(t *testing.T, r *Room, name string) *Client {
	t.Helper()
	c := &Client{hub: r.hub, room: r, session: newSessionID(), send: make(chan []byte, 32)}
	if err := r.join(c, "", name); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNickSetKeepsPlaybackAndSession(t *testing.T) {
	r, _ := playbackRoom(t)
	c := joinNickTest(t, r, "旧名")
	peer := joinNickTest(t, r, "听众")
	c.role = "root"
	r.startedAt = r.hub.Now() - 15000
	r.votes[c.session] = struct{}{}
	started, version, session := r.startedAt, r.version, c.session

	c.handle(&inMsg{T: "nick.set", Req: "x", Nick: " 听\n众 "})
	if c.nick != "听众#2" || c.role != "root" || c.session != session || len(r.clients) != 2 {
		t.Fatal("rename must preserve membership and handle duplicate names")
	}
	if _, ok := r.votes[session]; !ok || r.startedAt != started || r.version != version || r.queue[0].QueueID != "a" {
		t.Fatal("rename changed votes or playback")
	}
	if len(c.send) != 2 || len(peer.send) != 1 {
		t.Fatal("expected a single reply and a presence broadcast")
	}
	var ack map[string]string
	if err := json.Unmarshal(<-c.send, &ack); err != nil || ack["t"] != "nick.set" || ack["req"] != "x" || ack["nick"] != c.nick {
		t.Fatalf("bad rename reply: %v", ack)
	}
	for _, client := range []*Client{c, peer} {
		var p presenceOut
		if err := json.Unmarshal(<-client.send, &p); err != nil || p.T != "presence" || p.Online != 2 || len(p.Members) != 2 || p.Members[1].Nick != c.nick {
			t.Fatalf("bad presence: %+v", p)
		}
	}
	c.handle(&inMsg{T: "nick.set", Nick: "听众#2"})
	c.handle(&inMsg{T: "nick.set", Nick: " \t "})
	if c.nick != "听众#2" || len(peer.send) != 0 {
		t.Fatal("unchanged or empty nickname caused a presence update")
	}
}

func TestRenameDoesNotTransferQueueOwnership(t *testing.T) {
	r, _ := playbackRoom(t)
	c := joinNickTest(t, r, "甲")
	peer := joinNickTest(t, r, "乙")
	r.startedAt = r.hub.Now()
	if code, msg := r.pick(c, model.Track{ID: "mine", Source: "demo", Duration: 10}); code != "" {
		t.Fatal(msg)
	}
	c.handle(&inMsg{T: "nick.set", Nick: "丙"})
	peer.handle(&inMsg{T: "nick.set", Nick: "甲"})
	if code, _ := r.removeTrack(peer, "mine"); code != "forbidden" {
		t.Fatal("another session inherited delete permission")
	}
	if code, msg := r.removeTrack(c, "mine"); code != "" {
		t.Fatal(msg)
	}
}
