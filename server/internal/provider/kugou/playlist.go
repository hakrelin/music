package kugou

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/hakrelin/music/server/internal/model"
)

// 歌单支持：搜歌单 + 按 specialid 取详情。
//
// 酷狗的「歌单」叫 special，接口都在 mobilecdn 上、匿名可用：
//
//	搜歌单  GET /api/v3/search/special?keyword=&page=&pagesize=&version=9108
//	详情    GET /api/v3/special/song?specialid=&page=&pagesize=&version=9108
//
// 详情里的条目只有 `filename`（"歌手 - 歌名"）、`hash`、`duration`、`album_id`，
// 没有拆分好的歌名/歌手，也没有单曲封面，所以这里自己拆名字，封面留空
// （播放时 Resolve 会从 playInfo 补 album_img）。
const (
	specialSearchPath = "/api/v3/search/special"
	specialSongPath   = "/api/v3/special/song"
	specialVersion    = "9108"
	// specialPageSize 是歌单详情一次最多取多少首（酷狗上限 300）。
	specialPageSize = 300
)

var trailingDigits = regexp.MustCompile(`(\d{3,})`)

// specialSearchResp 是搜歌单的响应。
type specialSearchResp struct {
	Status int `json:"status"`
	Data   struct {
		Total int `json:"total"`
		Info  []struct {
			SpecialID   flexID `json:"specialid"`
			SpecialName string `json:"specialname"`
			PlayCount   flexID `json:"playcount"`
			Nickname    string `json:"nickname"`
			ImgURL      string `json:"imgurl"`
			SongCount   flexID `json:"songcount"`
		} `json:"info"`
	} `json:"data"`
}

// specialSongResp 是歌单详情的响应。
type specialSongResp struct {
	Status int `json:"status"`
	Data   struct {
		Total int `json:"total"`
		Info  []struct {
			FileName string      `json:"filename"`
			Hash     string      `json:"hash"`
			Duration json.Number `json:"duration"`
			AlbumID  flexID      `json:"album_id"`
			AlbumName string     `json:"album_name"`
		} `json:"info"`
	} `json:"data"`
}

// SearchPlaylists 关键词搜歌单。
//
// 注意：酷狗搜索结果里混着「精选集」(collection)，它们的 specialid 是 0，
// 真正标识在 gid（collection_3_xxx）里，而且匿名接口拿不到曲目
// （/api/v3/plist/song 返回 Access Deny）。所以这里把它们过滤掉，
// 多要一些条目保证返回数量。
func (p *Provider) SearchPlaylists(ctx context.Context, q string, page, size int) ([]model.Playlist, int, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, 0, fmt.Errorf("歌单搜索词为空")
	}
	if page <= 0 {
		page = 1
	}
	if size <= 0 || size > 50 {
		size = 20
	}
	// 过滤精选集后仍要凑够 size 条，所以放大抓取量（酷狗单页上限 50）。
	fetchSize := size * 3
	if fetchSize > 50 {
		fetchSize = 50
	}
	u := fmt.Sprintf("%s%s?keyword=%s&page=%d&pagesize=%d&version=%s",
		p.mobileBase, specialSearchPath, url.QueryEscape(q), page, fetchSize, specialVersion)
	var resp specialSearchResp
	if err := p.getJSON(ctx, u, &resp); err != nil {
		return nil, 0, err
	}
	out := make([]model.Playlist, 0, len(resp.Data.Info))
	skipped := 0
	for _, it := range resp.Data.Info {
		id := strings.TrimSpace(string(it.SpecialID))
		if id == "" || id == "0" {
			skipped++
			continue
		}
		out = append(out, model.Playlist{
			ID:      id,
			Name:    strings.TrimSpace(it.SpecialName),
			Cover:   p.coverFromTemplate(strings.TrimSpace(it.ImgURL)),
			Creator: strings.TrimSpace(it.Nickname),
			Count:   seconds(string(it.SongCount)),
		})
		if len(out) >= size {
			break
		}
	}
	total := resp.Data.Total - skipped
	if total < len(out) {
		total = len(out)
	}
	return out, total, nil
}

// Playlist 取歌单详情。id 支持四种输入：
//
//	8525700                                      普通歌单 ID
//	https://www.kugou.com/yy/special/single/8525700.html
//	https://t1.kugou.com/xxxx                     分享短链（会跟 302 跳转解析）
//	https://m.kugou.com/plist/list/collection_…  精选集 → 明确提示不支持
func (p *Provider) Playlist(ctx context.Context, id string) (model.Playlist, []model.Track, error) {
	specialID, err := p.resolvePlaylistID(ctx, strings.TrimSpace(id))
	if err != nil {
		return model.Playlist{}, nil, err
	}
	var tracks []model.Track
	page := 1
	total := 0
	for {
		u := fmt.Sprintf("%s%s?specialid=%s&page=%d&pagesize=%d&version=%s",
			p.mobileBase, specialSongPath, url.QueryEscape(specialID), page, specialPageSize, specialVersion)
		var resp specialSongResp
		if err := p.getJSON(ctx, u, &resp); err != nil {
			return model.Playlist{}, nil, err
		}
		if page == 1 {
			total = resp.Data.Total
		}
		if len(resp.Data.Info) == 0 {
			break
		}
		for _, it := range resp.Data.Info {
			hash := strings.ToLower(strings.TrimSpace(it.Hash))
			if hash == "" {
				continue
			}
			artist, name := splitFileName(it.FileName)
			tracks = append(tracks, model.Track{
				ID:       hash,
				Source:   sourceName,
				Name:     name,
				Artist:   artist,
				Album:    strings.TrimSpace(it.AlbumName),
				Duration: seconds(it.Duration.String()),
			})
		}
		if len(tracks) >= total || page >= 20 {
			break
		}
		page++
	}
	if len(tracks) == 0 {
		return model.Playlist{}, nil, fmt.Errorf("酷狗歌单里没有可播放的曲目")
	}
	return model.Playlist{
		ID:    specialID,
		Name:  "酷狗歌单 " + specialID,
		Count: len(tracks),
	}, tracks, nil
}

// parseSpecialID 从「纯数字 ID」或「歌单链接」里取出 specialid。
func parseSpecialID(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if m := trailingDigits.FindStringSubmatch(raw); m != nil {
		return m[1]
	}
	return ""
}

// resolvePlaylistID 把各种输入统一成 specialid。
//
// 分享短链（t1.kugou.com/xxx）会 302 到 m.kugou.com/share/zlist.html?…，
// 里面可能是普通歌单，也可能是精选集（global_collection_id=collection_3_…）；
// 后者匿名接口取不到曲目，直接给出可操作的提示。
func (p *Provider) resolvePlaylistID(ctx context.Context, raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("酷狗歌单 ID 为空")
	}
	if strings.Contains(raw, "collection_") {
		return "", errCollectionPlaylist
	}
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		// 纯数字 / 直接贴的链接片段
		id := parseSpecialID(raw)
		if id == "" || id == "0" {
			return "", fmt.Errorf("酷狗歌单 ID 不合法：%s", raw)
		}
		return id, nil
	}

	// 跟着 302 走，最多 3 跳；只看 Location，不下载页面。
	link := raw
	for hop := 0; hop < 3; hop++ {
		next, collection, id, err := p.followOnce(ctx, link)
		if err != nil {
			return "", fmt.Errorf("解析酷狗分享链接失败：%w", err)
		}
		if collection {
			return "", errCollectionPlaylist
		}
		if id != "" {
			return id, nil
		}
		if next == "" || next == link {
			break
		}
		link = next
	}
	return "", fmt.Errorf("这个酷狗链接里没找到歌单 ID，请用「www.kugou.com/yy/special/single/<ID>.html」这种歌单链接")
}

// errCollectionPlaylist 是精选集的统一提示文案。
var errCollectionPlaylist = fmt.Errorf("这是酷狗精选集/用户歌单（collection），匿名接口取不到曲目，请换一个普通歌单")

// followOnce 发一次不跟随跳转的请求，返回下一跳地址、是否精选集、解析出的 specialid。
func (p *Provider) followOnce(ctx context.Context, link string) (next string, collection bool, id string, err error) {
	req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, link, nil)
	if rerr != nil {
		return "", false, "", rerr
	}
	req.Header.Set("User-Agent", deviceUA)
	req.Header.Set("Referer", "https://m.kugou.com/")
	client := *p.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, derr := client.Do(req)
	if derr != nil {
		return "", false, "", derr
	}
	defer resp.Body.Close()

	// 先看这一跳的 URL 本身能否解析出 ID
	if cid, isCol := parseURLForID(link); isCol {
		return "", true, "", nil
	} else if cid != "" {
		return "", false, cid, nil
	}

	loc := resp.Header.Get("Location")
	if loc == "" {
		return "", false, "", nil
	}
	if cid, isCol := parseURLForID(loc); isCol {
		return "", true, "", nil
	} else if cid != "" {
		return "", false, cid, nil
	}
	return loc, false, "", nil
}

// parseURLForID 从链接里解析 specialid（或识别出精选集）。
func parseURLForID(link string) (id string, collection bool) {
	if strings.Contains(link, "collection_") || strings.Contains(link, "global_collection_id=") {
		return "", true
	}
	// /special/single/8525700.html
	if m := regexp.MustCompile(`/special/single/(\d{3,})`).FindStringSubmatch(link); m != nil {
		return m[1], false
	}
	// /plist/list/8525700
	if m := regexp.MustCompile(`/plist/list/(\d{3,})`).FindStringSubmatch(link); m != nil {
		return m[1], false
	}
	if m := regexp.MustCompile(`[?&]specialid=(\d{3,})`).FindStringSubmatch(link); m != nil {
		return m[1], false
	}
	return "", false
}

// splitFileName 把酷狗的 "歌手 - 歌名" 拆成两段；没有分隔符就整体当歌名。
func splitFileName(raw string) (artist, name string) {
	raw = strings.TrimSpace(raw)
	for _, sep := range []string{" - ", " – ", "-"} {
		if i := strings.Index(raw, sep); i > 0 {
			artist = strings.TrimSpace(raw[:i])
			name = strings.TrimSpace(raw[i+len(sep):])
			if artist != "" && name != "" {
				return artist, name
			}
		}
	}
	return "", raw
}
