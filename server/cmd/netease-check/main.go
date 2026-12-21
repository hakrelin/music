// netease-check 以 musicd 用户运行。只输出状态，不输出凭据或上游响应。
package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/hakrelin/music/server/internal/config"
	"github.com/hakrelin/music/server/internal/provider/netease"
)

func cookie() (string, error) {
	s, exists, err := config.LoadSecrets("/var/lib/musicd/secrets.json")
	if err != nil {
		return "", err
	}
	if !exists || s.Netease.Cookie == nil {
		return "", nil
	}
	return config.SanitizeCookie(*s.Netease.Cookie), nil
}

func check() string {
	old, err := cookie()
	if err != nil {
		return "unknown"
	}
	if old == "" {
		return "unconfigured"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	p := netease.New(netease.Config{Cookie: old})
	err = p.CheckSession(ctx)
	// 登录状态查询期间可能刚好扫码或续期。
	if current, readErr := cookie(); readErr != nil || current != old {
		return "unknown"
	}
	switch {
	case err == nil:
		return "valid"
	case errors.Is(err, netease.ErrSessionExpired):
		return "expired"
	default:
		return "unknown"
	}
}

func main() { fmt.Println(check()) }
