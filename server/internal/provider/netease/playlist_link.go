package netease

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/hakrelin/music/server/internal/provider/sharelink"
)

var (
	playlistPath    = regexp.MustCompile(`^/(?:m/)?playlist(?:/([0-9]+))?/?$`)
	shortPath       = regexp.MustCompile(`^/[a-zA-Z0-9_-]{1,80}/?$`)
	invalidPlaylist = errors.New("请粘贴网易云歌单链接或纯数字歌单 ID")
)

func (p *Provider) resolvePlaylistID(ctx context.Context, raw string) (int64, error) {
	s := sharelink.Extract(raw)
	if id, err := strconv.ParseInt(s, 10, 64); err == nil && id > 0 {
		return id, nil
	}
	u, err := url.Parse(s)
	if err != nil {
		return 0, invalidPlaylist
	}
	for hop := 0; hop <= 3; hop++ {
		if u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return 0, invalidPlaylist
		}
		switch strings.ToLower(u.Host) {
		case "163cn.tv":
			if !shortPath.MatchString(u.Path) || hop == 3 {
				return 0, invalidPlaylist
			}
			u.Scheme = "https"
			u, err = sharelink.Next(ctx, p.client, u, "Mozilla/5.0")
			if err != nil {
				return 0, errors.New("网易云分享短链无法打开，请重新复制歌单链接或输入歌单 ID")
			}
		case "music.163.com", "y.music.163.com", "m.music.163.com":
			if strings.HasPrefix(u.Fragment, "/") {
				u, err = url.Parse(u.Fragment)
				if err != nil {
					return 0, invalidPlaylist
				}
			}
			m := playlistPath.FindStringSubmatch(u.Path)
			if m == nil {
				return 0, invalidPlaylist
			}
			value := m[1]
			if value == "" {
				value = u.Query().Get("id")
			}
			id, err := strconv.ParseInt(value, 10, 64)
			if err != nil || id <= 0 {
				return 0, invalidPlaylist
			}
			return id, nil
		default:
			return 0, invalidPlaylist
		}
	}
	return 0, invalidPlaylist
}
