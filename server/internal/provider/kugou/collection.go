package kugou

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/hakrelin/music/server/internal/model"
)

// 酷狗「精选集 / 用户公开歌单」（global_collection_id = collection_3_…）。
//
// 走 gateway 的 pubsongs 接口，匿名可用（不需要登录）：
//
//	GET https://gateway.kugou.com/pubsongs/v2/get_other_list_file_nofilt
//	    ?global_collection_id=collection_3_591535521_253_0
//	    &area_code=1&begin_idx=0&plat=1&type=1&mode=1&personal_switch=1
//	    &extend_fields=abtags,hot_cmt,popularization&pagesize=300
//	    &dfid=-&mid=<设备>&uuid=-&appid=1005&clientver=20489&clienttime=<秒>
//	    &signature=md5(SALT + 排序后的 k=v + SALT)
//
// 注意：mobilecdn 的 /api/v3/plist/song 对这类歌单永远返回 Access Deny，
// 以前就是被它挡住的；pubsongs 这条才是能用的。
const (
	gatewaySalt     = "OIlwieks28dk2k092lksi2UIkp"
	collectionPath  = "/pubsongs/v2/get_other_list_file_nofilt"
	collectionPage  = 300 // 单页上限
	collectionPages = 20  // 最多取 20 页（6000 首），防止异常歌单打爆内存
)

type collectionSong struct {
	Name       string          `json:"name"`
	Hash       string          `json:"hash"`
	TimeLen    json.Number     `json:"timelen"` // 毫秒
	Cover      string          `json:"cover"`   // 含 {size} 模板
	AlbumID    flexID          `json:"album_id"`
	Privilege  int             `json:"privilege"`
	FeeType    int             `json:"feetype"`
	PayType    int             `json:"pay_type"`
	AlbumInfo  json.RawMessage `json:"albuminfo"`
	SingerInfo []singerInfo    `json:"singerinfo"`
}

type collectionResp struct {
	Status int `json:"status"`
	Data   struct {
		Count    int `json:"count"`
		ListInfo struct {
			Name         string `json:"name"`
			GlobalID     string `json:"global_collection_id"`
			CreateUserID flexID `json:"list_create_userid"`
			Pic          string `json:"create_user_pic"`
		} `json:"list_info"`
		Songs []collectionSong `json:"songs"`
	} `json:"data"`
}

// isCollectionID 判断是不是精选集标识。
func isCollectionID(id string) bool {
	return strings.Contains(strings.ToLower(id), "collection_")
}

// playlistCollection 取精选集详情与全部曲目。
func (p *Provider) playlistCollection(ctx context.Context, gid string) (model.Playlist, []model.Track, error) {
	var (
		tracks []model.Track
		name   string
		cover  string
		count  int
	)
	for page := 0; page < collectionPages; page++ {
		resp, err := p.collectionPage(ctx, gid, page*collectionPage)
		if err != nil {
			return model.Playlist{}, nil, err
		}
		if page == 0 {
			name = strings.TrimSpace(resp.Data.ListInfo.Name)
			count = resp.Data.Count
		}
		if len(resp.Data.Songs) == 0 {
			break
		}
		for _, s := range resp.Data.Songs {
			hash := strings.ToLower(strings.TrimSpace(s.Hash))
			if hash == "" {
				continue
			}
			artist := collectionArtist(s)
			track := model.Track{
				ID:       hash,
				Source:   sourceName,
				Name:     cleanSongName(s.Name, artist),
				Artist:   artist,
				Artists:  singerRefs(s.SingerInfo),
				AlbumID:  string(s.AlbumID),
				Album:    collectionAlbum(s),
				Duration: msToSeconds(s.TimeLen.String()),
				Cover:    p.coverFromTemplate(s.Cover),
				Fee:      feeOf(s.PayType, s.Privilege, 0),
			}
			if cover == "" && track.Cover != "" {
				cover = track.Cover
			}
			tracks = append(tracks, track)
		}
		if len(tracks) >= count {
			break
		}
	}
	if len(tracks) == 0 {
		return model.Playlist{}, nil, fmt.Errorf("这个酷狗精选集里没有可播放的曲目")
	}
	if name == "" {
		name = "酷狗精选集 " + gid
	}
	return model.Playlist{
		ID:    gid,
		Name:  name,
		Cover: cover,
		Count: len(tracks),
	}, tracks, nil
}

// collectionPage 取精选集的一页。
func (p *Provider) collectionPage(ctx context.Context, gid string, begin int) (collectionResp, error) {
	params := map[string]string{
		"global_collection_id": gid,
		"area_code":            "1",
		"begin_idx":            strconv.Itoa(begin),
		"plat":                 "1",
		"type":                 "1",
		"mode":                 "1",
		"personal_switch":      "1",
		"extend_fields":        "abtags,hot_cmt,popularization",
		"pagesize":             strconv.Itoa(collectionPage),
		"dfid":                 "-",
		"mid":                  p.MID(),
		"uuid":                 "-",
		"appid":                "1005",
		"clientver":            strconv.Itoa(clientVer),
		"clienttime":           strconv.FormatInt(time.Now().Unix(), 10),
	}
	params["signature"] = androidSign(params)

	q := url.Values{}
	for k, v := range params {
		q.Set(k, v)
	}
	base := p.gatewayBase
	if base == "" {
		base = defaultGatewayBase
	}
	u := base + collectionPath + "?" + q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return collectionResp{}, err
	}
	req.Header.Set("User-Agent", deviceUA)
	req.Header.Set("mid", params["mid"])
	req.Header.Set("dfid", params["dfid"])
	req.Header.Set("clienttime", params["clienttime"])

	client := p.client
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return collectionResp{}, fmt.Errorf("请求酷狗精选集失败: %w", err)
	}
	defer res.Body.Close()
	var resp collectionResp
	if err := json.NewDecoder(res.Body).Decode(&resp); err != nil {
		return collectionResp{}, fmt.Errorf("解析酷狗精选集响应失败: %w", err)
	}
	if resp.Status != 1 && len(resp.Data.Songs) == 0 {
		return collectionResp{}, fmt.Errorf("酷狗精选集没有返回曲目（status=%d）", resp.Status)
	}
	return resp, nil
}

// androidSign 计算酷狗 Android 版签名：md5(SALT + 排序后的 k=v + SALT)。
func androidSign(params map[string]string) string {
	return androidSignBody(params, nil)
}

func androidSignBody(params map[string]string, body []byte) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		if k == "signature" {
			continue
		}
		keys = append(keys, k)
	}
	sortStrings(keys)
	var b strings.Builder
	b.WriteString(gatewaySalt)
	for _, k := range keys {
		b.WriteString(k)
		b.WriteString("=")
		b.WriteString(params[k])
	}
	b.Write(body)
	b.WriteString(gatewaySalt)
	sum := md5.Sum([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// collectionArtist 把 singerinfo 里的歌手名连起来。
func collectionArtist(s collectionSong) string {
	names := make([]string, 0, len(s.SingerInfo))
	for _, sg := range s.SingerInfo {
		if n := strings.TrimSpace(sg.Name); n != "" {
			names = append(names, n)
		}
	}
	if len(names) > 0 {
		return strings.Join(names, "、")
	}
	// 没有 singerinfo 时退回「歌手 - 歌名」拆分
	artist, _ := splitFileName(s.Name)
	return artist
}

// collectionAlbum 取专辑名。
func collectionAlbum(s collectionSong) string {
	if len(s.AlbumInfo) == 0 {
		return ""
	}
	var alb struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(s.AlbumInfo, &alb); err != nil {
		return ""
	}
	return strings.TrimSpace(alb.Name)
}

// cleanSongName 去掉酷狗「歌手 - 歌名」里的歌手前缀。
func cleanSongName(name, artist string) string {
	name = strings.TrimSpace(name)
	artist = strings.TrimSpace(artist)
	if artist != "" && strings.HasPrefix(name, artist+" - ") {
		return strings.TrimSpace(strings.TrimPrefix(name, artist+" - "))
	}
	if _, song := splitFileName(name); song != "" {
		return song
	}
	return name
}

// msToSeconds 毫秒转秒。
func msToSeconds(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if f, err := strconv.ParseFloat(raw, 64); err == nil {
		return int(f / 1000)
	}
	return 0
}
