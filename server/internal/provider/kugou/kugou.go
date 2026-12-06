// Package kugou 是酷狗音乐音源（source = "kg"）。
//
// 用的是酷狗移动端那套公开接口，不需要登录：
//
//	搜索   http://mobilecdn.kugou.com/api/v3/search/song?keyword=..&page=..&pagesize=..
//	取址   http://m.kugou.com/app/i/getSongInfo.php?cmd=playInfo&hash=<hash>
//	歌词   http://krcs.kugou.com/search?hash=<hash>  →  lyrics.kugou.com/download
//
// 能力边界（和 B 站一致，够用就好）：
//   - 只做「搜索 + 取播放地址 + 歌词」，不支持歌单（Playlist / UserPlaylists 返回错误）；
//   - 播放地址通常是 128k mp3，偶有 320k 也按接口返回的原样用；
//   - 返回的地址有时效性（URL 里带时间戳），失败时 hub 会重新要一次。
package kugou

import (
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hakrelin/music/server/internal/model"
)

const (
	sourceName = "kg"

	defaultMobileBase   = "http://mobilecdn.kugou.com"
	defaultSearchV2Base = "https://songsearch.kugou.com"
	defaultPlayBase     = "http://m.kugou.com"
	defaultTrackerBase  = "http://trackercdn.kugou.com"
	defaultLyricBase    = "http://krcs.kugou.com"
	defaultLyricCdn     = "http://lyrics.kugou.com"
	defaultCoverBase    = "https://imge.kugou.com/stdmusic/480/"

	maxBodyBytes = 4 << 20
	userAgent    = "Mozilla/5.0 (Linux; Android 13; Pixel 7) AppleWebKit/537.36 " +
		"(KHTML, like Gecko) Chrome/120.0 Mobile Safari/537.36"

	// trackerKeySalt 是 tracker 接口的 key 盐（社区长期在用的固定值）。
	trackerKeySalt = "kgcloudv2"
	// hqCacheLimit 限制"128k hash → 320k hash"映射表的条目数，避免长期跑内存涨。
	hqCacheLimit = 5000
)

// Config 是酷狗音源配置。目前只需要开关和超时，接口本身不需要登录态。
type Config struct {
	Enabled        bool
	TimeoutSeconds int
}

// Provider 实现 provider.Provider 与 provider.DetailProvider。
type Provider struct {
	client *http.Client

	mobileBase   string
	searchV2Base string
	playBase     string
	trackerBase  string
	lyricBase    string
	lyricCdn     string
	coverBase    string
	// loginEndPoint 只给测试用：默认指向 login-user.kugou.com。
	loginEndPoint string

	// hqMu / hqHashes：搜索时记下「128k hash → 320k hash」。
	// tracker 接口按 hash 自身品质返回文件，所以想拿 320k 必须用 320k 的 hash；
	// Track.ID 用 128k hash（对缓存/日志更稳），这里做一层旁路映射。
	//
	// 同一个锁还保护扫码登录带来的 token / userid / mid（都很短，争用可忽略）。
	hqMu     sync.RWMutex
	hqHashes map[string]string
	token    string
	userID   string
	mid      string
}

// New 构造酷狗音源。
func New(cfg Config) *Provider {
	timeout := time.Duration(cfg.TimeoutSeconds) * time.Second
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	return &Provider{
		client:       &http.Client{Timeout: timeout},
		mobileBase:   defaultMobileBase,
		searchV2Base: defaultSearchV2Base,
		playBase:     defaultPlayBase,
		trackerBase:  defaultTrackerBase,
		lyricBase:    defaultLyricBase,
		lyricCdn:     defaultLyricCdn,
		coverBase:    defaultCoverBase,
		hqHashes:     make(map[string]string),
	}
}

// Name 返回音源标识，前端用它区分 track.source。
func (p *Provider) Name() string { return sourceName }

type searchResp struct {
	Status int `json:"status"`
	Data   struct {
		Total int        `json:"total"`
		Info  []songItem `json:"info"`
	} `json:"data"`
	Error string `json:"error"`
}

type songItem struct {
	SongName   string      `json:"songname"`
	SingerName string      `json:"singername"`
	AlbumName  string      `json:"album_name"`
	AlbumID    flexID      `json:"album_id"`
	Duration   json.Number `json:"duration"` // 秒
	Hash       string      `json:"hash"`
	Hash320    string      `json:"320hash"`
	Privilege  int         `json:"privilege"`
	PayType    int         `json:"pay_type"`
}

// flexID 兼容 album_id 既可能是数字也可能是字符串。
type flexID string

func (f *flexID) UnmarshalJSON(b []byte) error {
	s := strings.Trim(strings.TrimSpace(string(b)), `"`)
	if s == "null" {
		s = ""
	}
	*f = flexID(s)
	return nil
}

// Search 关键词搜索。page 从 1 开始，size 为每页条数。
func (p *Provider) Search(ctx context.Context, q string, page, size int) ([]model.Track, int, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, 0, fmt.Errorf("搜索词为空")
	}
	if page <= 0 {
		page = 1
	}
	if size <= 0 || size > 50 {
		size = 20
	}
	// song_search_v2（网页版搜索）比 mobilecdn 多两样东西：
	//  1. Image：带日期路径的封面模板（mobilecdn 只给 album_id，
	//     而 imge.kugou.com/stdmusic/480/{album_id}.jpg 现在对多数专辑返回通用唱片占位图）；
	//  2. HQFileHash：320k hash，免去自己拼。
	// 所以优先用它，失败再退回 mobilecdn。
	if tracks, total, err := p.searchV2(ctx, q, page, size); err == nil && len(tracks) > 0 {
		return tracks, total, nil
	}

	u := fmt.Sprintf("%s/api/v3/search/song?format=json&keyword=%s&page=%d&pagesize=%d",
		p.mobileBase, url.QueryEscape(q), page, size)
	var resp searchResp
	if err := p.getJSON(ctx, u, &resp); err != nil {
		return nil, 0, err
	}
	if resp.Status != 0 && resp.Status != 1 && len(resp.Data.Info) == 0 {
		return nil, 0, fmt.Errorf("酷狗搜索返回 status=%d %s", resp.Status, resp.Error)
	}
	out := make([]model.Track, 0, len(resp.Data.Info))
	for _, s := range resp.Data.Info {
		id := strings.ToLower(strings.TrimSpace(s.Hash))
		if id == "" {
			continue
		}
		if hq := strings.ToLower(strings.TrimSpace(s.Hash320)); hq != "" {
			p.rememberHQ(id, hq)
		}
		out = append(out, model.Track{
			ID:       id,
			Source:   sourceName,
			Name:     strings.TrimSpace(s.SongName),
			Artist:   strings.TrimSpace(s.SingerName),
			Album:    strings.TrimSpace(s.AlbumName),
			Duration: seconds(s.Duration.String()),
			Cover:    p.coverURL(string(s.AlbumID)),
		})
	}
	return out, resp.Data.Total, nil
}

// searchV2 走网页版 song_search_v2，能拿到真实封面模板（Image 里的 {size} 占位）。
func (p *Provider) searchV2(ctx context.Context, q string, page, size int) ([]model.Track, int, error) {
	u := fmt.Sprintf("%s/song_search_v2?keyword=%s&page=%d&pagesize=%d",
		p.searchV2Base, url.QueryEscape(q), page, size)
	var resp struct {
		Status int `json:"status"`
		Data   struct {
			Total int `json:"total"`
			Lists []struct {
				SongName   string      `json:"SongName"`
				SingerName string      `json:"SingerName"`
				AlbumName  string      `json:"AlbumName"`
				AlbumID    flexID      `json:"AlbumID"`
				FileHash   string      `json:"FileHash"`
				HQFileHash string      `json:"HQFileHash"`
				SQFileHash string      `json:"SQFileHash"`
				Duration   json.Number `json:"Duration"`
				Image      string      `json:"Image"`
			} `json:"lists"`
		} `json:"data"`
	}
	if err := p.getJSON(ctx, u, &resp); err != nil {
		return nil, 0, err
	}
	out := make([]model.Track, 0, len(resp.Data.Lists))
	for _, it := range resp.Data.Lists {
		id := strings.ToLower(strings.TrimSpace(it.FileHash))
		if id == "" {
			continue
		}
		if hq := strings.ToLower(strings.TrimSpace(it.HQFileHash)); hq != "" {
			p.rememberHQ(id, hq)
		}
		out = append(out, model.Track{
			ID:       id,
			Source:   sourceName,
			Name:     strings.TrimSpace(it.SongName),
			Artist:   strings.TrimSpace(it.SingerName),
			Album:    strings.TrimSpace(it.AlbumName),
			Duration: seconds(it.Duration.String()),
			Cover:    firstNonEmpty(p.coverFromTemplate(it.Image), p.coverURL(string(it.AlbumID))),
		})
	}
	return out, resp.Data.Total, nil
}

// coverFromTemplate 把酷狗封面模板（含 {size} 占位）换成 480 并强制 https。
func (p *Provider) coverFromTemplate(tpl string) string {
	tpl = strings.TrimSpace(tpl)
	if tpl == "" {
		return ""
	}
	tpl = strings.ReplaceAll(tpl, "{size}", "480")
	if strings.HasPrefix(tpl, "http://") {
		tpl = "https://" + strings.TrimPrefix(tpl, "http://")
	}
	if !strings.HasPrefix(tpl, "http") {
		return ""
	}
	return tpl
}

// UserPlaylists 不支持：酷狗的用户歌单接口现在匿名拿不到（搜索用户接口也不返回结果），
// 明确报错让前端提示，而不是静默返回空列表。
func (p *Provider) UserPlaylists(_ context.Context, _ string) ([]model.Playlist, error) {
	return nil, fmt.Errorf("酷狗音源暂不支持按用户查歌单，可用歌单 ID 或链接导入")
}

type playInfo struct {
	ErrCode    int         `json:"errcode"`
	Error      string      `json:"error"`
	URL        string      `json:"url"`
	BitRate    int         `json:"bitRate"`
	ExtName    string      `json:"extName"`
	SongName   string      `json:"songName"`
	SingerName string      `json:"singerName"`
	AlbumName  string      `json:"albumName"`
	AlbumID    flexID      `json:"albumid"`
	AlbumImg   string      `json:"album_img"`
	Img        string      `json:"img"`
	TimeLength json.Number `json:"timeLength"` // 秒
	FileSize   json.Number `json:"fileSize"`
}

// Resolve 取播放地址。
//
// 顺序：
//  1. 搜索时见过这首的 320k hash → 走 tracker 拿 320k mp3（免费曲目都能拿到，
//     付费曲目 tracker 会返回 status=2 没地址，自然落到第 2 步）；
//  2. 回落移动端 playInfo，通常给 128k mp3；
//  3. 两步都没有地址就报错，由 hub 决定用缓存兜底还是跳过。
func (p *Provider) Resolve(ctx context.Context, t *model.Track) error {
	if t == nil {
		return fmt.Errorf("曲目为空")
	}
	hash := strings.TrimSpace(t.ID)
	if hash == "" {
		return fmt.Errorf("酷狗曲目缺少 hash")
	}

	if hq, ok := p.lookupHQ(hash); ok {
		// 320k 拿不到不是错误：付费曲目就是这种情况，继续走 128k。
		if url, err := p.trackerResolve(ctx, hq); err == nil && url != "" {
			t.URL = url
			p.fillMetaFromPlayInfo(ctx, t, hash)
			return nil
		}
	}

	info, err := p.playInfo(ctx, hash)
	if err != nil {
		return err
	}
	if strings.TrimSpace(info.URL) == "" {
		return fmt.Errorf("酷狗没有返回播放地址（可能需要会员）")
	}
	t.URL = strings.Replace(strings.TrimSpace(info.URL), "http://", "https://", 1)
	applyPlayInfo(t, info, p.coverURL(string(info.AlbumID)))
	return nil
}

// fillMetaFromPlayInfo 只在 tracker 成功时补元数据（时长/歌手/封面），失败忽略。
func (p *Provider) fillMetaFromPlayInfo(ctx context.Context, t *model.Track, hash string) {
	if t.Name != "" && t.Artist != "" && t.Duration > 0 && t.Cover != "" {
		return
	}
	info, err := p.playInfo(ctx, hash)
	if err != nil {
		return
	}
	applyPlayInfo(t, info, p.coverURL(string(info.AlbumID)))
}

// applyPlayInfo 把 playInfo 里的元数据补进曲目（不覆盖已有的非空值）。
func applyPlayInfo(t *model.Track, info playInfo, cover string) {
	if t.Duration <= 0 {
		t.Duration = seconds(info.TimeLength.String())
	}
	if t.Name == "" {
		t.Name = strings.TrimSpace(info.SongName)
	}
	if t.Artist == "" {
		t.Artist = strings.TrimSpace(info.SingerName)
	}
	if t.Album == "" {
		t.Album = strings.TrimSpace(info.AlbumName)
	}
	if t.Cover == "" || isOldCoverShape(t.Cover) {
		// 老版本把封面拼成 stdmusic/480/{album_id}.jpg，那是酷狗的通用唱片占位图；
		// playInfo 里若有 album_img / img（新版是按日期分目录的真实封面）就替换掉。
		fresh := firstNonEmpty(strings.TrimSpace(info.AlbumImg), strings.TrimSpace(info.Img))
		switch {
		case fresh != "" && !isOldCoverShape(fresh):
			t.Cover = normalizeCover(fresh)
		case t.Cover == "":
			t.Cover = cover
		}
	}
}

// isOldCoverShape 判断是不是「按 album_id 直接拼」的老封面（酷狗对它返回占位图）。
func isOldCoverShape(u string) bool {
	u = strings.TrimSpace(u)
	i := strings.Index(u, "/stdmusic/")
	if i < 0 {
		return false
	}
	parts := strings.Split(u[i+len("/stdmusic/"):], "/")
	if len(parts) != 2 {
		return false
	}
	name := strings.TrimSuffix(parts[1], ".jpg")
	if name == "" {
		return false
	}
	for _, r := range name {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// normalizeCover 统一成 https。
func normalizeCover(u string) string {
	u = strings.TrimSpace(u)
	if strings.HasPrefix(u, "http://") {
		return "https://" + strings.TrimPrefix(u, "http://")
	}
	return u
}

// TrackDetail 补齐单曲元数据（点歌时兜底时长/封面）。
func (p *Provider) TrackDetail(ctx context.Context, id string) (model.Track, error) {
	info, err := p.playInfo(ctx, strings.TrimSpace(id))
	if err != nil {
		return model.Track{}, err
	}
	t := model.Track{
		ID:       strings.TrimSpace(id),
		Source:   sourceName,
		Name:     strings.TrimSpace(info.SongName),
		Artist:   strings.TrimSpace(info.SingerName),
		Album:    strings.TrimSpace(info.AlbumName),
		Duration: seconds(info.TimeLength.String()),
		Cover:    firstNonEmpty(strings.TrimSpace(info.AlbumImg), strings.TrimSpace(info.Img), p.coverURL(string(info.AlbumID))),
	}
	if t.Name == "" && t.Duration == 0 {
		return model.Track{}, fmt.Errorf("酷狗查不到这个 hash")
	}
	return t, nil
}

type lyricSearchResp struct {
	Status     int `json:"status"`
	Candidates []struct {
		ID        flexID `json:"id"`
		AccessKey string `json:"accesskey"`
		Duration  int    `json:"duration"`
		Song      string `json:"song"`
		Singer    string `json:"singer"`
	} `json:"candidates"`
}

type lyricDownloadResp struct {
	Status  int    `json:"status"`
	Content string `json:"content"`
}

// Lyric 取 LRC 歌词：先按 hash 找候选，再下载第一条并按 base64 解码。
// 任何一步失败都返回空歌词 + error，调用方会忽略（歌词不能影响播放）。
func (p *Provider) Lyric(ctx context.Context, id string) (string, error) {
	hash := strings.TrimSpace(id)
	if hash == "" {
		return "", fmt.Errorf("酷狗曲目缺少 hash")
	}
	u := fmt.Sprintf("%s/search?ver=1&man=yes&client=mobi&keyword=&duration=&hash=%s", p.lyricBase, url.QueryEscape(hash))
	var cands lyricSearchResp
	if err := p.getJSON(ctx, u, &cands); err != nil {
		return "", err
	}
	if len(cands.Candidates) == 0 {
		return "", fmt.Errorf("酷狗没有该曲目的歌词")
	}
	c := cands.Candidates[0]
	if strings.TrimSpace(c.AccessKey) == "" || strings.TrimSpace(string(c.ID)) == "" {
		return "", fmt.Errorf("酷狗歌词候选缺少 id/accesskey")
	}
	dl := fmt.Sprintf("%s/download?ver=1&client=pc&id=%s&accesskey=%s&fmt=lrc&charset=utf8",
		p.lyricCdn, url.QueryEscape(string(c.ID)), url.QueryEscape(c.AccessKey))
	var resp lyricDownloadResp
	if err := p.getJSON(ctx, dl, &resp); err != nil {
		return "", err
	}
	if strings.TrimSpace(resp.Content) == "" {
		return "", fmt.Errorf("酷狗歌词内容为空")
	}
	raw, err := base64.StdEncoding.DecodeString(resp.Content)
	if err != nil {
		return "", fmt.Errorf("酷狗歌词解码失败: %w", err)
	}
	lrc := strings.TrimPrefix(string(raw), "\ufeff")
	return strings.TrimSpace(lrc), nil
}

// trackerResolve 用 tracker 接口按 hash 取指定品质的地址。
//
// 免费曲目 query br=hq 就能拿到 320k mp3；付费/会员曲目会返回 status=2 且没有 url，
// 这时返回错误，调用方回落到 128k。
func (p *Provider) trackerResolve(ctx context.Context, hash string) (string, error) {
	hash = strings.TrimSpace(hash)
	if hash == "" {
		return "", fmt.Errorf("酷狗 tracker 缺少 hash")
	}
	sum := md5.Sum([]byte(hash + trackerKeySalt))
	key := hex.EncodeToString(sum[:])
	u := fmt.Sprintf("%s/i/v2/?key=%s&hash=%s&br=hq&appid=1005&pid=2&cmd=25&behavior=play",
		p.trackerBase, key, url.QueryEscape(hash))
	if token, userID := p.Token(), p.UserID(); token != "" {
		u += "&token=" + url.QueryEscape(token)
		if userID != "" {
			u += "&userid=" + url.QueryEscape(userID)
		}
	}
	var resp struct {
		Status   int          `json:"status"`
		BitRate  int          `json:"bitRate"`
		ExtName  string       `json:"extName"`
		FileSize json.Number  `json:"fileSize"`
		URL      flexStrSlice `json:"url"`
	}
	if err := p.getJSON(ctx, u, &resp); err != nil {
		return "", err
	}
	got := strings.TrimSpace(resp.URL.first())
	if got == "" {
		return "", fmt.Errorf("酷狗 tracker 没有返回地址（status=%d，可能需要会员）", resp.Status)
	}
	return strings.Replace(got, "http://", "https://", 1), nil
}

// flexStrSlice 兼容 tracker 的 url 字段是数组或字符串两种形态。
type flexStrSlice []string

func (f *flexStrSlice) UnmarshalJSON(b []byte) error {
	trimmed := strings.TrimSpace(string(b))
	if trimmed == "null" || trimmed == "" {
		*f = nil
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var arr []string
		if err := json.Unmarshal(b, &arr); err != nil {
			return err
		}
		*f = arr
		return nil
	}
	var one string
	if err := json.Unmarshal(b, &one); err != nil {
		return err
	}
	*f = []string{one}
	return nil
}

func (f flexStrSlice) first() string {
	for _, v := range f {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// rememberHQ 记下 128k hash 对应的 320k hash（超过上限就整体清空，够用且不会无限涨）。
func (p *Provider) rememberHQ(hash128, hash320 string) {
	if hash128 == "" || hash320 == "" || hash128 == hash320 {
		return
	}
	p.hqMu.Lock()
	defer p.hqMu.Unlock()
	if len(p.hqHashes) >= hqCacheLimit {
		p.hqHashes = make(map[string]string, hqCacheLimit)
	}
	p.hqHashes[hash128] = hash320
}

func (p *Provider) lookupHQ(hash128 string) (string, bool) {
	p.hqMu.RLock()
	defer p.hqMu.RUnlock()
	v, ok := p.hqHashes[hash128]
	return v, ok && v != ""
}

func (p *Provider) playInfo(ctx context.Context, hash string) (playInfo, error) {
	if hash == "" {
		return playInfo{}, fmt.Errorf("酷狗曲目缺少 hash")
	}
	u := fmt.Sprintf("%s/app/i/getSongInfo.php?cmd=playInfo&hash=%s", p.playBase, url.QueryEscape(hash))
	if token, userID := p.Token(), p.UserID(); token != "" {
		u += "&token=" + url.QueryEscape(token)
		if userID != "" {
			u += "&userid=" + url.QueryEscape(userID)
		}
	}
	var info playInfo
	if err := p.getJSON(ctx, u, &info); err != nil {
		return playInfo{}, err
	}
	if info.ErrCode != 0 {
		return playInfo{}, fmt.Errorf("酷狗取址失败 errcode=%d %s", info.ErrCode, info.Error)
	}
	return info, nil
}

func (p *Provider) getJSON(ctx context.Context, rawURL string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		return fmt.Errorf("请求酷狗失败: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if err != nil {
		return fmt.Errorf("读取酷狗响应失败: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("酷狗 HTTP %d", resp.StatusCode)
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("解析酷狗响应失败: %w", err)
	}
	return nil
}

func (p *Provider) coverURL(albumID string) string {
	albumID = strings.TrimSpace(albumID)
	if albumID == "" || albumID == "0" {
		return ""
	}
	return p.coverBase + albumID + ".jpg"
}

// seconds 把可能带小数的秒数转成 int。
func seconds(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if f, err := strconv.ParseFloat(raw, 64); err == nil {
		return int(f)
	}
	return 0
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
