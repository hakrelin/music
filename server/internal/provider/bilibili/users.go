package bilibili

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/hakrelin/music/server/internal/model"
)

// SearchUsers 按昵称查找公开资料。保留 UID 供用户区分相似昵称。
func (p *Provider) SearchUsers(ctx context.Context, q string, page, size int) ([]model.User, int, error) {
	q = strings.TrimSpace(q)
	if q == "" {
		return nil, 0, errors.New("请输入 B 站用户昵称")
	}
	type account struct {
		MID  int64  `json:"mid"`
		Name string `json:"uname"`
		Face string `json:"upic"`
	}
	items, total, err := searchByType[account](ctx, p, "bili_user", q, max(1, page), min(30, max(1, size)))
	if err != nil {
		return nil, 0, errors.New("暂时无法搜索 B 站用户，请稍后重试或用收藏夹链接导入")
	}
	users := make([]model.User, 0, len(items))
	seen := make(map[int64]bool)
	for _, item := range items {
		nick := cleanBiliText(item.Name)
		if item.MID <= 0 || nick == "" || seen[item.MID] {
			continue
		}
		seen[item.MID] = true
		users = append(users, model.User{
			ID: strconv.FormatInt(item.MID, 10), Nick: nick, Avatar: forceHTTPS(item.Face),
		})
	}
	return users, max(total, len(users)), nil
}

// UserPlaylists 始终匿名查询，只列该用户创建的公开收藏夹，不包含订阅的合集。
func (p *Provider) UserPlaylists(ctx context.Context, uid string) ([]model.Playlist, error) {
	mid, err := strconv.ParseInt(uid, 10, 64)
	if err != nil || mid <= 0 || strconv.FormatInt(mid, 10) != uid {
		return nil, errors.New("B 站用户 UID 无效")
	}
	var resp struct {
		Code int `json:"code"`
		Data struct {
			List []struct {
				ID    int64  `json:"id"`
				MID   int64  `json:"mid"`
				Attr  int    `json:"attr"`
				Title string `json:"title"`
				Count int    `json:"media_count"`
			} `json:"list"`
		} `json:"data"`
	}
	endpoint := p.apiEndpoint("/x/v3/fav/folder/created/list-all") + "?up_mid=" + uid
	if err := p.getJSON(ctx, endpoint, "", &resp); err != nil || resp.Code != 0 {
		return nil, errors.New("暂时无法读取 B 站公开收藏夹，请稍后重试")
	}
	folders := make([]model.Playlist, 0, len(resp.Data.List))
	for _, f := range resp.Data.List {
		title := cleanBiliText(f.Title)
		if f.Attr&1 != 0 || f.MID != mid || f.ID <= 0 || title == "" {
			continue
		}
		folders = append(folders, model.Playlist{
			ID: "ml" + strconv.FormatInt(f.ID, 10), Name: title, Count: f.Count,
		})
	}
	return folders, nil
}
