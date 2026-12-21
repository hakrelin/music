package kugou

import (
	"context"
	"crypto/md5"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// 酷狗扫码登录（网页/App 通用）。
//
// 流程（社区长期在用的两端点）：
//  1. GET login-user.kugou.com/v2/qrcode          → data.qrcode（key）+ data.qrcode_img（base64 PNG）
//  2. GET login-user.kugou.com/v2/get_userinfo_qrcode?qrcode=<key>
//     status：0 过期 / 1 等待扫码 / 2 已扫待确认 / 4 成功（返回 data.token + data.userid）
//
// 两个请求都要 web 签名：md5(SALT + 按 key 排序的 k=v 拼接 + SALT)，
// 而且签名必须覆盖「公共参数 + 业务参数」的全集，少一个就返回 20010/20006。
const (
	loginBaseURL  = "https://login-user.kugou.com"
	webSignSalt   = "NVPh5oo715z5DIWAeQlhMDsWXXQV4hwt"
	qrCreateAppID = 1001 // App 型 appid（网页型 1014 签发的 token 在网关业务面受限）
	qrPollAppID   = 1005 // 轮询用标准版 appid，与社区实现一致
	qrSrcAppID    = 2919
	clientVer     = 20489
	qrcodeTxtTpl  = "https://h5.kugou.com/apps/loginQRCode/html/index.html?appid=1005&"
	deviceUA      = "Android15-1070-11083-46-0-DiscoveryDRADProtocol-wifi"
)

// QRCode 是一次扫码会话的二维码信息。
type QRCode struct {
	Key     string `json:"key"`
	Image   string `json:"image"`   // data:image/png;base64,...
	Expires int64  `json:"expires"` // unix 秒
}

// QRStatus 是扫码状态。
//
// Status 取值与酷狗一致：0 过期 / 1 等待扫码 / 2 已扫码待确认 / 4 成功。
type QRStatus struct {
	Status   int    `json:"status"`
	Token    string `json:"token,omitempty"`
	UserID   string `json:"userId,omitempty"`
	Nickname string `json:"nickname,omitempty"`
}

// SetAuth 更新登录态（token/userid 来自扫码结果，热更新用）。
func (p *Provider) SetAuth(token, userID, mid string) {
	p.hqMu.Lock()
	defer p.hqMu.Unlock()
	if p.userID != strings.TrimSpace(userID) || p.token != strings.TrimSpace(token) {
		p.profile = Profile{}
	}
	p.token = strings.TrimSpace(token)
	p.userID = strings.TrimSpace(userID)
	if m := strings.TrimSpace(mid); m != "" {
		p.mid = m
	}
}

// Token 返回当前登录 token（可能为空）。
func (p *Provider) Token() string {
	p.hqMu.RLock()
	defer p.hqMu.RUnlock()
	return p.token
}

// UserID 返回当前登录用户 ID（可能为空）。
func (p *Provider) UserID() string {
	p.hqMu.RLock()
	defer p.hqMu.RUnlock()
	return p.userID
}

// MID 返回设备标识（没有就生成一个并记住）。
func (p *Provider) MID() string {
	p.hqMu.Lock()
	defer p.hqMu.Unlock()
	if p.mid == "" {
		p.mid = newMID()
	}
	return p.mid
}

// QRCreate 申请一张登录二维码。
func (p *Provider) QRCreate(ctx context.Context) (QRCode, error) {
	params := p.baseParams()
	params["appid"] = strconv.Itoa(qrCreateAppID)
	params["type"] = "1"
	params["plat"] = "4"
	params["qrcode_txt"] = qrcodeTxtTpl
	params["srcappid"] = strconv.Itoa(qrSrcAppID)

	var resp struct {
		Status    int `json:"status"`
		ErrorCode int `json:"error_code"`
		Data      struct {
			QRCode    string `json:"qrcode"`
			QRCodeImg string `json:"qrcode_img"`
		} `json:"data"`
	}
	if err := p.loginGET(ctx, "/v2/qrcode", params, &resp); err != nil {
		return QRCode{}, err
	}
	if strings.TrimSpace(resp.Data.QRCode) == "" {
		return QRCode{}, fmt.Errorf("酷狗没有返回二维码（error_code=%d）", resp.ErrorCode)
	}
	img := resp.Data.QRCodeImg
	if img != "" && !strings.HasPrefix(img, "data:") {
		img = "data:image/png;base64," + img
	}
	return QRCode{
		Key:     resp.Data.QRCode,
		Image:   img,
		Expires: time.Now().Add(2 * time.Minute).Unix(),
	}, nil
}

// QRPoll 查询扫码状态；status=4 时返回 token 与 userid。
func (p *Provider) QRPoll(ctx context.Context, key string) (QRStatus, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return QRStatus{}, fmt.Errorf("缺少二维码 key")
	}
	params := p.baseParams()
	params["plat"] = "4"
	params["appid"] = strconv.Itoa(qrPollAppID)
	params["srcappid"] = strconv.Itoa(qrSrcAppID)
	params["qrcode"] = key
	params["dev"] = ""

	var resp struct {
		Status    int `json:"status"`
		ErrorCode int `json:"error_code"`
		Data      struct {
			Status   int    `json:"status"`
			Token    string `json:"token"`
			UserID   any    `json:"userid"`
			Nickname string `json:"nickname"`
			Username string `json:"username"`
			Pic      string `json:"pic"`
		} `json:"data"`
	}
	if err := p.loginGET(ctx, "/v2/get_userinfo_qrcode", params, &resp); err != nil {
		return QRStatus{}, err
	}
	out := QRStatus{
		Status:   resp.Data.Status,
		Token:    strings.TrimSpace(resp.Data.Token),
		UserID:   anyToID(resp.Data.UserID),
		Nickname: firstNonEmpty(resp.Data.Nickname, resp.Data.Username),
	}
	if resp.Data.Status == 4 && out.Token != "" {
		p.SetAuth(out.Token, out.UserID, "")
		p.rememberProfile(out.Token, out.UserID, Profile{Nickname: out.Nickname, Avatar: avatarURL(resp.Data.Pic)})
	}
	return out, nil
}

// loginBase 返回登录接口的根地址（测试里可以指到本地 httptest）。
func (p *Provider) loginBase() string {
	if p.loginEndPoint != "" {
		return p.loginEndPoint
	}
	return loginBaseURL
}

// baseParams 是所有请求都要带的公共参数（顺序无关，签名时会排序）。
func (p *Provider) baseParams() map[string]string {
	return map[string]string{
		"dfid":       "-",
		"mid":        p.MID(),
		"uuid":       "-",
		"clientver":  strconv.Itoa(clientVer),
		"clienttime": strconv.FormatInt(time.Now().Unix(), 10),
	}
}

// loginGET 发一个带 web 签名的 GET 请求。
func (p *Provider) loginGET(ctx context.Context, path string, params map[string]string, out any) error {
	params["signature"] = webSign(params, "")
	query := url.Values{}
	for k, v := range params {
		query.Set(k, v)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.loginBase()+path+"?"+query.Encode(), nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", deviceUA)
	req.Header.Set("Referer", "https://www.kugou.com/")
	req.Header.Set("dfid", params["dfid"])
	req.Header.Set("mid", params["mid"])
	req.Header.Set("clienttime", params["clienttime"])
	req.Header.Set("kg-rc", "1")
	req.Header.Set("kg-thash", "5d816a0")

	client := p.client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("请求酷狗登录接口失败: %w", err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("解析酷狗登录响应失败: %w", err)
	}
	return nil
}

// webSign 计算酷狗 web 签名：md5(SALT + 排序后的 k=v 拼接 + data + SALT)。
func webSign(params map[string]string, data string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		if k == "signature" {
			continue
		}
		keys = append(keys, k)
	}
	sortStrings(keys)
	var b strings.Builder
	b.WriteString(webSignSalt)
	for _, k := range keys {
		b.WriteString(k)
		b.WriteString("=")
		b.WriteString(params[k])
	}
	b.WriteString(data)
	b.WriteString(webSignSalt)
	sum := md5.Sum([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

// newMID 生成一个十进制大整数的设备 MID（与客户端一致的做法：md5 → 大整数）。
func newMID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "0"
	}
	sum := md5.Sum(buf)
	n := new(big.Int).SetBytes(sum[:])
	return n.String()
}

func anyToID(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(t)
	case float64:
		return strconv.FormatInt(int64(t), 10)
	case json.Number:
		return t.String()
	default:
		return strings.TrimSpace(fmt.Sprint(t))
	}
}

// sortStrings 是 sort.Strings 的小包装，避免在 qr.go 里再引一次 sort 包名冲突。
func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
