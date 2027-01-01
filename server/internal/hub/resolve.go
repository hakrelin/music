package hub

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/hakrelin/music/server/internal/model"
	"github.com/hakrelin/music/server/internal/provider"
)

// providerTimeout 是单次 provider 调用的上限。
//
// 为什么是 8 秒：网易云接口正常 100–500ms，偶尔 2–3s；再久就是挂了。
// 房间状态机等不起更久（会卡住切歌），所以超时就当失败，跳过这首。
const providerTimeout = 8 * time.Second

// urlCacheTTL 是解析结果的进程内缓存时长，docs §5 要求 ≤5 分钟。
// 网易云播放地址本身带过期时间，缓存久了会出现 403。
const urlCacheTTL = 4 * time.Minute

type urlEntry struct {
	url      string
	cover    string
	duration int
	exp      time.Time
}

// urlCache 是"source:id → 播放地址"的简单缓存。
//
// 只缓存 URL，不缓存 Track 其它字段；容量按房间规模估算很小，
// 不做 LRU——过期的条目在读取时顺带清掉即可。
type urlCache struct {
	mu sync.Mutex
	m  map[string]urlEntry
}

func newURLCache() *urlCache { return &urlCache{m: make(map[string]urlEntry)} }

func (c *urlCache) get(key string) (urlEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[key]
	if !ok || time.Now().After(e.exp) {
		delete(c.m, key)
		return urlEntry{}, false
	}
	return e, true
}

func (c *urlCache) put(key string, entry urlEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry.exp = time.Now().Add(urlCacheTTL)
	c.m[key] = entry
	// 防止极端情况下无限增长：超过 4096 条就整体清空（重新解析成本可接受）。
	if len(c.m) > 4096 {
		c.m = make(map[string]urlEntry)
	}
}

func trackKey(t model.Track) string {
	return t.Source + ":" + t.ID
}

// resolveTrack 填充 t.URL（必要时补 cover），带缓存。
//
// 会先复制一份再交给 provider，避免 provider 实现意外改动调用方的
// 队列元素；成功后才写回。
type resolveFlight struct {
	done   chan struct{}
	entry  urlEntry
	detail model.Track
	err    error
}

func (h *Hub) resolveTrack(ctx context.Context, t *model.Track) error {
	return h.resolveMedia(ctx, t, "", false)
}

// 仅在实际跳过曲目或当前播放刷新失败后记录，排除导入预检、预加载和缓存兜底成功。
// 通知程序只读取这些字段，不传递用户昵称、播放链接和上游错误。
func (h *Hub) reportVIPFailure(t model.Track, err error) {
	if !errors.Is(err, provider.ErrVIPPermission) || (t.Source != "wy" && t.Source != "kg") {
		return
	}
	origin := "auto"
	if t.Nick != "" {
		origin = "pick"
	}
	field := func(s string) string {
		r := []rune(strings.Join(strings.Fields(s), " "))
		if len(r) == 0 {
			return "-"
		}
		return url.QueryEscape(string(r[:min(len(r), 96)]))
	}
	h.log.Warn("vip_playback_denied", "source", t.Source, "track", field(t.ID),
		"origin", origin, "title", field(t.Name), "artist", field(t.Artist))
}

// ClearURLCache 清理进程内解析缓存（source 为空时清空全部，否则只清该音乐源）。
func (h *Hub) ClearURLCache(source string) {
	prefix := strings.TrimSpace(source)
	if prefix != "" {
		prefix += ":"
	}
	h.resolveMu.Lock()
	defer h.resolveMu.Unlock()
	h.urls.mu.Lock()
	defer h.urls.mu.Unlock()
	if prefix == "" {
		clear(h.urls.m)
		clear(h.resolving)
		clear(h.lastRefresh)
		return
	}
	for k := range h.urls.m {
		if strings.HasPrefix(k, prefix) {
			delete(h.urls.m, k)
		}
	}
	for k := range h.resolving {
		if strings.HasPrefix(k, prefix) {
			delete(h.resolving, k)
		}
	}
	for k := range h.lastRefresh {
		if strings.HasPrefix(k, prefix) {
			delete(h.lastRefresh, k)
		}
	}
}

func (h *Hub) resolveMedia(ctx context.Context, t *model.Track, failedURL string, lower bool) error {
	if t == nil || strings.TrimSpace(t.ID) == "" {
		return errors.New("曲目缺少 ID")
	}
	if t.Source == "" {
		t.Source = h.PrimaryProvider()
	}
	key := trackKey(*t)
	if lower {
		key += ":128k"
	}
	h.resolveMu.Lock()
	if failedURL != "" && time.Since(h.lastRefresh[key]) >= 2*time.Second {
		if h.lastRefresh == nil {
			h.lastRefresh = make(map[string]time.Time)
		}
		if len(h.lastRefresh) > 4096 {
			clear(h.lastRefresh)
		}
		h.lastRefresh[key] = time.Now()
		h.urls.mu.Lock()
		if old, ok := h.urls.m[key]; ok && old.url == failedURL {
			delete(h.urls.m, key)
		}
		h.urls.mu.Unlock()
	}
	if e, ok := h.urls.get(key); ok {
		h.resolveMu.Unlock()
		t.URL = e.url
		if t.Cover == "" {
			t.Cover = e.cover
		}
		if t.Source == "bili" && e.duration > 0 {
			t.Duration = e.duration
		}
		return nil
	}
	flight, exists := h.resolving[key]
	if !exists {
		flight = &resolveFlight{done: make(chan struct{})}
		h.resolving[key] = flight
		cp := *t
		go func() {
			resolveStarted := time.Now()
			callCtx, cancel := context.WithTimeout(context.Background(), providerTimeout)
			defer cancel()
			p, ok := h.reg.ForTrack(cp)
			var err error
			if !ok {
				err = fmt.Errorf("未知音乐源 %q", cp.Source)
			} else if fresh, ok := p.(provider.RefreshProvider); ok {
				// 一律走 ResolveFresh：客户端报错刷新时即使 lower=false 也必须重新
				// 签名（走缓存会拿到同一个已 403 的地址）。lower 决定要不要降到 128k。
				err = fresh.ResolveFresh(callCtx, &cp, lower)
			} else {
				err = p.Resolve(callCtx, &cp)
			}
			if err == nil && strings.TrimSpace(cp.URL) == "" {
				err = errors.New("音乐源没有返回播放地址")
			}
			// 兜底：解析失败（VIP 掉线、曲目 403、接口抽风）时，如果这首已经在
			// 对象存储缓存里，就直接用缓存地址播——不让「已有本地副本」的歌被跳过。
			if err != nil && (ok || cp.Source != "bili") {
				if fallback := h.fallbackURLFn(); fallback != nil {
					if cached, ok := fallback(cp.Source, cp.ID); ok && strings.TrimSpace(cached) != "" {
						h.log.Warn("播放地址解析失败，改用缓存地址兜底",
							"source", cp.Source, "track", cp.ID, "err", err.Error())
						cp.URL = cached
						err = nil
					}
				}
			}
			h.log.Info("播放地址解析完成", "source", cp.Source, "track", cp.ID, "lower", lower, "elapsedMs", time.Since(resolveStarted).Milliseconds(), "ok", err == nil)
			h.resolveMu.Lock()
			if err == nil {
				flight.entry = urlEntry{url: cp.URL, cover: cp.Cover, duration: cp.Duration}
				flight.detail = cp
			}
			flight.err = err
			if h.resolving[key] == flight {
				if err == nil {
					h.urls.put(key, flight.entry)
				}
				delete(h.resolving, key)
			}
			close(flight.done)
			h.resolveMu.Unlock()
		}()
	}
	h.resolveMu.Unlock()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-flight.done:
	}
	if flight.err != nil {
		return flight.err
	}
	t.URL = flight.entry.url
	fillTrackRefs(t, flight.detail)
	if t.Name == "" {
		t.Name = flight.detail.Name
	}
	if t.Artist == "" {
		t.Artist = flight.detail.Artist
	}
	if t.Album == "" {
		t.Album = flight.detail.Album
	}
	if t.Duration <= 0 || (t.Source == "bili" && flight.detail.Duration > 0) {
		t.Duration = flight.detail.Duration
	}
	if t.Cover == "" {
		t.Cover = flight.entry.cover
	}
	return nil
}

func fillTrackRefs(t *model.Track, detail model.Track) {
	if len(t.Artists) == 0 && (t.Artist == "" || t.Artist == detail.Artist) {
		t.Artists = detail.Artists
	}
	if t.AlbumID == "" && (t.Album == "" || t.Album == detail.Album) {
		t.AlbumID = detail.AlbumID
	}
}

// fillLyric 给「当前播放」的曲目补 LRC 歌词。
//
// 按契约（docs §2）只有当前曲目带 lyric，所以不能放进 resolveTrack：
// 队列里其它曲目在解析预取时不该拉歌词。歌词失败/为空都忽略，
// 绝不能因为歌词而让播放失败。
func (h *Hub) fillLyric(ctx context.Context, t *model.Track) {
	if t == nil || t.Lyric != "" {
		return
	}
	p, ok := h.reg.ForTrack(*t)
	if !ok {
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, providerTimeout)
	defer cancel()
	var lrc string
	var err error
	if lp, ok := p.(provider.LyricProvider); ok {
		if full, ferr := lp.LyricFull(callCtx, t.ID); ferr == nil {
			lrc, err = full.Lrc, nil
			if strings.TrimSpace(full.Trans) != "" {
				t.LyricTrans = full.Trans
			}
		} else {
			err = ferr
		}
	} else {
		lrc, err = p.Lyric(callCtx, t.ID)
	}
	if err != nil || strings.TrimSpace(lrc) == "" {
		return
	}
	t.Lyric = lrc
}

// checkTrack 预检单曲能否取到播放地址（不写入缓存、不动队列）。
// 用于「导入歌单」批量加入前筛掉放不了的曲目。
func (h *Hub) checkTrack(ctx context.Context, source, id string) (bool, string) {
	p, ok := h.reg.For(source)
	if !ok {
		return false, "未知音乐源"
	}
	track := model.Track{ID: id, Source: source}
	callCtx, cancel := context.WithTimeout(ctx, providerTimeout)
	defer cancel()
	if err := p.Resolve(callCtx, &track); err != nil {
		return false, err.Error()
	}
	if strings.TrimSpace(track.URL) == "" {
		return false, "没有可用的播放地址"
	}
	return true, ""
}

// playlistTracks 拉取一个歌单的曲目（电台补歌用）。
func (h *Hub) playlistTracks(ctx context.Context, source, playlistID string) (model.Playlist, []model.Track, error) {
	p, ok := h.reg.For(source)
	if !ok {
		return model.Playlist{}, nil, fmt.Errorf("未知音乐源 %q", source)
	}
	callCtx, cancel := context.WithTimeout(ctx, providerTimeout)
	defer cancel()
	pl, tracks, err := p.Playlist(callCtx, playlistID)
	if err != nil {
		return model.Playlist{}, nil, err
	}
	// 搜索/歌单结果不带 URL（docs §5），顺便把空 URL 清掉防止误用。
	for i := range tracks {
		tracks[i].URL = ""
		if tracks[i].Source == "" {
			tracks[i].Source = p.Name()
		}
	}
	return pl, tracks, nil
}

// searchTracks 搜歌曲。
func (h *Hub) searchTracks(ctx context.Context, source, q string, page, size int) ([]model.Track, int, error) {
	p, ok := h.reg.For(source)
	if !ok {
		return nil, 0, fmt.Errorf("未知音乐源 %q", source)
	}
	callCtx, cancel := context.WithTimeout(ctx, providerTimeout)
	defer cancel()
	return p.Search(callCtx, q, page, size)
}

// playlistSearch 是 playlist.search 的兜底实现。
//
// provider.Provider 接口（server/internal/provider/provider.go）没有歌单搜索方法，
// 所以这里用可选接口：实现了 SearchPlaylists 的 provider（demo，或将来补充的
// netease）走真实搜索，没实现的返回空列表而不是报错——前端拿到空列表可以
// 正常显示"没有结果"，不会打断"按歌单 ID 导入"主流程。
func (h *Hub) playlistSearch(ctx context.Context, source, q string, page, size int) ([]model.Playlist, int, error) {
	p, ok := h.reg.For(source)
	if !ok {
		return nil, 0, fmt.Errorf("未知音乐源 %q", source)
	}
	type playlistSearcher interface {
		SearchPlaylists(ctx context.Context, q string, page, size int) ([]model.Playlist, int, error)
	}
	if ps, ok := p.(playlistSearcher); ok {
		callCtx, cancel := context.WithTimeout(ctx, providerTimeout)
		defer cancel()
		return ps.SearchPlaylists(callCtx, q, page, size)
	}
	return []model.Playlist{}, 0, nil
}

// playlistGet 取歌单详情（playlist.get）。
func (h *Hub) playlistGet(ctx context.Context, source, id string, page int) (model.Playlist, []model.Track, error) {
	p, ok := h.reg.For(source)
	if !ok {
		return model.Playlist{}, nil, fmt.Errorf("未知音乐源 %q", source)
	}
	callCtx, cancel := context.WithTimeout(ctx, providerTimeout)
	defer cancel()
	var pl model.Playlist
	var tracks []model.Track
	var err error
	if pager, ok := p.(provider.PlaylistPager); ok {
		pl, tracks, err = pager.PlaylistPage(callCtx, id, page)
	} else {
		pl, tracks, err = p.Playlist(callCtx, id)
	}
	if err != nil {
		return model.Playlist{}, nil, err
	}
	for i := range tracks {
		tracks[i].URL = ""
		if tracks[i].Source == "" {
			tracks[i].Source = p.Name()
		}
	}
	return pl, tracks, nil
}

// userPlaylists 取用户公开歌单（user.playlists）。
func (h *Hub) userPlaylists(ctx context.Context, source, uid string) ([]model.Playlist, error) {
	p, ok := h.reg.For(source)
	if !ok {
		return nil, fmt.Errorf("未知音乐源 %q", source)
	}
	callCtx, cancel := context.WithTimeout(ctx, providerTimeout)
	defer cancel()
	return p.UserPlaylists(callCtx, uid)
}
