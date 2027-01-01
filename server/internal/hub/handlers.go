package hub

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/hakrelin/music/server/internal/model"
	"github.com/hakrelin/music/server/internal/provider"
)

// handle 分发客户端消息（docs §4.1）。未知类型回 error 而不是断开，
// 方便前端灰度上线新消息类型时老服务端还能正常用。
func (c *Client) handle(m *inMsg) {
	if strings.HasPrefix(m.T, "ktv.") {
		c.handleKTV(m)
		return
	}
	switch m.T {
	case "ping":
		c.sendJSON(pongOut{T: "pong", Now: c.hub.Now()})

	case "hello":
		// 重复 hello：连接已经建立，忽略。

	case "nick.set":
		c.handleNick(m)

	case "chat":
		c.handleChat(m)

	case "pick":
		t := model.Track{
			ID:       m.ID,
			Source:   m.Source,
			Name:     m.Name,
			Artist:   m.Artist,
			Artists:  m.Artists,
			AlbumID:  m.AlbumID,
			Album:    m.Album,
			Cover:    m.Cover,
			Duration: m.Duration,
			Fee:      m.Fee,
		}
		code, msg := c.room.pick(c, t)
		c.reply(code, msg, m.Req)

	case "media.refresh":
		c.handleMediaRefresh(m)

	case "search":
		c.handleSearch(m)

	case "playlist.search":
		c.handlePlaylistSearch(m)

	case "playlist.get":
		c.handlePlaylistGet(m)

	case "user.search":
		c.handleUserSearch(m)

	case "sticker.delete":
		c.handleStickerDelete(m)
	case "track.check":
		c.handleTrackCheck(m)
	case "user.playlists":
		c.handleUserPlaylists(m)

	case "queue.remove":
		code, msg := c.room.removeTrack(c, m.ID)
		c.reply(code, msg, m.Req)

	case "queue.remove.vote":
		code, msg := c.room.voteRemove(c, m.ID)
		c.reply(code, msg, m.Req)

	case "room.password":
		code, msg := c.room.setOwnerPassword(c, m.Password)
		c.reply(code, msg, m.Req)

	case "queue.top":
		code, msg := c.room.topTrack(c, m.ID)
		c.reply(code, msg, m.Req)

	case "queue.clear":
		code, msg := c.room.clearQueue(c)
		c.reply(code, msg, m.Req)

	case "skip.vote":
		code, msg := c.room.voteSkip(c)
		c.reply(code, msg, m.Req)

	case "auth":
		c.handleAuth(m)

	case "radio.load":
		code, msg := c.room.loadRadio(c, m.Preset)
		c.reply(code, msg, m.Req)

	case "next":
		code, msg := c.room.next(c)
		c.reply(code, msg, m.Req)

	case "mode":
		code, msg := c.room.setMode(c, m.Loop, m.Random, m.Radio)
		c.reply(code, msg, m.Req)

	case "ban":
		code, msg := c.room.setBan(c, m.Choose, m.Switch)
		c.reply(code, msg, m.Req)

	case "goodmode":
		if m.On == nil {
			c.sendErrorCode("bad_request", "缺少 on", m.Req)
			return
		}
		code, msg := c.room.setGoodMode(c, *m.On)
		c.reply(code, msg, m.Req)

	case "volume":
		if m.Value == nil {
			c.sendErrorCode("bad_request", "缺少 value", m.Req)
			return
		}
		code, msg := c.room.setVolume(c, *m.Value)
		c.reply(code, msg, m.Req)

	case "good":
		code, msg := c.room.good(c, m.ID)
		c.reply(code, msg, m.Req)

	case "chat.black":
		c.handleBlacklist(m, true)

	case "chat.unblack":
		c.handleBlacklist(m, false)

	default:
		c.sendErrorCode("unknown_type", "未知消息类型："+m.T, m.Req)
	}
}

// reply 统一处理 (code, message) 形式的房间操作结果。
func (c *Client) reply(code, msg, req string) {
	if code == "" {
		if req != "" {
			c.sendJSON(map[string]any{"t": "ok", "req": req, "message": msg})
		}
		return
	}
	c.sendErrorCode(code, msg, req)
}

func (c *Client) handleNick(m *inMsg) {
	nick := sanitizeNick(m.Nick)
	if nick == "" {
		c.sendErrorCode("bad_request", "昵称不能为空", m.Req)
		return
	}
	r := c.room
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.clients[c]; !ok || r.closed {
		c.sendErrorCode("room_not_found", "已离开房间", m.Req)
		return
	}
	before := c.nick
	r.assignNickLocked(c, nick)
	actual := c.nick
	c.sendJSON(map[string]string{"t": "nick.set", "req": m.Req, "nick": actual})
	if before != actual {
		r.restoreNickLocked(before)
		r.broadcastKTVLocked()
		r.broadcastLocked(r.presencePayloadLocked())
	}
}

func (c *Client) handleChat(m *inMsg) {
	// 带 sticker 字段的是「发一张表情包」：ID 必须能在表情库里解析出来，
	// 否则直接拒绝——不能让客户端自己塞任意图片 URL（那是 XSS/盗链入口）。
	if id := strings.TrimSpace(m.Sticker); id != "" {
		if c.hub.stickerURL == nil {
			c.sendErrorCode("bad_request", "这个部署没有开启表情包", m.Req)
			return
		}
		url, ok := c.hub.stickerURL(id)
		if !ok {
			c.sendErrorCode("bad_request", "表情包不存在", m.Req)
			return
		}
		code, msg := c.room.chatSticker(c, url)
		if code != "" {
			c.sendErrorCode(code, msg, m.Req)
		}
		return
	}
	code, msg := c.room.chat(c, m.Content)
	if code != "" {
		c.sendErrorCode(code, msg, m.Req)
	}
}

func (c *Client) handleAuth(m *inMsg) {
	role := strings.ToLower(strings.TrimSpace(m.Role))
	rootPwd, adminPwd := c.hub.passwords()
	var want string
	switch role {
	case "root":
		want = rootPwd
	case "admin":
		want = adminPwd
	default:
		c.sendErrorCode("bad_request", "未知角色", m.Req)
		return
	}
	c.room.mu.Lock()
	defer c.room.mu.Unlock()
	localOwner := role == "root" && c.room.ownerPassword != "" && m.Password == c.room.ownerPassword
	// 本房间管理密码与服务器口令均可认证，空口令始终拒绝。
	if !localOwner && (want == "" || m.Password != want) {
		c.sendErrorCode("bad_password", "口令不对", m.Req)
		return
	}
	c.role = role
	c.room.broadcastLocked(c.room.presencePayloadLocked())
	c.sendJSON(authOut{
		T:       "auth",
		Role:    role,
		OK:      true,
		Message: "房主认证成功",
	})
	c.hub.log.Info("认证成功", "room", c.room.id, "session", c.session, "role", role)
}

func (c *Client) handleBlacklist(m *inMsg, black bool) {
	if !c.isAdmin() {
		c.sendErrorCode("forbidden", "没有权限", m.Req)
		return
	}
	session := strings.TrimSpace(m.Session)
	if session == "" {
		c.sendErrorCode("bad_request", "缺少 session", m.Req)
		return
	}
	code, msg := c.room.setBlacklist(session, black)
	c.reply(code, msg, m.Req)
	if black {
		c.room.notifySession(session, "你已被管理员禁言", "warn")
	} else {
		c.room.notifySession(session, "你已被解除禁言", "info")
	}
}

// sourceOf 解析消息里的 source：空则用主 provider，非法则报错。
func (c *Client) sourceOf(src string) (string, bool) {
	src = strings.TrimSpace(src)
	if src == "" {
		return c.hub.PrimaryProvider(), true
	}
	if _, ok := c.hub.reg.For(src); ok {
		return src, true
	}
	return "", false
}

func (c *Client) paging(m *inMsg) (page, size int) {
	page = m.Page
	if page < 1 {
		page = 1
	}
	size = m.Size
	if size <= 0 {
		size = 10
	}
	if size > 30 {
		size = 30
	}
	return page, size
}

func (c *Client) handleSearch(m *inMsg) {
	source, ok := c.sourceOf(m.Source)
	if !ok {
		c.sendErrorCode("bad_source", "未知音乐源", m.Req)
		return
	}
	page, size := c.paging(m)
	tracks, total, err := c.hub.searchTracks(context.Background(), source, m.Q, page, size)
	if err != nil {
		c.sendErrorCode("provider_error", "搜索失败："+err.Error(), m.Req)
		return
	}
	if tracks == nil {
		tracks = []model.Track{}
	}
	c.sendJSON(searchOut{T: "search", Req: m.Req, Tracks: tracks, Total: total})
}

func (c *Client) handlePlaylistSearch(m *inMsg) {
	source, ok := c.sourceOf(m.Source)
	if !ok {
		c.sendErrorCode("bad_source", "未知音乐源", m.Req)
		return
	}
	page, size := c.paging(m)
	playlists, total, err := c.hub.playlistSearch(context.Background(), source, m.Q, page, size)
	if err != nil {
		c.sendErrorCode("provider_error", "歌单搜索失败："+err.Error(), m.Req)
		return
	}
	if playlists == nil {
		playlists = []model.Playlist{}
	}
	c.sendJSON(playlistSearchOut{T: "playlist.search", Req: m.Req, Playlists: playlists, Total: total})
}

func (c *Client) handlePlaylistGet(m *inMsg) {
	source, ok := c.sourceOf(m.Source)
	if !ok {
		c.sendErrorCode("bad_source", "未知音乐源", m.Req)
		return
	}
	id := strings.TrimSpace(m.ID)
	if id == "" {
		c.sendErrorCode("bad_request", "歌单 ID 不能为空", m.Req)
		return
	}
	pl, tracks, err := c.hub.playlistGet(context.Background(), source, id, max(1, m.Page))
	if err != nil {
		c.sendErrorCode("provider_error", "歌单读取失败："+err.Error(), m.Req)
		return
	}
	if tracks == nil {
		tracks = []model.Track{}
	}
	c.sendJSON(playlistGetOut{T: "playlist.get", Req: m.Req, Playlist: pl, Tracks: tracks})
}

func (c *Client) handleUserPlaylists(m *inMsg) {
	source, ok := c.sourceOf(m.Source)
	if !ok {
		c.sendErrorCode("bad_source", "未知音乐源", m.Req)
		return
	}
	uid := strings.TrimSpace(m.UID)
	if uid == "" {
		c.sendErrorCode("bad_request", "用户 ID 不能为空", m.Req)
		return
	}
	playlists, err := c.hub.userPlaylists(context.Background(), source, uid)
	if err != nil {
		c.sendErrorCode("provider_error", "用户歌单读取失败："+err.Error(), m.Req)
		return
	}
	if playlists == nil {
		playlists = []model.Playlist{}
	}
	c.sendJSON(userPlaylistsOut{T: "user.playlists", Req: m.Req, Playlists: playlists})
}

// handleStickerDelete 让房间管理员删掉别人乱传的表情（内置表情不可删）。
func (c *Client) handleStickerDelete(m *inMsg) {
	if !c.isAdmin() {
		c.sendErrorCode("forbidden", "只有房主 / 管理员可以删除表情", m.Req)
		return
	}
	if c.hub.stickerDelete == nil {
		c.sendErrorCode("disabled", "表情库未启用", m.Req)
		return
	}
	id := strings.TrimSpace(m.ID)
	if id == "" {
		c.sendErrorCode("bad_request", "缺少表情 ID", m.Req)
		return
	}
	if err := c.hub.stickerDelete(id); err != nil {
		c.sendErrorCode("delete_failed", err.Error(), m.Req)
		return
	}
	c.sendJSON(stickerDeleteOut{T: "sticker.delete", Req: m.Req, OK: true})
}

// handleTrackCheck 预检单曲能否取到播放地址（导入歌单批量加入前用）。
func (c *Client) handleTrackCheck(m *inMsg) {
	source, ok := c.sourceOf(m.Source)
	if !ok {
		c.sendErrorCode("bad_source", "未知音乐源", m.Req)
		return
	}
	id := strings.TrimSpace(m.ID)
	if id == "" {
		c.sendErrorCode("bad_request", "曲目 ID 不能为空", m.Req)
		return
	}
	okPlay, reason := c.hub.checkTrack(context.Background(), source, id)
	c.sendJSON(trackCheckOut{T: "track.check", Req: m.Req, OK: okPlay, Reason: reason})
}

// writeHTTPError 输出 docs §3 约定的错误 JSON。
func writeHTTPError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}

func (c *Client) handleUserSearch(m *inMsg) {
	source, ok := c.sourceOf(m.Source)
	if !ok {
		c.sendErrorCode("bad_source", "未知音乐源", m.Req)
		return
	}
	p, _ := c.hub.reg.For(source)
	ps, ok := p.(provider.UserSearcher)
	if !ok {
		c.sendErrorCode("unsupported", "该音乐源暂不支持用户搜索", m.Req)
		return
	}
	page, size := c.paging(m)
	ctx, cancel := context.WithTimeout(context.Background(), providerTimeout)
	defer cancel()
	users, total, err := ps.SearchUsers(ctx, m.Q, page, size)
	if err != nil {
		c.sendErrorCode("provider_error", "用户搜索失败："+err.Error(), m.Req)
		return
	}
	if users == nil {
		users = []model.User{}
	}
	c.sendJSON(map[string]any{"t": "user.search", "req": m.Req, "users": users, "total": total})
}
