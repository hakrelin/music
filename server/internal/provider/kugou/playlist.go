package kugou

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/hakrelin/music/server/internal/model"
	"github.com/hakrelin/music/server/internal/provider/sharelink"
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

var (
	trailingDigits = regexp.MustCompile(`(\d{3,})`)
	// collectionPattern 匹配精选集标识（collection_3_591535521_253_0）。
	// 必须带上数字段，否则会把 query 参数名 global_collection_id 也匹配进来。
	collectionPattern = regexp.MustCompile(`collection_\d+(?:_\d+)+`)
	// specialIDPatterns 从歌单链接里抠 specialid 的几种写法。
	specialIDPatterns = []*regexp.Regexp{
		regexp.MustCompile(`/special/single/(\d{3,})`),
		regexp.MustCompile(`/plist/list/(\d{3,})`),
		regexp.MustCompile(`[?&]specialid=(\d{3,})`),
	}
)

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
			GID         string `json:"gid"` // 精选集标识（collection_3_…）
		} `json:"info"`
	} `json:"data"`
}

// specialSongResp 是歌单详情的响应。
type specialSongResp struct {
	Status int `json:"status"`
	Data   struct {
		Total int `json:"total"`
		Info  []struct {
			FileName  string      `json:"filename"`
			Hash      string      `json:"hash"`
			Duration  json.Number `json:"duration"`
			AlbumID   flexID      `json:"album_id"`
			AlbumName string      `json:"album_name"`
		} `json:"info"`
	} `json:"data"`
}

// SearchPlaylists 关键词搜歌单。
//
// 酷狗搜索结果里有两类：
//   - 普通歌单：specialid > 0
//   - 精选集/用户歌单：specialid = 0，真实标识在 gid（collection_3_…）
//
// 两类都能取曲目（精选集走 gateway pubsongs），所以都用 gid/specialid 作为 ID 返回。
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
	u := fmt.Sprintf("%s%s?keyword=%s&page=%d&pagesize=%d&version=%s",
		p.mobileBase, specialSearchPath, url.QueryEscape(q), page, size, specialVersion)
	var resp specialSearchResp
	if err := p.getJSON(ctx, u, &resp); err != nil {
		return nil, 0, err
	}
	out := make([]model.Playlist, 0, len(resp.Data.Info))
	for _, it := range resp.Data.Info {
		id := strings.TrimSpace(string(it.SpecialID))
		if id == "" || id == "0" {
			// 精选集：用 gid 作为 ID
			id = strings.TrimSpace(it.GID)
			if id == "" {
				continue
			}
		}
		out = append(out, model.Playlist{
			ID:      id,
			Name:    strings.TrimSpace(it.SpecialName),
			Cover:   p.coverFromTemplate(strings.TrimSpace(it.ImgURL)),
			Creator: strings.TrimSpace(it.Nickname),
			Count:   seconds(string(it.SongCount)),
		})
	}
	return out, resp.Data.Total, nil
}

// Playlist 取歌单详情。id 支持以下输入：
//
//	8525700                                      普通歌单 ID
//	https://www.kugou.com/yy/special/single/8525700.html
//	https://t1.kugou.com/xxxx                     分享短链（会跟 302 跳转解析）
//	https://m.kugou.com/plist/list/collection_…  精选集
//	https://www.kugou.com/songlist/gcid_…/       网页分享歌单
func (p *Provider) Playlist(ctx context.Context, id string) (model.Playlist, []model.Track, error) {
	raw := strings.TrimSpace(id)
	// 先解析输入（短链会跟 302），结果可能是 specialid 或 collection gid
	resolved, err := p.resolvePlaylistID(ctx, raw)
	if err != nil {
		return model.Playlist{}, nil, err
	}
	// 精选集（collection_3_…）：走 gateway pubsongs，匿名也能取全
	if isCollectionID(resolved) {
		return p.playlistCollection(ctx, resolved)
	}
	specialID := resolved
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
				AlbumID:  string(it.AlbumID),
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

// 网页版 gcid 将 collection 的四段数字分别写成 35 进制，
// 以 z 分隔，结尾另有两个字符，不属于最后一段数字。
var webCollection = regexp.MustCompile(`^gcid_([0-9a-y]+z[0-9a-y]+z[0-9a-y]+z[0-9a-y]+)[0-9a-f]{2}$`)

func webCollectionID(id string) (string, error) {
	match := webCollection.FindStringSubmatch(id)
	if match == nil {
		return "", fmt.Errorf("酷狗歌单链接不完整，请重新复制")
	}
	parts := strings.Split(match[1], "z")
	for i, part := range parts {
		n, err := strconv.ParseUint(part, 35, 64)
		if err != nil {
			return "", fmt.Errorf("酷狗歌单 ID 不合法")
		}
		parts[i] = strconv.FormatUint(n, 10)
	}
	return "collection_" + strings.Join(parts, "_"), nil
}

func (p *Provider) resolvePlaylistID(ctx context.Context, raw string) (string, error) {
	raw = sharelink.Extract(raw)
	if strings.HasPrefix(raw, "gcid_") {
		return webCollectionID(raw)
	}
	if !strings.Contains(raw, "://") {
		if gid := collectionGID(raw); gid != "" && gid == raw {
			return gid, nil
		}
		if id := parseSpecialID(raw); id != "" && id == raw {
			return id, nil
		}
		return "", fmt.Errorf("请粘贴酷狗歌单链接或歌单 ID")
	}
	u, err := url.Parse(raw)
	for hop := 0; err == nil && hop <= 3; hop++ {
		if u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
			break
		}
		host := strings.ToLower(u.Host)
		if host != "kugou.com" && !strings.HasSuffix(host, ".kugou.com") {
			break
		}
		path := strings.TrimSuffix(u.Path, "/")
		if strings.HasPrefix(path, "/songlist/gcid_") {
			return webCollectionID(strings.TrimPrefix(path, "/songlist/"))
		}
		if gid := u.Query().Get("global_collection_id"); strings.HasPrefix(gid, "gcid_") {
			return webCollectionID(gid)
		}
		if gid := collectionGID(u.String()); gid != "" {
			return gid, nil
		}
		if id := specialIDFromURL(u.String()); id != "" {
			return id, nil
		}
		if hop == 3 {
			break
		}
		u, err = sharelink.Next(ctx, p.client, u, deviceUA)
	}
	return "", fmt.Errorf("这个酷狗链接里没找到歌单 ID，请重新复制歌单分享链接")
}

// collectionGID 从链接或 ID 里抽出 collection_… 标识。
func collectionGID(raw string) string {
	if m := collectionPattern.FindString(raw); m != "" {
		return m
	}
	return ""
}

// specialIDFromURL 从歌单链接里解析 specialid。
func specialIDFromURL(link string) string {
	for _, re := range specialIDPatterns {
		if m := re.FindStringSubmatch(link); m != nil {
			return m[1]
		}
	}
	return ""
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
