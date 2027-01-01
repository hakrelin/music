package bilibili

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/hakrelin/music/server/internal/model"
	"github.com/hakrelin/music/server/internal/provider/sharelink"
)

const favoritePageSize = 20

var (
	favoriteID      = regexp.MustCompile(`(?i)^(?:ml)?([0-9]{1,19})$`)
	favoritePath    = regexp.MustCompile(`(?i)^/(?:list|medialist/(?:play|detail))/ml([0-9]{1,19})(?:/|$)`)
	shortBiliPath   = regexp.MustCompile(`^/[a-zA-Z0-9_-]{1,80}/?$`)
	invalidFavorite = errors.New("请复制 B 站公开收藏夹的分享链接，或输入收藏夹 ID（不是用户 UID）")
)

func parseFavoriteID(raw string) (int64, error) {
	match := favoriteID.FindStringSubmatch(raw)
	if match == nil {
		return 0, invalidFavorite
	}
	id, err := strconv.ParseInt(match[1], 10, 64)
	if err != nil || id <= 0 {
		return 0, invalidFavorite
	}
	return id, nil
}

// 与普通视频分享共用入口。只有 b23.tv 短链需要联网，每一跳单独验证，
// 最终链接只在本地取 ID，绝不向分享地址发送登录 Cookie。
func (p *Provider) playlistRef(ctx context.Context, raw string) (string, int64, error) {
	s := sharelink.Extract(raw)
	if favoriteID.MatchString(s) {
		id, err := parseFavoriteID(s)
		return "", id, err
	}
	if !strings.Contains(s, "://") {
		return s, 0, nil
	}
	u, err := url.Parse(s)
	for hop := 0; err == nil && hop <= 3; hop++ {
		if u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
			break
		}
		host := strings.ToLower(u.Host)
		if host == "b23.tv" {
			if !shortBiliPath.MatchString(u.Path) || hop == 3 {
				break
			}
			u.Scheme = "https"
			u, err = sharelink.Next(ctx, p.httpClient(), u, biliUA)
			if err != nil {
				return "", 0, errors.New("B 站短链无法打开，请复制收藏夹网页地址或输入收藏夹 ID")
			}
			continue
		}
		if host != "bilibili.com" && !strings.HasSuffix(host, ".bilibili.com") {
			break
		}
		path := strings.TrimSuffix(u.Path, "/")
		if m := favoritePath.FindStringSubmatch(path); m != nil {
			id, err := parseFavoriteID(m[1])
			return "", id, err
		}
		if strings.HasSuffix(path, "/favlist") || strings.HasSuffix(path, "/medialist/detail") {
			q := u.Query()
			if q.Get("ftype") == "season" {
				return "", 0, errors.New("这是 UP 主合集，请改用公开收藏夹链接")
			}
			id, err := parseFavoriteID(q.Get("fid"))
			return "", id, err
		}
		return u.String(), 0, nil
	}
	return "", 0, invalidFavorite
}

type favoriteList struct {
	Info struct {
		ID    int64  `json:"id"`
		Title string `json:"title"`
		Cover string `json:"cover"`
		Count int    `json:"media_count"`
		Upper struct {
			Name string `json:"name"`
		} `json:"upper"`
	} `json:"info"`
	Medias []struct {
		Type     int    `json:"type"`
		Attr     int    `json:"attr"`
		BVID     string `json:"bvid"`
		LegacyBV string `json:"bv_id"`
		Title    string `json:"title"`
		Cover    string `json:"cover"`
		Duration int    `json:"duration"`
		Pages    int    `json:"page"`
		Upper    struct {
			MID  int64  `json:"mid"`
			Name string `json:"name"`
		} `json:"upper"`
	} `json:"medias"`
}

// 收藏夹已带有标题、封面和 UP 主，仅按需请求公开分 P 信息，不使用站点账号。
func (p *Provider) favoriteParts(ctx context.Context, bv string) (model.Playlist, []model.Track, error) {
	id, _, err := parseTrackID(bv)
	if err != nil || len(bv) != 12 || id != bv {
		return model.Playlist{}, nil, errors.New("分 P 视频编号无效")
	}
	var resp struct {
		Code int `json:"code"`
		Data []struct {
			Page     int    `json:"page"`
			Part     string `json:"part"`
			Duration int    `json:"duration"`
		} `json:"data"`
	}
	if err := p.getJSON(ctx, p.apiEndpoint("/x/player/pagelist")+"?bvid="+url.QueryEscape(id), "", &resp); err != nil || resp.Code != 0 {
		return model.Playlist{}, nil, errors.New("暂时无法读取 B 站分 P，请稍后重试")
	}
	tracks := make([]model.Track, 0, len(resp.Data))
	for _, pg := range resp.Data {
		if pg.Page < 1 {
			continue
		}
		title := cleanBiliText(pg.Part)
		tracks = append(tracks, model.Track{
			ID: videoPartID(id, pg.Page), Source: sourceName, Name: title,
			PartTitle: title, PartNumber: pg.Page, Duration: pg.Duration,
		})
	}
	if len(tracks) == 0 {
		return model.Playlist{}, nil, errors.New("未找到分 P，请刷新收藏夹后重试")
	}
	return model.Playlist{ID: "parts:" + id, Count: len(tracks)}, tracks, nil
}

// PlaylistPage 每次只读一页元数据。视频仍由现有点歌流程检查权限并解析播放地址。
func (p *Provider) PlaylistPage(ctx context.Context, raw string, page int) (model.Playlist, []model.Track, error) {
	if page < 1 || page > 10000 {
		return model.Playlist{}, nil, errors.New("收藏夹页码无效")
	}
	if bv, ok := strings.CutPrefix(raw, "parts:"); ok {
		return p.favoriteParts(ctx, bv)
	}
	video, id, err := p.playlistRef(ctx, raw)
	if err != nil {
		return model.Playlist{}, nil, err
	}
	if id == 0 {
		return p.videoPlaylist(ctx, video)
	}
	q := url.Values{
		"media_id": {strconv.FormatInt(id, 10)}, "pn": {strconv.Itoa(page)}, "ps": {strconv.Itoa(favoritePageSize)},
		"order": {"mtime"}, "platform": {"web"},
	}
	var resp struct {
		Code int           `json:"code"`
		Data *favoriteList `json:"data"`
	}
	// 只展示公开收藏夹，不以站点账号身份读取私密收藏。
	if err := p.getJSON(ctx, p.apiEndpoint("/x/v3/fav/resource/list")+"?"+q.Encode(), "", &resp); err != nil {
		return model.Playlist{}, nil, errors.New("暂时无法读取 B 站收藏夹，请稍后重试")
	}
	switch resp.Code {
	case 0:
	case -403, -404, -101, 11010, 11201:
		return model.Playlist{}, nil, errors.New("B 站收藏夹不存在或未公开，请检查链接和公开设置")
	default:
		return model.Playlist{}, nil, fmt.Errorf("B 站暂时无法读取收藏夹，请稍后重试（%d）", resp.Code)
	}
	data := resp.Data
	if data == nil || data.Info.ID != id {
		return model.Playlist{}, nil, errors.New("未找到公开收藏夹，请检查收藏夹 ID")
	}
	if data.Info.Count == 0 && len(data.Medias) == 0 {
		return model.Playlist{}, nil, errors.New("这个 B 站收藏夹是空的")
	}
	if (page-1)*favoritePageSize >= data.Info.Count {
		return model.Playlist{}, nil, errors.New("收藏夹内容已变化，请重新打开收藏夹")
	}
	pl := model.Playlist{
		ID: "ml" + strconv.FormatInt(id, 10), Name: cleanBiliText(data.Info.Title), Creator: cleanBiliText(data.Info.Upper.Name),
		Cover: forceHTTPS(data.Info.Cover), Count: data.Info.Count, PageSize: favoritePageSize,
	}
	tracks := make([]model.Track, 0, len(data.Medias))
	seen := make(map[string]bool)
	for _, item := range data.Medias {
		bv := strings.TrimSpace(item.BVID)
		if bv == "" {
			bv = strings.TrimSpace(item.LegacyBV)
		}
		title := cleanBiliText(item.Title)
		if item.Type != 2 || item.Attr&1 != 0 || title == "" || title == "已失效视频" || title == "视频已失效" {
			continue
		}
		id, _, err := parseTrackID(bv)
		if err != nil || len(bv) != 12 || seen[id] {
			continue
		}
		seen[id] = true
		track := model.Track{
			ID: id, Source: sourceName, Name: title, Artist: cleanBiliText(item.Upper.Name),
			Artists: uploader(item.Upper.MID, item.Upper.Name), AlbumID: pl.ID,
			Album: pl.Name, Cover: forceHTTPS(item.Cover), Duration: item.Duration,
		}
		// 多 P 视频的收藏夹条目时长为所有分 P 之和，由点歌时的详情补齐第一 P 的时长。
		if item.Pages > 1 {
			track.Duration = 0
			track.PartCount = item.Pages
		}
		tracks = append(tracks, track)
	}
	pl.Skipped = len(data.Medias) - len(tracks)
	return pl, tracks, nil
}
