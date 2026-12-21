package netease

import (
	"context"
	"encoding/json"
	"errors"
)

// CheckSession 仅检查当前登录，不换发凭据。告警时必须能区分匿名响应和缺失字段。
func (p *Provider) CheckSession(ctx context.Context) error {
	if p.Cookie() == "" {
		return ErrRenewUnavailable
	}
	var resp struct {
		Account json.RawMessage `json:"account"`
		Profile json.RawMessage `json:"profile"`
	}
	if err := p.weapi(ctx, "w/nuser/account/get", map[string]any{}, &resp); err != nil {
		var apiErr *weapiError
		if errors.As(err, &apiErr) && apiErr.Code == 301 {
			return ErrSessionExpired
		}
		return ErrRenewUnavailable
	}
	if string(resp.Profile) == "null" && string(resp.Account) == "null" {
		return ErrSessionExpired
	}
	var profile struct {
		UID int64 `json:"userId"`
	}
	if json.Unmarshal(resp.Profile, &profile) != nil || profile.UID <= 0 {
		return ErrRenewUnavailable
	}
	return nil
}
