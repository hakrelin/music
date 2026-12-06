package kugou

import (
	"context"
	"fmt"
	"net/url"
	"strings"
)

// albumCover 通过 album_id 查真实封面。
//
// 酷狗对 `imge.kugou.com/stdmusic/480/{album_id}.jpg` 这种拼法返回的是通用唱片占位图，
// 真实封面在 album/info 返回的 imgurl 模板里（含日期目录），所以按需查一次并缓存。
func (p *Provider) albumCover(ctx context.Context, albumID string) string {
	albumID = strings.TrimSpace(albumID)
	if albumID == "" || albumID == "0" {
		return ""
	}
	p.coverMu.RLock()
	if u, ok := p.covers[albumID]; ok {
		p.coverMu.RUnlock()
		return u
	}
	p.coverMu.RUnlock()

	u := fmt.Sprintf("%s/api/v3/album/info?albumid=%s", p.mobileBase, url.QueryEscape(albumID))
	var resp struct {
		Status int `json:"status"`
		Data   struct {
			ImgURL string `json:"imgurl"`
		} `json:"data"`
	}
	cover := ""
	if err := p.getJSON(ctx, u, &resp); err == nil {
		cover = p.coverFromTemplate(resp.Data.ImgURL)
	}

	p.coverMu.Lock()
	if p.covers == nil {
		p.covers = make(map[string]string)
	}
	if len(p.covers) > coverCacheLimit {
		p.covers = make(map[string]string)
	}
	p.covers[albumID] = cover
	p.coverMu.Unlock()
	return cover
}

// coverCacheLimit 限制 album_id → 封面地址缓存条数。
const coverCacheLimit = 2000
