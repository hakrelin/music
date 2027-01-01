package hub

import (
	"context"
	"crypto/rand"
	"slices"
	"strconv"
	"strings"
	"time"
)

// All stage state is protected by Room.mu. The service lock only arbitrates
// the one active stage across rooms; never acquire a Room lock while holding it.
const ktvCapacity = 9

func (h *Hub) KTVConfigured() bool { return h.ktv != nil }
func (h *Hub) KTVEnabled() bool    { return h.ktv != nil && !h.ktv.disabled.Load() }

// Called at startup or under the admin configuration lock. Block new joins
// before closing the stage, then update everyone without reconnecting.
func (h *Hub) SetKTVEnabled(enabled bool) {
	if h.ktv == nil || h.ktv.disabled.Swap(!enabled) == !enabled {
		return
	}
	msg := mustJSON(map[string]any{"t": "ktv.enabled", "enabled": enabled})
	for _, r := range h.roomList() {
		r.mu.Lock()
		if !enabled && r.ktv != nil {
			r.closeKTVLocked()
		}
		r.broadcastLocked(msg)
		r.mu.Unlock()
	}
}

type ktvStage struct {
	members            map[*Client]string // per-entry media identity, independent of the room nickname
	line               []*Client
	stream             string
	live               bool
	title, lyrics      string
	duration, position int
	lyricShift         int
	at, deadline       int64
	paused             bool
}

type ktvMember struct {
	ID   string `json:"id"`
	Nick string `json:"nick"`
}

func (r *Room) ktvPayloadLocked(c *Client) []byte {
	k := r.ktv
	out := map[string]any{"t": "ktv.state", "active": k != nil}
	if k != nil {
		out["count"] = len(k.members)
		out["joined"] = k.members[c] != ""
		out["live"] = k.live
		if k.members[c] != "" || c.isAdmin() {
			line := make([]ktvMember, 0, len(k.line))
			for _, x := range k.line {
				line = append(line, ktvMember{x.session, x.nick})
			}
			out["line"] = line
			out["deadline"] = k.deadline
			if k.live {
				out["stream"] = k.stream
				out["title"] = k.title
				out["lyrics"] = k.lyrics
				out["duration"] = k.duration
				out["position"] = k.position
				out["lyricShift"] = k.lyricShift
				out["at"] = k.at
				out["paused"] = k.paused
			}
		}
	}
	return mustJSON(out)
}

func (r *Room) broadcastKTVLocked() {
	if r.ktv == nil {
		return
	}
	for c := range r.clients {
		c.enqueue(r.ktvPayloadLocked(c))
	}
}

func (r *Room) closeKTVLocked() {
	if r.ktv.stream != "" {
		go r.hub.ktv.retire(r.ktv.stream, "")
	}
	r.ktv = nil
	r.hub.ktv.owner.CompareAndSwap(r, nil)
	r.broadcastLocked(r.ktvPayloadLocked(nil))
}

// Every performance gets a new LiveKit room. Old publisher credentials never
// grant access to the next singer or a new performance in the same music room.
func (r *Room) nextSingerLocked() {
	k := r.ktv
	if k.stream != "" {
		go r.hub.ktv.retire(k.stream, "")
	}
	*k = ktvStage{members: k.members, line: slices.Delete(k.line, 0, 1)}
	r.resetDeadlineLocked()
}
func (r *Room) resetDeadlineLocked() {
	d := 5 * time.Minute
	if len(r.ktv.line) > 0 {
		d = 3 * time.Minute
	}
	r.ktv.deadline = r.hub.Now() + d.Milliseconds()
}
func (r *Room) expireKTVLocked(now int64) {
	k := r.ktv
	if k == nil || now < k.deadline {
		return
	}
	if len(k.line) == 0 {
		r.closeKTVLocked()
		return
	}
	r.nextSingerLocked()
	r.broadcastKTVLocked()
}

func (r *Room) leaveKTVLocked(c *Client) {
	k := r.ktv
	if k == nil || k.members[c] == "" {
		return
	}
	identity := k.members[c]
	delete(k.members, c)
	if len(k.members) == 0 {
		r.closeKTVLocked()
		return
	}
	if i := slices.Index(k.line, c); i == 0 {
		r.nextSingerLocked()
	} else {
		if i > 0 {
			k.line = slices.Delete(k.line, i, i+1)
		}
		if k.stream != "" {
			go r.hub.ktv.retire(k.stream, identity)
		}
	}
	r.broadcastKTVLocked()
}

func (c *Client) handleKTV(m *inMsg) {
	r := c.room
	r.mu.Lock()
	defer r.mu.Unlock()
	fail := func(msg string) { c.sendErrorCode("ktv", msg, m.Req) }
	svc := r.hub.ktv
	if !r.hub.KTVEnabled() || !c.joined || r.closed {
		fail("KTV 暂未开放")
		return
	}
	if _, ok := r.clients[c]; !ok {
		return
	}
	k := r.ktv
	now := r.hub.Now()
	if m.T == "ktv.enter" {
		if k == nil {
			if !svc.owner.CompareAndSwap(nil, r) {
				fail("另一个房间正在使用 KTV，请稍后再试")
				return
			}
			k = &ktvStage{members: make(map[*Client]string)}
			r.ktv = k
			r.resetDeadlineLocked()
		}
		if k.members[c] == "" {
			if len(k.members) >= ktvCapacity {
				fail("KTV 已满，最多 9 人")
				return
			}
			k.members[c] = rand.Text()
			r.broadcastKTVLocked()
		} else {
			c.enqueue(r.ktvPayloadLocked(c))
		}
		c.reply("", "", m.Req)
		return
	}
	if k == nil {
		fail("KTV 已结束")
		return
	}
	member := k.members[c] != ""
	if !member && !(c.isAdmin() && (m.T == "ktv.close" || m.T == "ktv.remove")) {
		fail("请先加入 KTV")
		return
	}
	index := slices.Index(k.line, c)
	switch m.T {
	case "ktv.lyric":
		id, err := strconv.ParseUint(m.ID, 10, 64)
		if err != nil || id == 0 || m.Source != "wy" {
			fail("请选择网易云歌曲")
			return
		}
		p, ok := r.hub.reg.For("wy")
		if !ok || c.ktvLyricBusy {
			fail("歌词服务暂不可用，请稍后重试")
			return
		}
		c.ktvLyricBusy = true
		identity := k.members[c]
		go func(id, req string) {
			ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
			defer cancel()
			lrc, err := p.Lyric(ctx, id)
			r.mu.Lock()
			defer r.mu.Unlock()
			c.ktvLyricBusy = false
			if r.ktv != k || k.members[c] != identity {
				c.sendErrorCode("ktv", "已退出本次 KTV", req)
				return
			}
			if err != nil || len(lrc) > 32000 {
				lrc = ""
			}
			c.sendJSON(map[string]string{"t": "ktv.lyric", "req": req, "lyric": lrc})
		}(m.ID, m.Req)
		return
	case "ktv.leave":
		r.leaveKTVLocked(c)
	case "ktv.close":
		if !c.isAdmin() {
			fail("仅房主或管理员可以结束 KTV")
			return
		}
		r.closeKTVLocked()
	case "ktv.wait":
		if r.blacklist[c.session] {
			fail("禁言期间不能排麦")
			return
		}
		if index < 0 {
			k.line = append(k.line, c)
			if len(k.line) == 1 {
				r.resetDeadlineLocked()
			}
			r.broadcastKTVLocked()
		}
	case "ktv.remove":
		i := slices.IndexFunc(k.line, func(x *Client) bool { return x.session == m.Session })
		if i < 0 {
			fail("麦序已经变化")
			return
		}
		if k.line[i] != c && !c.isAdmin() {
			fail("仅房主或管理员可以调整他人的麦序")
			return
		}
		if i == 0 {
			r.nextSingerLocked()
		} else {
			k.line = slices.Delete(k.line, i, i+1)
		}
		r.broadcastKTVLocked()
	case "ktv.start":
		if index != 0 || k.stream != "" || r.blacklist[c.session] {
			fail("请等待轮到自己再开麦")
			return
		}
		if len(m.Content) > 32000 || len(m.Name) > 360 || m.Duration < 0 || m.Duration > 1800000 {
			fail("歌词限 32 KB，伴奏限 30 分钟")
			return
		}
		k.stream = rand.Text()
		k.title = strings.TrimSpace(m.Name)
		k.duration = m.Duration
		k.lyrics = m.Content
		k.deadline = now + 45000
		svc.ticketLocked(c, m.Req, k, true)
		return
	case "ktv.ready":
		if index != 0 || k.stream == "" || k.stream != m.ID || k.live {
			fail("当前麦位已失效")
			return
		}
		k.live = true
		k.at = now
		k.deadline = now + int64((31 * time.Minute).Milliseconds())
		r.broadcastKTVLocked()
	case "ktv.listen":
		if !k.live || index == 0 || m.ID != k.stream {
			fail("本次演唱已结束")
			return
		}
		svc.ticketLocked(c, m.Req, k, false)
		return
	case "ktv.stop":
		if index == 0 && k.stream != "" && m.ID == k.stream {
			r.nextSingerLocked()
			r.broadcastKTVLocked()
		}
	case "ktv.time":
		if index != 0 || !k.live || m.ID != k.stream || m.Position < 0 || m.Position > k.duration {
			return
		}
		shift := max(-30000, min(m.LyricShift, 30000))
		if now-k.at < 300 && m.Paused == k.paused && shift == k.lyricShift {
			return
		}
		k.lyricShift = shift
		k.position = m.Position
		k.paused = m.Paused
		k.at = now
		payload := mustJSON(map[string]any{"t": "ktv.time", "stream": k.stream, "position": k.position, "at": now, "paused": k.paused, "lyricShift": shift})
		for x := range k.members {
			if x != c {
				x.enqueue(payload)
			}
		}
		return
	default:
		fail("未知的 KTV 操作")
		return
	}
	c.reply("", "", m.Req)
}
