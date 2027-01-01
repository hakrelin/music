package hub

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func testKTVRoom(t *testing.T) *Room {
	t.Helper()
	svc, err := NewKTVService("test", strings.Repeat("x", 40))
	if err != nil {
		t.Fatal(err)
	}
	return newRoom(New(Options{KTV: svc}), "room", "测试", "")
}

func ktvRequest(t *testing.T, c *Client, action string, m inMsg, ok bool) map[string]any {
	t.Helper()
	m.T = "ktv." + action
	m.Req = "call"
	c.handle(&m)
	for len(c.send) > 0 {
		var result map[string]any
		if err := json.Unmarshal(<-c.send, &result); err != nil {
			t.Fatal(err)
		}
		if result["req"] == m.Req {
			if (result["t"] == "error") == ok {
				t.Fatalf("unexpected %s reply: %v", action, result["message"])
			}
			return result
		}
	}
	t.Fatalf("%s missing reply", action)
	return nil
}

type fixtureWY struct{ *playbackProvider }

func (fixtureWY) Name() string { return "wy" }

func TestKTVLyricForMembersOnly(t *testing.T) {
	r := testKTVRoom(t)
	r.hub.reg.Register(fixtureWY{&playbackProvider{}})
	a := joinNickTest(t, r, "A")
	ktvRequest(t, a, "lyric", inMsg{ID: "42", Source: "wy"}, false)
	ktvRequest(t, a, "enter", inMsg{}, true)
	ktvRequest(t, a, "lyric", inMsg{ID: "invalid", Source: "wy"}, false)
	a.handle(&inMsg{T: "ktv.lyric", Req: "fixture", Source: "wy", ID: "42"})
	eventually(t, func() bool { return len(a.send) > 0 })
	var resp map[string]string
	if json.Unmarshal(<-a.send, &resp) != nil || resp["req"] != "fixture" || resp["lyric"] != "[00:00]42" || len(r.queue) != 0 {
		t.Fatal("unexpected lyric response")
	}
}

func TestKTVSwitchReleasesStageAndBlocksReentry(t *testing.T) {
	r := testKTVRoom(t)
	h := r.hub
	h.rooms["room"] = r
	a := joinNickTest(t, r, "听众")
	ktvRequest(t, a, "enter", inMsg{}, true)
	ktvRequest(t, a, "wait", inMsg{}, true)
	h.SetKTVEnabled(false)
	if h.KTVEnabled() || r.ktv != nil || h.ktv.owner.Load() != nil || !a.joined {
		t.Fatal("关闭 KTV 应释放舞台、保留普通房间连接")
	}
	ktvRequest(t, a, "enter", inMsg{}, false)
	h.SetKTVEnabled(true)
	ktvRequest(t, a, "enter", inMsg{}, true)
	if len(r.ktv.line) != 0 {
		t.Fatal("重新启用后不应恢复旧麦序")
	}
}

func TestKTVStageLimitAndDisconnect(t *testing.T) {
	r := testKTVRoom(t)
	other := newRoom(r.hub, "other", "其他", "")
	guest := joinNickTest(t, other, "其他人")
	var participants []*Client
	for i := 0; i < ktvCapacity+1; i++ {
		c := joinNickTest(t, r, fmt.Sprint("听众", i))
		ktvRequest(t, c, "enter", inMsg{}, i < ktvCapacity)
		participants = append(participants, c)
	}
	ktvRequest(t, guest, "enter", inMsg{}, false)
	a, b := participants[0], participants[1]
	ktvRequest(t, a, "wait", inMsg{}, true)
	ktvRequest(t, a, "wait", inMsg{}, true)
	ktvRequest(t, b, "wait", inMsg{}, true)
	if len(r.ktv.line) != 2 {
		t.Fatal("duplicate queued singer")
	}
	ktvRequest(t, a, "close", inMsg{}, false)
	ktvRequest(t, b, "remove", inMsg{Session: a.session}, false)
	ktvRequest(t, b, "start", inMsg{}, false)
	r.leave(a)
	if len(r.ktv.line) != 1 || r.ktv.line[0] != b {
		t.Fatal("next singer not promoted")
	}
	ktvRequest(t, participants[9], "enter", inMsg{}, true)
	r.expireKTVLocked(r.ktv.deadline)
	if len(r.ktv.line) != 0 {
		t.Fatal("idle singer not skipped")
	}
	r.expireKTVLocked(r.ktv.deadline)
	ktvRequest(t, guest, "enter", inMsg{}, true)
	r2 := newRoom(New(Options{}), "off", "off", "")
	ktvRequest(t, joinNickTest(t, r2, "a"), "enter", inMsg{}, false)
}

func TestKTVMediaGrantsAndCut(t *testing.T) {
	r := testKTVRoom(t)
	a := joinNickTest(t, r, "歌手")
	b := joinNickTest(t, r, "听众")
	admin := joinNickTest(t, r, "管理员")
	admin.role = "admin"
	for _, c := range []*Client{a, b} {
		ktvRequest(t, c, "enter", inMsg{}, true)
		ktvRequest(t, c, "wait", inMsg{}, true)
	}
	ktvRequest(t, a, "start", inMsg{Content: strings.Repeat("x", 32001)}, false)
	t1 := ktvRequest(t, a, "start", inMsg{Duration: 60000}, true)
	id := t1["stream"].(string)
	ktvRequest(t, b, "ready", inMsg{ID: id}, false)
	ktvRequest(t, a, "ready", inMsg{ID: id}, true)
	t2 := ktvRequest(t, b, "listen", inMsg{ID: id}, true)
	allowed := r.hub.ktv.allowed
	if !allowed(t1["token"].(string)) || !allowed(t2["token"].(string)) || allowed("invalid") {
		t.Fatal("invalid live grants")
	}
	b.handle(&inMsg{T: "ktv.time", ID: id, Paused: true, Position: 1000})
	if r.ktv.paused {
		t.Fatal("audience controlled accompaniment")
	}
	a.handle(&inMsg{T: "ktv.time", ID: id, Paused: true, Position: 1000, LyricShift: 500})
	if !r.ktv.paused || r.ktv.position != 1000 || r.ktv.lyricShift != 500 {
		t.Fatal("missing singer position")
	}
	ktvRequest(t, admin, "remove", inMsg{Session: a.session}, true)
	if allowed(t1["token"].(string)) || allowed(t2["token"].(string)) || r.ktv.line[0] != b || r.ktv.live {
		t.Fatal("stale media access after cut")
	}
	ktvRequest(t, admin, "close", inMsg{}, true)
	if r.ktv != nil || r.hub.ktv.owner.Load() != nil {
		t.Fatal("stage not released")
	}
}
