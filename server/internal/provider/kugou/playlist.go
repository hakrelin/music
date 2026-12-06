package kugou

import (
	"context"
	"encoding/json"
	"fmt"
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
		if id == "" {
			continue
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

// Playlist 取歌单详情。id 可以是纯数字 specialid，也可以直接贴歌单链接。
func (p *Provider) Playlist(ctx context.Context, id string) (model.Playlist, []model.Track, error) {
	specialID := parseSpecialID(id)
	if specialID == "" {
		return model.Playlist{}, nil, fmt.Errorf("酷狗歌单 ID 不合法：%s", id)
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
