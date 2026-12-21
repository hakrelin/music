package netease

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// 只向管理员返回固定错误，不包含上游响应和 Cookie。
var (
	ErrSessionExpired    = errors.New("登录已失效，请重新扫码或更新 Cookie")
	ErrNoRenewal         = errors.New("登录仍有效。网易云未返回登录凭据，无法确认有效期是否延长")
	ErrSameCredential    = errors.New("登录仍有效。网易云返回了原凭据，无法确认有效期是否延长")
	ErrCredentialCleared = errors.New("网易云要求清除登录凭据，但原账号仍能通过校验。请留意登录状态")
	ErrRefreshRejected   = errors.New("登录仍有效，但网易云拒绝了本次续期")
	ErrAccountMismatch   = errors.New("新凭据的账号校验未通过，未替换原 Cookie")
	ErrRenewUnavailable  = errors.New("网易云暂时无法完成续期，稍后重试")
)

func (p *Provider) sessionUID(ctx context.Context) (string, error) {
	account, err := p.AccountStatus(ctx)
	if err != nil {
		var apiErr *weapiError
		if errors.As(err, &apiErr) && apiErr.Code == 301 {
			return "", ErrSessionExpired
		}
		return "", ErrRenewUnavailable
	}
	if !account.LoggedIn {
		return "", ErrSessionExpired
	}
	return account.UID, nil
}

// RenewSession 只验证候选 Cookie，不改变正在播放的会话。由调用方落盘后再热更新。
func (p *Provider) RenewSession(ctx context.Context, cookie string) (string, error) {
	probe := &Provider{client: p.client, baseURL: p.baseURL}
	probe.SetCookie(cookie)
	before, err := probe.sessionUID(ctx)
	if err != nil {
		return "", err
	}
	// 换发可能使旧凭据失效，响应丢失时不立即重复提交。
	raw, changes, err := probe.weapiRawOnce(ctx, "login/token/refresh",
		map[string]any{"csrf_token": csrfFromCookie(cookie)}, cookie)
	if err != nil {
		return "", ErrRenewUnavailable
	}
	var result struct{ Code int }
	if json.Unmarshal(raw, &result) != nil || result.Code == 0 {
		return "", ErrRenewUnavailable
	}
	req := &http.Request{Header: http.Header{"Cookie": {cookie}}}
	jar := make(map[string]*http.Cookie)
	for _, c := range req.Cookies() {
		jar[c.Name] = c
	}
	old := jar["MUSIC_U"]
	var issued bool
	for _, c := range changes {
		if c.Name == "MUSIC_U" {
			issued = true
		}
		if c.Value == "" || c.MaxAge < 0 || (c.MaxAge == 0 && !c.Expires.IsZero() && !c.Expires.After(time.Now())) {
			delete(jar, c.Name)
		} else {
			jar[c.Name] = c
		}
	}
	fresh := jar["MUSIC_U"]
	// 续期接口拒绝或没有换发时，单独复核原会话。不能凭续期返回码断言账号已掉线。
	if result.Code != 200 || fresh == nil || (old != nil && old.Value == fresh.Value) {
		uid, checkErr := probe.sessionUID(ctx)
		if checkErr != nil {
			return "", checkErr
		}
		if uid != before {
			return "", ErrAccountMismatch
		}
		switch {
		case result.Code != 200:
			return "", fmt.Errorf("%w（返回码 %d）", ErrRefreshRejected, result.Code)
		case !issued:
			return "", ErrNoRenewal
		case fresh == nil:
			return "", ErrCredentialCleared
		default:
			// 同值 Cookie 可能带新的客户端到期时间，但这不能证明服务端延长了会话。
			if fresh.MaxAge > 0 {
				return "", fmt.Errorf("%w（Cookie 有效期 %d 秒）", ErrSameCredential, fresh.MaxAge)
			}
			if !fresh.Expires.IsZero() {
				return "", fmt.Errorf("%w（Cookie 到期时间 %s）", ErrSameCredential, fresh.Expires.UTC().Format(time.RFC3339))
			}
			return "", ErrSameCredential
		}
	}
	merged := make([]*http.Cookie, 0, len(jar))
	for _, c := range jar {
		merged = append(merged, c)
	}
	candidate := formatCookies(merged)
	probe.SetCookie(candidate)
	after, err := probe.sessionUID(ctx)
	if err != nil {
		if errors.Is(err, ErrSessionExpired) {
			return "", ErrAccountMismatch
		}
		return "", ErrRenewUnavailable
	}
	if after != before {
		return "", ErrAccountMismatch
	}
	return candidate, nil
}
