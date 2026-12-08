package httpapi

import (
	"net/http"
	"strings"
)

// handlePlaybackReport 接收播放器上报的失败/拦截信息。
//
// 目的：排查「没声音」这类只在客户端出现的问题——服务端日志里看不到媒体错误，
// 浏览器也不会回传。前端在 media error / 自动播放被拦 / 重试耗尽时 POST 一次，
// 这里只记日志（限长、限频在 nginx 侧由常规限制兜着），不做任何存储。
func (s *Server) handlePlaybackReport(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind     string `json:"kind"`
		Code     int    `json:"code"`
		Message  string `json:"message"`
		SrcHost  string `json:"srcHost"`
		SrcHead  string `json:"srcHead"`
		TrackID  string `json:"trackId"`
		Source   string `json:"source"`
		Name     string `json:"name"`
		Retries  int    `json:"retries"`
		Blocked  bool   `json:"blocked"`
		At       int64  `json:"at"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "bad_request", "上报内容不是合法 JSON")
		return
	}
	kind := strings.TrimSpace(req.Kind)
	if kind == "" {
		kind = "unknown"
	}
	s.log.Warn("播放器上报",
		"kind", kind,
		"code", req.Code,
		"msg", truncate(req.Message, 120),
		"srcHost", truncate(req.SrcHost, 80),
		"srcHead", truncate(req.SrcHead, 120),
		"track", truncate(req.Name, 40),
		"id", truncate(req.TrackID, 40),
		"source", truncate(req.Source, 12),
		"retries", req.Retries,
		"blocked", req.Blocked,
	)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// truncate 截断日志字段，避免超长内容把日志打花。
func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
