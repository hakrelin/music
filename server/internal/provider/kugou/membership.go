package kugou

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Membership 仅包含已核实的套餐。Expires 为酷狗返回的北京时间。
type Membership struct {
	Name    string `json:"name"`
	Expires string `json:"expires,omitempty"`
}

// Memberships 查询时绑定当前账号，避免切换账号时显示上一位用户的权益。
// 空列表表示没有有效套餐，nil 表示无法核实。
func (p *Provider) Memberships(ctx context.Context, userID string) []Membership {
	p.hqMu.RLock()
	token, uid, mid := p.token, p.userID, p.mid
	p.hqMu.RUnlock()
	if token == "" || uid == "" || uid != userID {
		return nil
	}
	if mid == "" {
		mid = p.MID()
	}
	body, err := p.membershipData(ctx, token, uid, mid)
	if err != nil {
		return nil
	}
	p.hqMu.RLock()
	unchanged := p.userID == uid && p.token == token
	p.hqMu.RUnlock()
	if !unchanged {
		return nil
	}
	return parseMemberships(body, uid, time.Now())
}

func parseMemberships(body []byte, uid string, now time.Time) []Membership {
	var resp struct {
		Status    int `json:"status"`
		ErrorCode int `json:"error_code"`
		Data      struct {
			UID       flexID            `json:"userid"`
			IsVIP     flexID            `json:"is_vip"`
			VIPType   flexID            `json:"vip_type"`
			VIPEnd    string            `json:"vip_end_time"`
			MusicType flexID            `json:"m_type"`
			MusicEnd  string            `json:"m_end_time"`
			Products  []json.RawMessage `json:"busi_vip"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &resp) != nil || resp.Status != 1 || resp.ErrorCode != 0 {
		return nil
	}
	d := resp.Data
	music, err := strconv.Atoi(string(d.MusicType))
	if string(d.UID) != uid || err != nil || music < 0 || (d.IsVIP != "0" && d.IsVIP != "1") {
		return nil
	}
	out := make([]Membership, 0, 2)
	zone := time.FixedZone("UTC+8", 8*3600)
	add := func(name, end string) {
		if t, err := time.ParseInLocation(time.DateTime, end, zone); err == nil {
			if !t.After(now) {
				return
			}
			end = t.Format(time.DateTime)
		} else {
			end = ""
		}
		for _, item := range out {
			if item.Name == name {
				return
			}
		}
		out = append(out, Membership{Name: name, Expires: end})
	}
	if d.IsVIP == "1" {
		if d.VIPType == "6" {
			add("超级 VIP", d.VIPEnd)
		} else {
			add("酷狗 VIP", d.VIPEnd)
		}
	}
	if music > 0 {
		add("音乐包", d.MusicEnd)
	}
	for _, raw := range d.Products {
		var product struct {
			UID    flexID `json:"userid"`
			Active flexID `json:"is_vip"`
			Type   string `json:"product_type"`
			End    string `json:"vip_end_time"`
		}
		if json.Unmarshal(raw, &product) != nil || product.Active != "1" || string(product.UID) != uid {
			continue
		}
		switch strings.ToLower(product.Type) {
		case "svip":
			add("概念版 VIP", product.End)
		case "wvip":
			add("随心畅听包", product.End)
		case "tvip":
			add("概念版副会员", product.End)
		default:
			if len(out) == 0 {
				return nil
			}
		}
	}
	return out
}

// 只向酷狗查询当前登录会话。请求 URL 包含凭证，不回传底层错误，也不跟随重定向。
func (p *Provider) membershipData(ctx context.Context, token, userID, mid string) ([]byte, error) {
	params := p.baseParams()
	params["appid"] = strconv.Itoa(qrPollAppID)
	params["mid"], params["userid"], params["token"] = mid, userID, token
	params["busi_type"] = "concept"
	params["signature"] = androidSign(params)
	q := url.Values{}
	for key, val := range params {
		q.Set(key, val)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://kugouvip.kugou.com/v1/get_union_vip?"+q.Encode(), nil)
	if err != nil {
		return nil, errors.New("无法创建会员查询")
	}
	req.Header.Set("User-Agent", deviceUA)
	req.Header.Set("mid", mid)
	req.Header.Set("dfid", "-")
	client := *p.client
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := client.Do(req)
	if err != nil {
		return nil, errors.New("无法连接酷狗会员服务")
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, errors.New("酷狗会员服务暂不可用")
	}
	return io.ReadAll(io.LimitReader(res.Body, 256<<10))
}
