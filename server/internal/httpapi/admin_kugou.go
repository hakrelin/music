package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/hakrelin/music/server/internal/config"
	"github.com/hakrelin/music/server/internal/provider/kugou"
)

// 酷狗扫码登录（管理后台用）。
//
// 与网易云 / B 站同一套交互：出码 → 前端轮询 → 成功即落库（secrets.json）。
// 酷狗的 token 与设备 mid 绑定，所以扫码成功后把 mid 一起存下来复用。

func (s *Server) registerKugouAdminRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/kugou/status", s.requireAdmin(s.handleAdminKugouStatus))
	mux.HandleFunc("POST /api/admin/kugou/qr/create", s.requireAdmin(s.handleAdminKugouQRCreate))
	mux.HandleFunc("POST /api/admin/kugou/qr/poll", s.requireAdmin(s.handleAdminKugouQRPoll))
}

type kugouStatusOut struct {
	Configured  bool               `json:"configured"`
	Enabled     bool               `json:"enabled"`
	LoggedIn    bool               `json:"loggedIn"`
	UserID      string             `json:"userId,omitempty"`
	Nickname    string             `json:"nickname,omitempty"`
	Avatar      string             `json:"avatar,omitempty"`
	MID         string             `json:"mid,omitempty"`
	Quality     string             `json:"quality,omitempty"`
	Memberships []kugou.Membership `json:"memberships"`
	Message     string             `json:"message,omitempty"`
}

func (s *Server) handleAdminKugouStatus(w http.ResponseWriter, r *http.Request) {
	s.cfgMu.RLock()
	cfg := s.cfg
	s.cfgMu.RUnlock()
	out := kugouStatusOut{Enabled: cfg.Kugou.Enabled, Configured: strings.TrimSpace(cfg.Kugou.Token) != ""}
	if s.kugou != nil {
		out.Quality = cfg.Kugou.Quality
		out.UserID = s.kugou.UserID()
		out.MID = s.kugou.MID()
		out.LoggedIn = s.kugou.Token() != ""
	}
	if out.LoggedIn {
		ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
		defer cancel()
		uid := out.UserID
		refresh := r.URL.Query().Get("refresh") == "1"
		profiles := make(chan kugou.Profile, 1)
		go func() { profiles <- s.kugou.AccountProfile(ctx, uid, refresh) }()
		if out.Enabled {
			out.Memberships = s.kugou.Memberships(ctx, uid)
		}
		profile := <-profiles
		out.Nickname, out.Avatar = profile.Nickname, profile.Avatar
	}
	switch {
	case !out.Enabled:
		out.Message = "酷狗音源已关闭"
	case out.LoggedIn:
		switch {
		case out.Memberships == nil:
			out.Message = "暂时无法核实会员权益，请重新检测"
		case len(out.Memberships) == 0:
			out.Message = "免费曲目及已购内容"
		case len(out.Memberships) == 1 && out.Memberships[0].Name == "音乐包":
			out.Message = "免费曲目、音乐包覆盖的曲目及已购内容"
		default:
			out.Message = "免费曲目、会员套餐覆盖的曲目及已购内容"
		}
	default:
		out.Message = "免费曲目"
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleAdminKugouQRCreate(w http.ResponseWriter, r *http.Request) {
	if s.kugou == nil {
		writeError(w, http.StatusServiceUnavailable, "disabled", "酷狗音源未初始化")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	qr, err := s.kugou.QRCreate(ctx)
	if err != nil {
		writeError(w, http.StatusBadGateway, "upstream", err.Error())
		return
	}
	if err := s.publishAdminQR(r, "kg", qr.Key); err != nil {
		writeAdminSaveError(w, "生成二维码失败", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"key":          qr.Key,
		"qrSvgDataUrl": qr.Image, // 酷狗直接给 PNG data URL
		"expires":      qr.Expires,
	})
}

func (s *Server) handleAdminKugouQRPoll(w http.ResponseWriter, r *http.Request) {
	if s.kugou == nil {
		writeError(w, http.StatusServiceUnavailable, "disabled", "酷狗音源未初始化")
		return
	}
	var req struct {
		Key string `json:"key"`
	}
	if err := decodeJSON(r, &req); err != nil || strings.TrimSpace(req.Key) == "" {
		writeError(w, http.StatusBadRequest, "bad_request", "缺少二维码 key")
		return
	}
	qr, err := s.beginAdminQRPoll(r, "kg", strings.TrimSpace(req.Key))
	if err != nil {
		writeAdminSaveError(w, "查询扫码状态失败", err)
		return
	}
	expired := false
	defer func() { s.finishAdminQRPoll("kg", qr, expired) }()

	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	st, err := s.kugou.QRPoll(ctx, req.Key)
	if err != nil {
		writeError(w, http.StatusBadGateway, "upstream", err.Error())
		return
	}
	expired = st.Status == 0
	out := map[string]any{
		"status":   st.Status,
		"userId":   st.UserID,
		"nickname": st.Nickname,
	}
	if st.Status == 4 && st.Token != "" {
		mid := s.kugou.MID()
		_, serr := s.mutateSecrets(r, func(cfg config.Config) {
			delete(s.adminQRs, "kg")
			s.applyKugouRuntime(cfg)
		}, func(sec *config.Secrets, cfg *config.Config) error {
			if s.adminQRs["kg"] != qr || time.Now().After(qr.expires) {
				return staleQR()
			}
			sec.Kugou.Token = config.StrPtr(st.Token)
			sec.Kugou.UserID = config.StrPtr(st.UserID)
			sec.Kugou.MID = config.StrPtr(mid)
			cfg.Kugou.Token = st.Token
			cfg.Kugou.UserID = st.UserID
			cfg.Kugou.MID = mid
			return nil
		})
		if serr != nil {
			writeAdminSaveError(w, "扫码成功但保存失败", serr)
			return
		}
		s.kugou.SetAuth(st.Token, st.UserID, mid)
		s.log.Info("管理员通过扫码登录酷狗成功", "userId", st.UserID)
		out["saved"] = true
		out["config"] = s.buildAdminConfigSnapshot()
	}
	writeJSON(w, http.StatusOK, out)
}

// applyKugouRuntime 把配置里的酷狗登录态热更新到 provider。
func (s *Server) applyKugouRuntime(cfg config.Config) {
	if s.kugou == nil {
		return
	}
	s.kugou.SetAuth(cfg.Kugou.Token, cfg.Kugou.UserID, cfg.Kugou.MID)
	if cfg.Kugou.Enabled {
		s.reg.Register(s.kugou)
	} else {
		s.reg.Unregister("kg")
	}
	s.hub.ClearURLCache("kg")
}
