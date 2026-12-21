package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/hakrelin/music/server/internal/config"
	"github.com/hakrelin/music/server/internal/provider/netease"
)

const renewInterval = 12 * time.Hour

type renewalState struct {
	Running    bool   `json:"running"`
	Message    string `json:"message,omitempty"`
	Failed     bool   `json:"failed"`
	Next       int64  `json:"next,omitempty"`
	generation uint64
}

func (s *Server) renewalSnapshotLocked() map[string]any {
	n := s.meta.Secrets.Netease
	blocked := s.checkEnvOverride("MUSIC_NETEASE_COOKIE", true) != nil
	return map[string]any{
		"enabled":   n.AutoRenew && !blocked,
		"blocked":   blocked,
		"renewedAt": n.RenewedAt,
		"status":    s.wyRenew,
	}
}

func (s *Server) resetRenewalLocked() {
	s.wyRenew = renewalState{generation: s.wyRenew.generation + 1}
	select {
	case s.wyWake <- struct{}{}:
	default:
	}
}

func (s *Server) handleNeteaseRenewal(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var req struct {
			Enabled *bool `json:"enabled"`
		}
		if decodeJSON(r, &req) != nil || req.Enabled == nil {
			writeError(w, 400, "bad_request", "请指定是否开启自动续期")
			return
		}
		_, err := s.mutateSecrets(r, func(config.Config) {
			s.resetRenewalLocked()
		}, func(sec *config.Secrets, cfg *config.Config) error {
			if err := s.checkEnvOverride("MUSIC_NETEASE_COOKIE", true); err != nil {
				return err
			}
			if *req.Enabled && cfg.NeteaseCookie == "" {
				return &adminSaveError{400, "no_cookie", "请先登录网易云"}
			}
			if s.wyRenew.Running {
				return &adminSaveError{409, "busy", "正在续期，请稍后再修改"}
			}
			sec.Netease.AutoRenew = *req.Enabled
			return nil
		})
		if err != nil {
			writeAdminSaveError(w, "保存自动续期设置失败", err)
			return
		}
	}
	s.cfgMu.RLock()
	snapshot := s.renewalSnapshotLocked()
	s.cfgMu.RUnlock()
	writeJSON(w, 200, snapshot)
}

// RunNeteaseRenewal 跟随服务生命周期，单个任务串行执行，未开启时不访问网易云。
func (s *Server) RunNeteaseRenewal(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for ctx.Err() == nil {
		s.renewIfDue(ctx, s.netease.RenewSession)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-s.wyWake:
		}
	}
}

func (s *Server) renewIfDue(ctx context.Context, renew func(context.Context, string) (string, error)) {
	s.cfgMu.Lock()
	n := s.meta.Secrets.Netease
	old := s.cfg.NeteaseCookie
	if !n.AutoRenew || old == "" || s.checkEnvOverride("MUSIC_NETEASE_COOKIE", true) != nil || s.wyRenew.Running {
		s.cfgMu.Unlock()
		return
	}
	next := max(s.wyRenew.Next, n.RenewedAt+int64(renewInterval/time.Second))
	if time.Now().Unix() < next {
		s.wyRenew.Next = next
		s.cfgMu.Unlock()
		return
	}
	generation := s.wyRenew.generation
	path := s.meta.SecretsPath
	s.wyRenew.Running = true
	s.cfgMu.Unlock()

	probe, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	var candidate string
	var err error
	if !config.CheckWritable(path) {
		err = errors.New("密钥文件不可写，请检查服务器配置")
	} else {
		candidate, err = renew(probe, old)
	}

	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	// 网络请求期间管理员可能已清空或换号，不能覆盖新登录或其他配置修改。
	if generation != s.wyRenew.generation || old != s.cfg.NeteaseCookie {
		return
	}
	s.wyRenew.Running = false
	now := time.Now()
	if err == nil {
		sec := s.meta.Secrets.Clone()
		sec.Netease.Cookie = config.StrPtr(candidate)
		sec.Netease.RenewedAt = now.Unix()
		if config.SaveSecrets(path, sec) != nil {
			err = errors.New("新凭据保存失败，请检查磁盘和登录状态")
		} else {
			s.meta.Secrets, s.meta.SecretsExists = sec, true
			s.cfg.NeteaseCookie = candidate
			s.netease.SetCookie(candidate)
			s.hub.ClearURLCache("wy")
		}
	}
	s.wyRenew.Next = now.Add(renewInterval).Unix()
	s.wyRenew.Failed = err != nil
	if err != nil {
		if errors.Is(err, netease.ErrRenewUnavailable) {
			s.wyRenew.Next = now.Add(time.Hour).Unix()
		}
		s.wyRenew.Message = err.Error()
		s.log.Warn("网易云自动续期未完成", "reason", s.wyRenew.Message)
		return
	}
	s.wyRenew.Message = "已验证账号并保存新凭据"
	s.log.Info("网易云自动续期成功")
}
