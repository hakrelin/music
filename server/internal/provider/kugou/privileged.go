package kugou

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// 登录态专用取址（/v5/url）。
//
// 匿名接口（trackerdcdn v2 / getSongInfo）只放行免费曲目；
// 带登录态（token + userid + 设备 mid）时走 gateway 的 /v5/url：
//
//	GET https://gateway.kugou.com/v5/url
//	    ?album_id=0&area_code=1&hash=<hash>&ssa_flag=is_fromtrack&version=11430
//	    &page_id=151369488&quality=320&album_audio_id=0&behavior=play&pid=2&cmd=26
//	    &pidversion=3001&IsFreePart=0&ppage_id=463467626,350369493,788954147
//	    &cdnBackup=1&module=&clientver=11430&clienttime=<秒>
//	    &dfid=-&mid=<设备>&uuid=-&appid=1005&token=<token>&userid=<uid>
//	    &key=md5(hash + signSalt + appid + mid + userid)
//	    &signature=md5(SALT + 排序后的 k=v + SALT)
//
// 实测：付费/受限曲目（privilege=10）带 token 时能拿到完整 128k / 320k / flac；
// 不带 token 返回 `illegal key`。album_id 传 0 也能取到。
const (
	signKeySalt    = "57ae12eb6890223e355ccfcb74edf70d" // 标准版 signKey 盐
	privURLPath    = "/v5/url"
	privPageID     = "151369488"
	privPPageID    = "463467626,350369493,788954147"
	privURLVersion = "11430"
	// quality 支持 128 / 320 / flac / high / super 等，这里只用到前三档。
	defaultQuality = "320"
)

// 区分上游已回复但拒绝取址和请求失败，避免把临时网络故障报成会员失效。
var errNoPrivURL = errors.New("酷狗 /v5/url 没有返回地址")

type privURLResp struct {
	Status    int      `json:"status"`
	Error     string   `json:"error"`
	ErrorCode int      `json:"error_code"`
	ExtName   string   `json:"extName"`
	URL       []string `json:"url"`
	BackupURL []string `json:"backupUrl"`
}

// privilegedURL 用登录态取地址（quality：128/320/flac）。
func (p *Provider) privilegedURL(ctx context.Context, hash, quality string) (string, string, error) {
	token, userID := p.Token(), p.UserID()
	if token == "" {
		return "", "", fmt.Errorf("未登录酷狗")
	}
	hash = strings.ToLower(strings.TrimSpace(hash))
	if hash == "" {
		return "", "", fmt.Errorf("酷狗曲目缺少 hash")
	}
	if quality == "" {
		quality = defaultQuality
	}
	mid := p.MID()

	params := map[string]string{
		"album_id":        "0",
		"area_code":       "1",
		"hash":            hash,
		"ssa_flag":        "is_fromtrack",
		"version":         privURLVersion,
		"page_id":         privPageID,
		"quality":         quality,
		"album_audio_id":  "0",
		"behavior":        "play",
		"pid":             "2",
		"cmd":             "26",
		"pidversion":      "3001",
		"IsFreePart":      "0",
		"ppage_id":        privPPageID,
		"cdnBackup":       "1",
		"module":          "",
		"clientver":       privURLVersion,
		"clienttime":      strconv.FormatInt(time.Now().Unix(), 10),
		"dfid":            "-",
		"mid":             mid,
		"uuid":            "-",
		"appid":           "1005",
		"token":           token,
		"userid":          userID,
		"key":             privSignKey(hash, mid, userID),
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+privURLPath+"?"+q.Encode(), nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", deviceUA)
	req.Header.Set("x-router", "trackercdn.kugou.com")
	req.Header.Set("mid", mid)
	req.Header.Set("dfid", "-")
	req.Header.Set("Cookie", "token="+token+"; userid="+userID)

	client := p.client
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("请求酷狗 /v5/url 失败: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("酷狗 /v5/url HTTP %d", res.StatusCode)
	}

	var resp privURLResp
	if err := json.NewDecoder(res.Body).Decode(&resp); err != nil {
		return "", "", fmt.Errorf("解析酷狗 /v5/url 响应失败: %w", err)
	}
	for _, u := range append(resp.URL, resp.BackupURL...) {
		if strings.TrimSpace(u) != "" {
			ext := strings.TrimSpace(resp.ExtName)
			if ext == "" {
				ext = "mp3"
			}
			return normalizeCover(u), ext, nil
		}
	}
	msg := resp.Error
	if msg == "" {
		msg = fmt.Sprintf("status=%d error_code=%d", resp.Status, resp.ErrorCode)
	}
	return "", "", fmt.Errorf("%w（%s）", errNoPrivURL, msg)
}

// privSignKey 计算 /v5/url 的 key：md5(hash + 盐 + appid + mid + userid)。
func privSignKey(hash, mid, userID string) string {
	if userID == "" {
		userID = "0"
	}
	sum := md5.Sum([]byte(hash + signKeySalt + "1005" + mid + userID))
	return hex.EncodeToString(sum[:])
}

// normalizeQuality 归一化音质参数：只认 128 / 320 / flac，其他按 320。
func normalizeQuality(q string) string {
	switch strings.ToLower(strings.TrimSpace(q)) {
	case "128", "320", "flac":
		return strings.ToLower(strings.TrimSpace(q))
	default:
		return defaultQuality
	}
}

// qualityChain 返回尝试顺序：首选档位 → 320 → 128。
//
// 会员/音乐包对无损可能有额度限制，失败就顺序降档，避免整首放不出来。
func (p *Provider) qualityChain() []string {
	first := p.quality
	if first == "" {
		first = defaultQuality
	}
	chain := []string{first}
	for _, q := range []string{"320", "128"} {
		if q != first {
			chain = append(chain, q)
		}
	}
	return chain
}
