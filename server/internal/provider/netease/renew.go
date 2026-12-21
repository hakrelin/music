package netease

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// 只向管理员返回固定错误，不包含上游响应和 Cookie。
var (
	ErrSessionExpired   = errors.New("登录已失效，请重新扫码或更新 Cookie")
	ErrNoRenewal        = errors.New("网易云未签发新的登录凭据，部分扫码登录不支持续期")
	ErrAccountMismatch  = errors.New("新凭据的账号校验未通过，未替换原 Cookie")
	ErrRenewUnavailable = errors.New("网易云暂时无法完成续期，稍后重试")
)

// RenewSession 只验证候选 Cookie，不改变正在播放的会话。由调用方落盘后再热更新。
func (p *Provider) RenewSession(ctx context.Context, cookie string) (string, error) {
	probe := &Provider{client: p.client, baseURL: p.baseURL}
	probe.SetCookie(cookie)
	before, err := probe.AccountStatus(ctx)
	if err != nil {
		var apiErr *weapiError
		if errors.As(err, &apiErr) && apiErr.Code == 301 {
			return "", ErrSessionExpired
		}
		return "", ErrRenewUnavailable
	}
	if !before.LoggedIn {
		return "", ErrSessionExpired
	}
	// 换发可能使旧凭据失效，响应丢失时不立即重复提交。
	raw, changes, err := probe.weapiRawOnce(ctx, "login/token/refresh",
		map[string]any{"csrf_token": csrfFromCookie(cookie)}, cookie)
	if err != nil {
		return "", ErrRenewUnavailable
	}
	var result struct{ Code int }
	if json.Unmarshal(raw, &result) != nil || result.Code != 200 {
		return "", ErrNoRenewal
	}
	req := &http.Request{Header: http.Header{"Cookie": {cookie}}}
	jar := make(map[string]*http.Cookie)
	for _, c := range req.Cookies() {
		jar[c.Name] = c
	}
	old := jar["MUSIC_U"]
	for _, c := range changes {
		if c.Value == "" || c.MaxAge < 0 || (c.MaxAge == 0 && !c.Expires.IsZero() && !c.Expires.After(time.Now())) {
			delete(jar, c.Name)
		} else {
			jar[c.Name] = c
		}
	}
	if fresh := jar["MUSIC_U"]; fresh == nil || (old != nil && old.Value == fresh.Value) {
		return "", ErrNoRenewal
	}
	merged := make([]*http.Cookie, 0, len(jar))
	for _, c := range jar {
		merged = append(merged, c)
	}
	candidate := formatCookies(merged)
	probe.SetCookie(candidate)
	after, err := probe.AccountStatus(ctx)
	if err != nil {
		return "", ErrRenewUnavailable
	}
	if !after.LoggedIn || after.UID != before.UID {
		return "", ErrAccountMismatch
	}
	return candidate, nil
}
