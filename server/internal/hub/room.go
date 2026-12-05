package hub

import (
	"context"
	crand "crypto/rand"
	"fmt"
	"math"
	"math/rand/v2"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/hakrelin/music/server/internal/model"
	"github.com/hakrelin/music/server/internal/provider"
)

// Room 是一个收听单元。docs §1：queue[0] 就是当前曲目，startedAt 是它
// 开始播放的服务器毫秒时间；推进由服务器负责。
type Room struct {
	hub *Hub

	mu       sync.Mutex
	id       string
	name     string
	desc     string
	builtin  bool // 内置房（配置声明），永不回收
	isRadio  bool // 电台房：队列不足自动补歌
	needPwd  bool
	password string

	clients map[*Client]struct{}

	prepareFor        string
	nextID            string
	prepared          *model.Track
	prepareCancel     context.CancelFunc
	prepareExpiry     time.Time
	prepareRetry      time.Time
	prepareGeneration uint64
	preparing         bool
	queue             []model.Track
	startedAt         int64  // 毫秒；0 表示当前没有播放
	version           uint64 // 队列结构版本，用于"解析 URL 期间队列被改动"的校验
	// lastAdvanceAt 是上次推进的服务器毫秒时间，用于切歌防抖（见 advance）。
	lastAdvanceAt int64

	loop      bool
	random    bool
	modeRadio bool // 播放模式里的 radio（与"房间是电台房"isRadio 区分）
	goodMode  bool // 点赞模式（goodmode 消息可改，仅广播给前端，服务端暂无额外行为）
	banChoose bool // 禁点歌
	banSwitch bool // 禁切歌/投票
	volume    int

	likes     map[string]int
	likeVotes map[string]map[string]struct{}
	// likeVotes: trackID -> 点过赞的 session 集合，保证每人每首只能赞一次
	removeVotes   map[string]map[string]struct{}
	ownerPassword string
	votes         map[string]struct{}
	blacklist     map[string]bool // 禁言：session id
	messages      []model.ChatMsg
	playlistIDs   []string // 电台歌单源
	lastTrackID   string   // 上一首（补歌时避免立刻重复）

	refilling   bool
	busy        bool      // 正在解析/切换（同一时刻只允许一个状态机动作）
	refillAfter time.Time // 补歌失败后的退避时间

	closed     bool
	emptySince time.Time
}

func newRoom(h *Hub, id, name, desc string) *Room {
	return &Room{
		hub:         h,
		id:          id,
		name:        name,
		desc:        desc,
		clients:     make(map[*Client]struct{}),
		likes:       make(map[string]int),
		likeVotes:   make(map[string]map[string]struct{}),
		votes:       make(map[string]struct{}),
		removeVotes: make(map[string]map[string]struct{}),
		blacklist:   make(map[string]bool),
		volume:      80,
	}
}

// ID 返回房间 ID。
func (r *Room) ID() string { return r.id }

// CheckPassword 校验房间口令（httpapi 的 POST /api/rooms/{id}/auth 用）。
func (r *Room) CheckPassword(pwd string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return false
	}
	if !r.needPwd {
		return true
	}
	return pwd == r.password
}

// summary 返回房间列表项；房间已被回收时 ok=false。
func (r *Room) summary() (model.RoomSummary, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return model.RoomSummary{}, false
	}
	s := model.RoomSummary{
		ID:      r.id,
		Name:    r.name,
		Desc:    r.desc,
		Radio:   r.isRadio,
		NeedPwd: r.needPwd,
		Online:  len(r.clients),
		Builtin: r.builtin,
	}
	if len(r.queue) > 0 {
		q := r.queue[0]
		s.Now = &model.NowPlaying{Name: q.Name, Artist: q.Artist, Cover: q.Cover}
	}
	return s, true
}

// ---------- 会话上下线 ----------

// join 把连接加入房间；密码不对时返回错误码对应的哨兵错误。
// nick 会做房间内去重（同一房间不允许重名）。
func (r *Room) join(c *Client, pwd, nick string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return errRoomGone
	}
	if r.needPwd && pwd != r.password {
		return errBadPassword
	}
	if _, ok := r.clients[c]; ok {
		return nil
	}
	c.nick = r.uniqueNickLocked(nick)
	c.role = "user"
	r.clients[c] = struct{}{}
	r.emptySince = time.Time{}
	c.joined = true
	return nil
}

// uniqueNickLocked 生成房间内唯一的昵称：重名时追加 #2、#3……（总长 ≤16 字）。
func (r *Room) uniqueNickLocked(base string) string {
	if base == "" {
		base = "游客"
	}
	used := make(map[string]bool, len(r.clients))
	for c := range r.clients {
		used[c.nick] = true
	}
	if !used[base] {
		return base
	}
	baseRunes := []rune(base)
	for i := 2; i < 1000; i++ {
		suffix := fmt.Sprintf("#%d", i)
		suffixLen := utf8.RuneCountInString(suffix)
		head := baseRunes
		if len(head)+suffixLen > 16 {
			head = head[:16-suffixLen]
		}
		cand := string(head) + suffix
		if !used[cand] {
			return cand
		}
	}
	return base
}

// leave 把连接移出房间（幂等）。
func (r *Room) leave(c *Client) {
	r.mu.Lock()
	if _, ok := r.clients[c]; !ok {
		r.mu.Unlock()
		return
	}
	delete(r.clients, c)
	delete(r.votes, c.session)
	for _, votes := range r.removeVotes {
		delete(votes, c.session)
	}
	r.broadcastQueueLocked()
	online := len(r.clients)
	if online == 0 {
		r.emptySince = r.hub.nowFn()
	}
	r.mu.Unlock()

	if online > 0 {
		r.broadcastPresence()
	}
}

// ---------- 出站广播（Locked 版本要求调用方已持锁） ----------

func (r *Room) broadcastLocked(payload []byte) {
	for c := range r.clients {
		c.enqueue(payload)
	}
}

func (r *Room) statePayloadLocked() []byte {
	return mustJSON(stateOut{
		T:         "state",
		Loop:      r.loop,
		Random:    r.random,
		Radio:     r.modeRadio,
		GoodMode:  r.goodMode,
		BanChoose: r.banChoose,
		BanSwitch: r.banSwitch,
		Volume:    r.volume,
	})
}

func (r *Room) queuePayloadLocked() []byte {
	q := r.queueViewLocked()
	return mustJSON(queueOut{T: "queue", Queue: q})
}

func (r *Room) currentPayloadLocked() []byte {
	if len(r.queue) == 0 || r.startedAt == 0 {
		return mustJSON(currentOut{T: "current", Track: nil, StartedAt: 0})
	}
	t := r.queue[0]
	return mustJSON(currentOut{T: "current", Track: &t, StartedAt: r.startedAt})
}

func (r *Room) presencePayloadLocked() []byte {
	return mustJSON(presenceOut{T: "presence", Online: len(r.clients), Members: r.membersLocked()})
}

// membersLocked 返回房间在线成员（昵称 + 角色），按昵称排序。
// 调用方必须持锁。
func (r *Room) membersLocked() []memberOut {
	out := make([]memberOut, 0, len(r.clients))
	for c := range r.clients {
		role := "guest"
		if c.role == "root" {
			role = "root"
		} else if c.role == "admin" {
			role = "admin"
		}
		out = append(out, memberOut{Nick: c.nick, Role: role})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Nick < out[j].Nick })
	return out
}

// broadcastQueue / broadcastCurrent / broadcastState / broadcastPresence
// 是对外的不持锁版本，内部自己加锁。
func (r *Room) broadcastQueue() {
	r.mu.Lock()
	p := r.queuePayloadLocked()
	r.broadcastLocked(p)
	r.mu.Unlock()
}

func (r *Room) broadcastCurrent() {
	r.mu.Lock()
	p := r.currentPayloadLocked()
	r.broadcastLocked(p)
	r.mu.Unlock()
}

// broadcastQueueLocked / broadcastCurrentLocked 是持锁版本，供状态机内部使用。
func (r *Room) broadcastQueueLocked() {
	r.prepareNextLocked()
	r.broadcastLocked(r.queuePayloadLocked())
}

func (r *Room) broadcastCurrentLocked() {
	r.broadcastLocked(r.currentPayloadLocked())
}

func (r *Room) broadcastState() {
	r.mu.Lock()
	p := r.statePayloadLocked()
	r.broadcastLocked(p)
	r.prepareNextLocked()
	r.mu.Unlock()
}

func (r *Room) broadcastPresence() {
	r.mu.Lock()
	p := r.presencePayloadLocked()
	r.broadcastLocked(p)
	r.mu.Unlock()
}

func noticePayload(content, level string) []byte {
	return mustJSON(noticeOut{T: "notice", Content: content, Level: level})
}

// pushNotice 广播一条系统提示（不写聊天历史，与聊天区分）。
func (r *Room) pushNotice(content, level string) {
	p := noticePayload(content, level)
	r.mu.Lock()
	r.broadcastLocked(p)
	r.mu.Unlock()
}

func (r *Room) pushNoticeLocked(content, level string) {
	r.broadcastLocked(noticePayload(content, level))
}

// ---------- 供 ServeWS 使用的初始包 ----------

func (r *Room) helloPayloadLocked(c *Client) []byte {
	return mustJSON(helloOut{
		T:   "hello",
		Now: r.hub.Now(),
		Self: selfInfo{
			Session: c.session,
			Nick:    c.nick,
			Role:    c.role,
		},
		Room: roomBrief{ID: r.id, Name: r.name, Radio: r.isRadio, NeedPwd: r.needPwd},
	})
}

func (r *Room) snapshotPayloadLocked() []byte {
	q := r.queueViewLocked()
	likes := make(map[string]int, len(r.likes))
	for k, v := range r.likes {
		likes[k] = v
	}
	chat := make([]model.ChatMsg, len(r.messages))
	copy(chat, r.messages)
	return mustJSON(snapshotOut{
		T:         "snapshot",
		Next:      r.prepared,
		Online:    len(r.clients),
		Queue:     q,
		StartedAt: r.startedAt,
		Likes:     likes,
		Chat:      chat,
		Members:   r.membersLocked(),
	})
}

// ---------- 播放状态机 ----------

// start 在队列已经非空但还没开始播放时，解析第一首并启动播放。
func (r *Room) start() {
	r.mu.Lock()
	if r.closed || r.busy || r.startedAt > 0 || len(r.queue) == 0 {
		r.mu.Unlock()
		return
	}
	r.busy = true
	r.mu.Unlock()

	r.doStart()

	r.mu.Lock()
	r.busy = false
	r.mu.Unlock()
}

func (r *Room) doStart() {
	for attempt := 0; attempt < 4; attempt++ {
		r.mu.Lock()
		if r.closed || r.startedAt > 0 || len(r.queue) == 0 {
			r.mu.Unlock()
			return
		}
		cand := r.queue[0]
		r.mu.Unlock()

		err := r.hub.resolveTrack(context.Background(), &cand)

		r.mu.Lock()
		if r.closed || r.startedAt > 0 || len(r.queue) == 0 || r.queue[0].QueueID != cand.QueueID {
			r.mu.Unlock()
			return
		}
		if err != nil {
			// 这首放不了：从队列删掉，继续尝试下一首。
			r.queue = r.queue[1:]
			r.version++
			r.mu.Unlock()
			r.pushNotice(fmt.Sprintf("「%s」无法播放，已跳过", cand.Name), "warn")
			r.broadcastQueue()
			continue
		}
		r.queue[0] = cand
		r.startedAt = r.hub.Now()
		r.votes = make(map[string]struct{})
		r.version++
		r.broadcastCurrentLocked()
		r.broadcastQueueLocked()
		started := r.startedAt
		r.mu.Unlock()
		go r.loadLyrics(cand, started)
		r.hub.notePlayed(cand)
		return
	}

	r.mu.Lock()
	r.queue = nil
	r.startedAt = 0
	r.version++
	r.mu.Unlock()
	r.pushNotice("队列中的曲目暂时都无法播放，已清空队列", "error")
	r.broadcastQueue()
	r.broadcastCurrent()
}

// advance 切到下一首。
//
// reason: auto（播完）/ manual（admin next）/ vote（投票通过）。
func (r *Room) advance(reason string) {
	r.mu.Lock()
	if r.closed || r.busy || len(r.queue) == 0 {
		r.mu.Unlock()
		return
	}
	// auto 触发时再核对一次是否真的到期：tick 与手动切歌可能撞车。
	if reason == "auto" && r.startedAt > 0 {
		due := r.hub.Now() >= r.startedAt+int64(trackDuration(r.queue[0]))*1000
		if !due {
			r.mu.Unlock()
			return
		}
	}
	// 防抖：1.2 秒内只允许推进一次。前端偶尔会重复发 skip.vote（按钮+快捷键、
	// 或多端同时点），没有这道闸门就会连切两首。
	if now := r.hub.Now(); now-r.lastAdvanceAt < 1200 {
		r.mu.Unlock()
		return
	} else {
		r.lastAdvanceAt = now
	}
	r.busy = true
	r.mu.Unlock()

	r.doAdvance(reason)

	r.mu.Lock()
	r.busy = false
	r.mu.Unlock()
}

func (r *Room) doAdvance(reason string) {
	switchStarted := time.Now()
	for attempt := 0; attempt < 4; attempt++ {
		r.mu.Lock()
		if r.closed || len(r.queue) == 0 {
			r.mu.Unlock()
			return
		}
		fromID := r.queue[0].QueueID
		playedID := r.queue[0].ID
		idx := 0
		if len(r.queue) > 1 {
			idx = r.nextIndexLocked()
		} else {
			// 队列里只剩当前这一首。
			replay := r.loop || r.random || r.modeRadio || r.isRadio || reason == "manual" || reason == "vote"
			if !replay {
				// 普通房间自然播完：停止播放并清空队列。
				r.resetLikesLocked(playedID)
				r.queue = nil
				r.startedAt = 0
				r.lastTrackID = ""
				r.version++
				r.mu.Unlock()
				r.broadcastQueue()
				r.broadcastCurrent()
				return
			}
			idx = 0 // 重播同一首
		}
		cand := r.queue[idx]
		ready := r.prepared != nil && r.prepared.QueueID == cand.QueueID && time.Now().Before(r.prepareExpiry)
		if ready {
			cand.URL = r.prepared.URL
			if cand.Cover == "" {
				cand.Cover = r.prepared.Cover
			}
			if cand.Duration <= 0 || (cand.Source == "bili" && r.prepared.Duration > 0) {
				cand.Duration = r.prepared.Duration
			}
		}
		r.mu.Unlock()

		var err error
		if !ready {
			err = r.hub.resolveTrack(context.Background(), &cand)
		}

		r.mu.Lock()
		if r.closed {
			r.mu.Unlock()
			return
		}
		if len(r.queue) == 0 || r.queue[0].QueueID != fromID {
			r.mu.Unlock()
			return
		}
		idx = r.nextIndexLocked()
		if idx < 0 || r.queue[idx].QueueID != cand.QueueID {
			r.mu.Unlock()
			return
		}
		if err != nil {
			// 解析失败被跳过：这首不会播，点赞一并清掉。
			r.resetLikesLocked(cand.ID)
			r.queue = append(r.queue[:idx], r.queue[idx+1:]...)
			r.version++
			r.mu.Unlock()
			r.pushNotice(fmt.Sprintf("「%s」无法播放，已跳过", cand.Name), "warn")
			r.broadcastQueue()
			continue
		}

		newQueue := make([]model.Track, 0, len(r.queue))
		newQueue = append(newQueue, cand)
		for i, t := range r.queue {
			if i == idx || (i == 0 && idx != 0) {
				continue
			}
			newQueue = append(newQueue, t)
		}
		r.queue = newQueue
		// 上一首播完了：点赞计数归零，下次再进队重新累计。
		r.resetLikesLocked(playedID)
		r.startedAt = r.hub.Now()
		r.lastTrackID = cand.ID
		r.votes = make(map[string]struct{})
		r.version++
		r.broadcastCurrentLocked()
		r.broadcastQueueLocked()
		started := r.startedAt
		r.mu.Unlock()
		go r.loadLyrics(cand, started)
		r.hub.notePlayed(cand)
		r.hub.log.Info("切歌完成", "room", r.id, "track", cand.ID, "prepared", ready, "elapsedMs", time.Since(switchStarted).Milliseconds())
		return
	}

	// 连续多次解析失败：放弃这次推进，等下一轮 tick；队列保持原样。
	r.pushNotice("曲目解析失败，稍后重试", "error")
}

// radioPlaylistFanout 是一次补歌最多拉几个歌单。
//
// 只拉一个歌单时，整批候选都来自同一张专辑（东方原曲就是这种结构），
// 打乱之后仍然是"一堆原曲挨在一起"；拉 2~3 个歌单混在一个池子里再挑，
// 才不会出现观感上的"专辑连播"。
const radioPlaylistFanout = 3

// refillRadio 是服务器侧 DJ：电台房队列不足 3 首时从歌单补到 8 首。
//
// 关键点：
//   - 网络请求（拉歌单）在房间锁之外做；
//   - 拉多个歌单进同一个候选池，打乱后再挑，并尽量把同专辑的曲目隔开；
//   - 去重、避开上一首；
//   - 失败后退避 30 秒，避免每 500ms 打一次外部接口。
func (r *Room) refillRadio() {
	r.mu.Lock()
	if r.closed || r.refilling || r.busy {
		r.mu.Unlock()
		return
	}
	if !(r.isRadio || r.modeRadio) || len(r.queue) >= radioMinQueue {
		r.mu.Unlock()
		return
	}
	ids := append([]string(nil), r.playlistIDs...)
	last := r.lastTrackID
	prevGroup := ""
	if len(r.queue) > 0 {
		prevGroup = radioGroupKey(r.queue[len(r.queue)-1])
	}
	r.refilling = true
	r.mu.Unlock()

	var pool []model.Track
	if len(ids) > 0 {
		order := rand.Perm(len(ids))
		seen := make(map[string]bool)
		fetched := 0
		for i := 0; i < len(order) && fetched < radioPlaylistFanout; i++ {
			_, ts, err := r.hub.playlistTracks(context.Background(), r.hub.PrimaryProvider(), ids[order[i]])
			if err != nil || len(ts) == 0 {
				r.hub.log.Warn("电台歌单拉取失败", "room", r.id, "playlist", ids[order[i]], "err", err)
				continue
			}
			fetched++
			for _, t := range ts {
				k := t.Source + ":" + t.ID
				if seen[k] {
					continue
				}
				seen[k] = true
				pool = append(pool, t)
			}
		}
	}

	r.mu.Lock()
	r.refilling = false
	if r.closed {
		r.mu.Unlock()
		return
	}
	if len(pool) == 0 {
		r.refillAfter = r.hub.nowFn().Add(30 * time.Second)
		r.mu.Unlock()
		return
	}
	target := radioTargetQueue - len(r.queue)
	if target <= 0 {
		r.mu.Unlock()
		return
	}
	existing := make(map[string]bool, len(r.queue)+target)
	for _, t := range r.queue {
		existing[t.Source+":"+t.ID] = true
	}
	picked := pickRadioBatch(pool, existing, last, prevGroup, target)
	if len(picked) == 0 {
		r.mu.Unlock()
		return
	}
	r.queue = append(r.queue, picked...)
	r.sortUpcomingLocked()
	r.version++
	r.broadcastQueueLocked()
	r.mu.Unlock()

	r.start()
}

// radioClassOriginal / radioClassOther 是"原曲 vs 同人"两档分类。
//
// 电台歌单里既有 ZUN 的原曲 OST，也有各种同人 arrang（vocal / 电子改编）。
// 只按专辑轮转的话，原曲专辑每张 10 首、同人歌手往往一人一首，桶大小差太多，
// 会出现"整批都是原曲"——所以要先把两类分开，再让它们交替。
const (
	radioClassOriginal = "orig"
	radioClassOther    = "other"
)

// radioOriginalArtists 是判定"原曲"的歌手名（ZUN 的社团）。
// 用子串匹配，兼容「上海アリス幻樂団」「上海アリス幻乐団」等写法。
var radioOriginalArtists = []string{"上海アリス幻樂団", "上海アリス幻乐団", "上海爱丽丝幻乐团"}

// radioClass 判断一首歌属于原曲还是同人。
func radioClass(t model.Track) string {
	artist := strings.TrimSpace(t.Artist)
	for _, orig := range radioOriginalArtists {
		if strings.Contains(artist, orig) {
			return radioClassOriginal
		}
	}
	return radioClassOther
}

// pickRadioBatch 从候选池里挑一批补进队列的曲目。
//
// 选择规则（每一首重新算一次）：
//  1. 优先避免和上一首同类（原曲 / 同人）——权重 2；
//  2. 其次避免和上一首同专辑（同一张 OST 连播）——权重 1；
//  3. 同分时优先取剩余最多的桶（把大专辑摊开），再随机。
//
// 这样原曲和同人会交替出现；只有一类时退化成按专辑轮转；
// 只剩一张专辑时仍然能补满 target（否则电台会补不满歌）。
func pickRadioBatch(pool []model.Track, existing map[string]bool, lastID, prevGroup string, target int) []model.Track {
	if target <= 0 || len(pool) == 0 {
		return nil
	}
	shuffled := append([]model.Track(nil), pool...)
	rand.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })

	type bucket struct {
		class  string
		group  string
		tracks []model.Track
	}
	bucketOf := make(map[string]int)
	var buckets []*bucket
	for _, t := range shuffled {
		key := t.Source + ":" + t.ID
		if t.ID == lastID || existing[key] {
			continue
		}
		group := radioGroupKey(t)
		cls := radioClass(t)
		idx, ok := bucketOf[cls+"\x00"+group]
		if !ok {
			idx = len(buckets)
			bucketOf[cls+"\x00"+group] = idx
			buckets = append(buckets, &bucket{class: cls, group: group})
		}
		buckets[idx].tracks = append(buckets[idx].tracks, t)
	}

	picked := make([]model.Track, 0, target)
	take := func(t model.Track) {
		existing[t.Source+":"+t.ID] = true
		t.URL = ""
		t.Nick = ""
		t.Likes = 0
		t.QueueID = crand.Text()
		picked = append(picked, t)
	}

	lastClass, lastGroup := "", prevGroup
	for len(picked) < target {
		best, bestPenalty, bestRemain := -1, 1<<30, -1
		for i, b := range buckets {
			remain := len(b.tracks)
			if remain == 0 {
				continue
			}
			penalty := 0
			if lastClass != "" && b.class == lastClass {
				penalty += 2
			}
			if lastGroup != "" && b.group == lastGroup {
				penalty++
			}
			if penalty < bestPenalty || (penalty == bestPenalty && remain > bestRemain) {
				best, bestPenalty, bestRemain = i, penalty, remain
			}
		}
		if best < 0 {
			break
		}
		b := buckets[best]
		t := b.tracks[0]
		b.tracks = b.tracks[1:]
		take(t)
		lastClass, lastGroup = b.class, b.group
	}
	return picked
}

// radioGroupKey 是"同类曲目"的分组键：优先用专辑名，没有专辑时退回歌手。
// 电台里连续播同一张专辑最影响观感（东方原曲整张都是同一张 OST）。
func radioGroupKey(t model.Track) string {
	if a := strings.TrimSpace(t.Album); a != "" {
		return a
	}
	return strings.TrimSpace(t.Artist)
}

// ---------- 队列操作 ----------

// pick 点歌：追加到队尾；若当前没有播放则立刻开始。
func (r *Room) pick(c *Client, t model.Track) (string, string) {
	t.ID = strings.TrimSpace(t.ID)
	t.Name = strings.TrimSpace(t.Name)
	if t.ID == "" {
		return "bad_request", "曲目 ID 不能为空"
	}

	if t.Source == "" {
		t.Source = r.hub.PrimaryProvider()
	}
	// 时长兜底：搜索接口偶尔给不出 duration，点歌时按 ID 补一次，
	// 否则队列显示 00:00、自动切歌也会按 300 秒误判。
	if t.Duration <= 0 {
		if p, ok := r.hub.reg.ForTrack(t); ok {
			if dp, ok2 := p.(provider.DetailProvider); ok2 {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				if meta, derr := dp.TrackDetail(ctx, t.ID); derr == nil && meta.Duration > 0 {
					t.Duration = meta.Duration
					if t.Artist == "" {
						t.Artist = meta.Artist
					}
					if t.Cover == "" {
						t.Cover = meta.Cover
					}
				}
				cancel()
			}
		}
	}

	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return "room_not_found", "房间不存在"
	}
	if r.banChoose && !c.isAdmin() {
		r.mu.Unlock()
		return "forbidden", "房间已禁止点歌"
	}
	if len(r.queue) >= queueLimit {
		r.mu.Unlock()
		return "queue_full", "队列已满"
	}
	t.QueueID = crand.Text()
	t.Nick = c.nick
	t.Likes = 0
	t.URL = ""
	r.queue = append(r.queue, t)
	r.sortUpcomingLocked()
	r.version++
	r.broadcastQueueLocked()
	needStart := r.startedAt == 0
	r.mu.Unlock()

	if needStart {
		go r.start()
	}
	return "", ""
}

// removeTrack 删除队列项：admin/root 可删任意，普通用户只能删自己点的。
func (r *Room) removeTrack(c *Client, id string) (string, string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "bad_request", "曲目 ID 不能为空"
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return "room_not_found", "房间不存在"
	}
	idx := -1
	for i, t := range r.queue {
		if t.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		r.mu.Unlock()
		return "not_found", "队列里没有这首"
	}
	if !c.isAdmin() && r.queue[idx].Nick != c.nick {
		r.mu.Unlock()
		return "forbidden", "只能删除自己点的歌"
	}
	removedCurrent := idx == 0
	removedID := r.queue[idx].ID
	r.queue = append(r.queue[:idx], r.queue[idx+1:]...)
	// 被删掉的歌不再播，点赞清零（下次重新点进来从头累计）。
	r.resetLikesLocked(removedID)
	r.version++
	if removedCurrent {
		r.startedAt = 0
		r.lastTrackID = ""
	}
	r.broadcastQueueLocked()
	if removedCurrent {
		r.broadcastCurrentLocked()
	}
	needStart := removedCurrent && len(r.queue) > 0
	r.mu.Unlock()

	if needStart {
		r.start()
	}
	return "", ""
}

// topTrack 置顶：移到"下一首"的位置（不打断当前播放）。
func (r *Room) topTrack(c *Client, id string) (string, string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "bad_request", "曲目 ID 不能为空"
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return "room_not_found", "房间不存在"
	}
	if !c.isAdmin() {
		return "forbidden", "没有权限"
	}
	idx := -1
	for i, t := range r.queue {
		if t.ID == id {
			idx = i
			break
		}
	}
	if idx < 0 {
		return "not_found", "队列里没有这首"
	}
	if idx == 0 {
		return "", ""
	}
	target := 0
	if r.startedAt > 0 {
		target = 1
	}
	if idx == target {
		return "", ""
	}
	t := r.queue[idx]
	r.queue = append(r.queue[:idx], r.queue[idx+1:]...)
	rest := make([]model.Track, 0, len(r.queue)+1)
	rest = append(rest, r.queue[:target]...)
	rest = append(rest, t)
	rest = append(rest, r.queue[target:]...)
	r.queue = rest
	r.nextID = ""
	r.version++
	r.broadcastQueueLocked()
	return "", ""
}

// clearQueue 清空队列：保留当前播放曲目，其余全部删掉。
func (r *Room) clearQueue(c *Client) (string, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return "room_not_found", "房间不存在"
	}
	if !c.isAdmin() {
		return "forbidden", "没有权限"
	}
	if r.startedAt > 0 && len(r.queue) > 0 {
		r.queue = r.queue[:1]
	} else {
		r.queue = nil
		r.startedAt = 0
	}
	r.version++
	r.broadcastQueueLocked()
	return "", ""
}

// ---------- 投票 / 点赞 / 聊天 / 模式 ----------

// voteSkip 记一票；达到 ceil(在线人数 × voteSkipRatio) 后切歌。
func (r *Room) voteSkip(c *Client) (string, string) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return "room_not_found", "房间不存在"
	}
	if r.banSwitch && !c.isAdmin() {
		r.mu.Unlock()
		return "forbidden", "房间已禁止切歌"
	}
	if r.startedAt == 0 || len(r.queue) == 0 {
		r.mu.Unlock()
		return "not_playing", "当前没有播放"
	}
	r.votes[c.session] = struct{}{}
	online := len(r.clients)
	threshold := int(math.Ceil(r.hub.voteRatio * float64(online)))
	if threshold < 1 {
		threshold = 1
	}
	got := len(r.votes)
	passed := got >= threshold
	if passed {
		r.votes = make(map[string]struct{})
	}
	r.mu.Unlock()

	if passed {
		r.advance("vote")
		return "", ""
	}
	r.pushNotice(fmt.Sprintf("投票切歌 %d/%d", got, threshold), "info")
	return "", ""
}

// good 给当前队列里的某首点赞。
func (r *Room) good(c *Client, id string) (string, string) {
	id = strings.TrimSpace(id)
	if id == "" {
		return "bad_request", "曲目 ID 不能为空"
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return "room_not_found", "房间不存在"
	}
	if r.likeVotes[id] == nil {
		r.likeVotes[id] = make(map[string]struct{})
	}
	if _, dup := r.likeVotes[id][c.session]; dup {
		return "already", "你已经点过赞了"
	}
	r.likeVotes[id][c.session] = struct{}{}
	if len(r.likeVotes) > 4096 {
		r.likeVotes = map[string]map[string]struct{}{id: {c.session: struct{}{}}}
	}
	found := false
	for i := range r.queue {
		if r.queue[i].ID == id {
			r.likes[id]++
			r.queue[i].Likes = r.likes[id]
			found = true
			break
		}
	}
	if !found {
		return "not_found", "队列里没有这首"
	}
	// 点赞越多的越靠前（当前播放的这首不动）。
	r.sortUpcomingLocked()
	r.broadcastQueueLocked()
	return "", ""
}

// sortUpcomingLocked 把「当前曲目之后」按点赞数从多到少稳定排序。
//
// 只排 queue[1:]：正在播放的那首永远留在 0 位，否则别人点个赞就会把
// 正在听的歌换掉。稳定排序保证同赞数时维持原来的点歌顺序。
func (r *Room) sortUpcomingLocked() {
	if len(r.queue) < 3 {
		return
	}
	tail := r.queue[1:]
	sort.SliceStable(tail, func(i, j int) bool { return tail[i].Likes > tail[j].Likes })
}

// resetLikesLocked 清掉一首歌的点赞统计（含「谁赞过」的去重集合）。
//
// 语义：点赞只影响「这一次排队」的播放顺序。一首歌播完之后计数归零，
// 下次再被点进来从头累计 —— 否则热门曲攒下的赞会让它永远插队。
func (r *Room) resetLikesLocked(id string) {
	if id == "" {
		return
	}
	delete(r.likes, id)
	delete(r.likeVotes, id)
	for i := range r.queue {
		if r.queue[i].ID == id {
			r.queue[i].Likes = 0
		}
	}
}

// chat 发一条聊天消息。
func (r *Room) chat(c *Client, content string) (string, string) {
	if r.isBlacklisted(c.session) {
		return "banned", "你已被禁言"
	}
	content = strings.TrimSpace(content)
	if content == "" {
		return "bad_request", "消息不能为空"
	}
	if utf8.RuneCountInString(content) > 200 {
		content = string([]rune(content)[:200])
	}
	return r.appendChat(c, content, nil)
}

// chatSticker 发一张表情包。url 由 hub 侧根据表情库 ID 解析得到，
// 客户端无法自行指定，避免把聊天区变成任意图片外链。
func (r *Room) chatSticker(c *Client, url string) (string, string) {
	if r.isBlacklisted(c.session) {
		return "banned", "你已被禁言"
	}
	url = strings.TrimSpace(url)
	if url == "" {
		return "bad_request", "表情包地址为空"
	}
	// 表情消息不带文字：前端据此隐藏气泡、把图片按贴图尺寸渲染。
	return r.appendChat(c, "", []string{url})
}

// appendChat 统一处理历史裁剪与广播。
func (r *Room) appendChat(c *Client, content string, images []string) (string, string) {
	msg := model.ChatMsg{
		Type:    "chat",
		Nick:    c.nick,
		Content: content,
		Images:  images,
		TS:      r.hub.Now(),
		Session: c.session,
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return "room_not_found", "房间不存在"
	}
	r.messages = append(r.messages, msg)
	if len(r.messages) > chatHistoryLimit {
		r.messages = r.messages[len(r.messages)-chatHistoryLimit:]
	}
	r.broadcastLocked(mustJSON(chatOut{T: "chat", Msg: msg}))
	r.mu.Unlock()
	return "", ""
}

// isBlacklisted 查询 session 是否被禁言。
func (r *Room) isBlacklisted(session string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.blacklist[session]
}

// setBlacklist 设置/解除禁言。返回受影响客户端的连接（如果在线），用于私聊提示。
func (r *Room) setBlacklist(session string, black bool) (string, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return "room_not_found", "房间不存在"
	}
	if black {
		r.blacklist[session] = true
	} else {
		delete(r.blacklist, session)
	}
	return "", ""
}

// notifySession 给某个 session 的在线连接发一条私密 notice。
func (r *Room) notifySession(session, content, level string) {
	p := noticePayload(content, level)
	r.mu.Lock()
	for c := range r.clients {
		if c.session == session {
			c.enqueue(p)
		}
	}
	r.mu.Unlock()
}

// setMode 设置播放模式；缺省（nil）的字段不改。
func (r *Room) setMode(c *Client, loop, random, radio *bool) (string, string) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return "room_not_found", "房间不存在"
	}
	if !c.isAdmin() {
		r.mu.Unlock()
		return "forbidden", "没有权限"
	}
	if loop != nil {
		r.loop = *loop
	}
	if random != nil {
		r.random = *random
		r.nextID = ""
	}
	radioOn := false
	if radio != nil {
		r.modeRadio = *radio
		radioOn = *radio
	}
	p := r.statePayloadLocked()
	r.broadcastLocked(p)
	r.prepareNextLocked()
	r.mu.Unlock()

	if radioOn {
		r.refillRadio()
	}
	return "", ""
}

// setVolume 设置房间音量（0–100）。服务端只存并广播，实际音量由客户端设置。
func (r *Room) setVolume(c *Client, value int) (string, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return "room_not_found", "房间不存在"
	}
	if !c.isAdmin() {
		return "forbidden", "没有权限"
	}
	if value < 0 {
		value = 0
	}
	if value > 100 {
		value = 100
	}
	r.volume = value
	r.broadcastLocked(r.statePayloadLocked())
	return "", ""
}

// setBan 设置 banChoose / banSwitch（协议里的 ban 消息）。
// 缺省字段不改；成功后广播 state，前端据此禁用点歌/切歌按钮。
func (r *Room) setBan(c *Client, choose, switchTo *bool) (string, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return "room_not_found", "房间不存在"
	}
	if !c.isAdmin() {
		return "forbidden", "没有权限"
	}
	if choose != nil {
		r.banChoose = *choose
	}
	if switchTo != nil {
		r.banSwitch = *switchTo
	}
	r.broadcastLocked(r.statePayloadLocked())
	return "", ""
}

// setGoodMode 设置点赞模式（协议里的 goodmode 消息）。
func (r *Room) setGoodMode(c *Client, on bool) (string, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return "room_not_found", "房间不存在"
	}
	if !c.isAdmin() {
		return "forbidden", "没有权限"
	}
	r.goodMode = on
	r.broadcastLocked(r.statePayloadLocked())
	return "", ""
}

// loadRadio 把预设歌单装进房间的 defaultPlaylists 并补队。
func (r *Room) loadRadio(c *Client, presetID string) (string, string) {
	if !c.isAdmin() {
		return "forbidden", "没有权限"
	}
	preset, ok := r.hub.PresetByID(presetID)
	if !ok {
		return "bad_preset", "未知的电台预设"
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return "room_not_found", "房间不存在"
	}
	r.playlistIDs = append([]string(nil), preset.Playlists...)
	r.modeRadio = true
	r.refillAfter = time.Time{}
	r.version++
	r.broadcastLocked(r.statePayloadLocked())
	r.mu.Unlock()

	r.pushNotice("已切换电台：「"+preset.Label+"」", "info")
	r.refillRadio()
	return "", ""
}

// next 是 admin/root 的强制切歌（docs §4.1 的 next）。
func (r *Room) next(c *Client) (string, string) {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return "room_not_found", "房间不存在"
	}
	if !c.isAdmin() {
		r.mu.Unlock()
		return "forbidden", "没有权限"
	}
	empty := len(r.queue) == 0
	r.mu.Unlock()

	if empty {
		return "not_playing", "当前没有播放"
	}
	r.advance("manual")
	return "", ""
}

// queueViewLocked decorates only pending entries and discards obsolete ballots.
func (r *Room) queueViewLocked() []model.Track {
	q := append([]model.Track{}, r.queue...)
	live := map[string]bool{}
	need := max(1, int(math.Ceil(r.hub.voteRatio*float64(len(r.clients)))))
	for i := range q {
		if i == 0 {
			continue
		}
		live[q[i].QueueID] = true
		q[i].RemoveVotes = len(r.removeVotes[q[i].QueueID])
		q[i].RemoveNeed = need
	}
	for id := range r.removeVotes {
		if !live[id] {
			delete(r.removeVotes, id)
		}
	}
	return q
}

func (r *Room) voteRemove(c *Client, entry string) (string, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return "room_not_found", "房间不存在"
	}
	if _, ok := r.clients[c]; !ok {
		return "forbidden", "请先进入房间"
	}
	if r.banSwitch && !c.isAdmin() {
		return "forbidden", "房间已禁止切歌及投票删除"
	}
	idx := -1
	for i, t := range r.queue {
		if t.QueueID == entry && entry != "" {
			idx = i
			break
		}
	}
	if idx < 0 {
		return "not_found", "队列里没有这首"
	}
	if idx == 0 {
		return "bad_request", "当前歌曲请使用投票切歌"
	}
	votes := r.removeVotes[entry]
	if votes == nil {
		votes = map[string]struct{}{}
		r.removeVotes[entry] = votes
	}
	if _, ok := votes[c.session]; ok {
		return "already_voted", "你已经投过票了"
	}
	votes[c.session] = struct{}{}
	need := max(1, int(math.Ceil(r.hub.voteRatio*float64(len(r.clients)))))
	message := fmt.Sprintf("投票删除「%s」 %d/%d", r.queue[idx].Name, len(votes), need)
	if len(votes) >= need {
		message = "投票通过，已删除「" + r.queue[idx].Name + "」"
		r.resetLikesLocked(r.queue[idx].ID)
		r.queue = append(r.queue[:idx], r.queue[idx+1:]...)
		r.version++
		delete(r.removeVotes, entry)
	}
	r.broadcastQueueLocked()
	r.pushNoticeLocked(message, "info")
	return "", message
}

func (r *Room) OwnerPassword() string { r.mu.Lock(); defer r.mu.Unlock(); return r.ownerPassword }
func (r *Room) setOwnerPassword(c *Client, password string) (string, string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.builtin || c.role != "root" {
		return "forbidden", "只有房主可以修改普通房间的管理密码"
	}
	if n := utf8.RuneCountInString(password); n < 1 || n > 64 {
		return "bad_request", "管理密码需为 1–64 字"
	}
	r.ownerPassword = password
	return "", "房间管理密码已修改"
}
