package kugou

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type Profile struct {
	Nickname string
	Avatar   string
	updated  time.Time
}

// 仅使用酷狗图片域名，避免浏览器加载外部资源或在 HTTPS 页面上拦截 HTTP 头像。
func avatarURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || u.Port() != "" || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "") {
		return ""
	}
	switch strings.ToLower(u.Hostname()) {
	case "imge.kugou.com", "imgessl.kugou.com", "img.kugou.com":
		u.Scheme = "https"
		u.Path = strings.ReplaceAll(u.Path, "{size}", "165")
		return u.String()
	}
	return ""
}

func (p *Provider) rememberProfile(token, uid string, profile Profile) Profile {
	p.hqMu.Lock()
	defer p.hqMu.Unlock()
	if uid != p.userID || token != p.token {
		return Profile{}
	}
	if profile.Nickname != "" {
		p.profile.Nickname = profile.Nickname
	}
	if profile.Avatar != "" {
		p.profile.Avatar = profile.Avatar
	}
	if !profile.updated.IsZero() {
		p.profile.updated = profile.updated
	}
	return p.profile
}

// AccountProfile 使用已保存的会话恢复昵称和头像。上游暂时不可用时保留同一会话的资料。
func (p *Provider) AccountProfile(ctx context.Context, uid string, refresh bool) Profile {
	p.hqMu.RLock()
	token, current, mid, cached := p.token, p.userID, p.mid, p.profile
	p.hqMu.RUnlock()
	if token == "" || uid == "" || uid != current {
		return Profile{}
	}
	if !refresh && time.Since(cached.updated) < 10*time.Minute {
		return cached
	}
	if mid == "" {
		mid = p.MID()
	}
	var resp struct {
		Status int `json:"status"`
		Code   int `json:"error_code"`
		Data   struct {
			UID       flexID `json:"userid"`
			Nickname  string `json:"nickname"`
			KNickname string `json:"k_nickname"`
			Pic       string `json:"pic"`
			KPic      string `json:"k_pic"`
		} `json:"data"`
	}
	var profile Profile
	if json.Unmarshal(p.profileData(ctx, token, uid, mid), &resp) == nil && resp.Status == 1 && resp.Code == 0 {
		d := resp.Data
		if d.UID == "" || string(d.UID) == uid {
			profile.Nickname = firstNonEmpty(d.Nickname, d.KNickname)
			profile.Avatar = firstNonEmpty(avatarURL(d.Pic), avatarURL(d.KPic))
			if profile.Nickname != "" && profile.Avatar != "" {
				profile.updated = time.Now()
			}
		}
	}
	return p.rememberProfile(token, uid, profile)
}

// 酷狗标准版用户中心的公开密钥，仅用于 get_my_info 请求。
const profilePublicKey = "MIGfMA0GCSqGSIb3DQEBAQUAA4GNADCBiQKBgQDIAG7QOELSYoIJvTFJhMpe1s/gbjDJX51HBNnEl5HXqTW6lQ7LC8jr9fWZTwusknp+sVGzwd40MwP6U5yDE27M/X1+UR4tvOGOqp94TJtQ1EPnWGWXngpeIW5GxoQGao1rmYWAu6oi1z9XkChrsUdC6DJE5E221wf/4WLFxwAtRQIDAQAB"

func profileBody(token, uid, timestamp string) []byte {
	id, err := strconv.ParseInt(uid, 10, 64)
	if err != nil || id <= 0 {
		return nil
	}
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return nil
	}
	der, err := base64.StdEncoding.DecodeString(profilePublicKey)
	if err != nil {
		return nil
	}
	pub, err := x509.ParsePKIXPublicKey(der)
	key, ok := pub.(*rsa.PublicKey)
	if err != nil || !ok {
		return nil
	}
	// 上游协议把会话 JSON 放在定长块开头，右侧补零，再用服务端公钥加密。
	payload, _ := json.Marshal(map[string]any{"token": token, "clienttime": seconds})
	if len(payload) > key.Size() {
		return nil
	}
	block := make([]byte, key.Size())
	copy(block, payload)
	ciphertext := new(big.Int).Exp(new(big.Int).SetBytes(block), big.NewInt(int64(key.E)), key.N)
	body, _ := json.Marshal(map[string]any{
		"userid": id, "usertype": 1, "visit_time": seconds,
		"p": fmt.Sprintf("%0*X", 2*key.Size(), ciphertext),
	})
	return body
}

func (p *Provider) profileData(ctx context.Context, token, uid, mid string) []byte {
	params := p.baseParams()
	params["appid"] = strconv.Itoa(qrPollAppID)
	params["plat"] = "1"
	params["mid"], params["token"], params["userid"] = mid, token, uid
	body := profileBody(token, uid, params["clienttime"])
	if len(body) == 0 {
		return nil
	}
	params["signature"] = androidSignBody(params, body)
	q := url.Values{}
	for k, v := range params {
		q.Set(k, v)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.gatewayBase+"/v3/get_my_info?"+q.Encode(), bytes.NewReader(body))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", deviceUA)
	req.Header.Set("x-router", "usercenter.kugou.com")
	req.Header.Set("mid", mid)
	req.Header.Set("dfid", "-")
	req.Header.Set("clienttime", params["clienttime"])
	client := *p.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(res.Body, 256<<10))
	if err != nil {
		return nil
	}
	return raw
}
