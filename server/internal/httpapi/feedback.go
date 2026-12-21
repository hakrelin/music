package httpapi

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

type feedbackInbox struct {
	dir    string
	mu     sync.Mutex
	limits map[string]loginAttempts
}

func newFeedbackInbox(dataDir string) feedbackInbox {
	return feedbackInbox{dir: filepath.Join(dataDir, "feedback"), limits: make(map[string]loginAttempts)}
}

type feedbackForm struct {
	Kind    string `json:"kind"`
	Message string `json:"message"`
	Contact string `json:"contact"`
}

type feedbackEntry struct {
	feedbackForm
	ID        string    `json:"id"`
	CreatedAt time.Time `json:"createdAt"`
}

// 邮件提醒程序仅枚举文件名中的时间、分类和随机 ID，不读取联系方式和正文。
var feedbackID = regexp.MustCompile(`^[0-9]{13}-(platform|account|bug|other)-[A-Z2-7]{26,}$`)
var credential = regexp.MustCompile(`(?i)(music_u|__csrf|sessdata|bili_jct|cookie|password|passwd|access_token|token|密码|验证码)\s*[:：=]\s*\S|(?:密码|验证码)(?:是|为)\s*\S`)

func (f feedbackForm) validate() string {
	switch f.Kind {
	case "platform", "account", "bug", "other":
	default:
		return "请选择反馈类型"
	}
	if f.Message == "" || utf8.RuneCountInString(f.Message) > 1000 {
		return "请填写 1 到 1000 字的反馈内容"
	}
	if f.Kind == "account" && f.Contact == "" {
		return "请留下联系方式，方便管理员与你确认授权方式"
	}
	if utf8.RuneCountInString(f.Contact) > 100 || strings.ContainsAny(f.Contact, "\r\n") {
		return "联系方式请填写在一行内，最多 100 字"
	}
	if credential.MatchString(f.Message) || credential.MatchString(f.Contact) {
		return "请删除密码、验证码、Cookie 等登录凭据后再提交"
	}
	return ""
}

func (b *feedbackInbox) files() ([]string, error) {
	entries, err := os.ReadDir(b.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var files []string
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if ok && entry.Type().IsRegular() && feedbackID.MatchString(id) {
			files = append(files, entry.Name())
		}
	}
	slices.Reverse(files) // ReadDir 已按时间前缀升序排列
	return files, nil
}

func (b *feedbackInbox) save(item feedbackEntry) error {
	if err := os.MkdirAll(b.dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(b.dir, ".pending-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(item)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(b.dir, item.ID+".json"))
}

func (s *Server) handleFeedback(w http.ResponseWriter, r *http.Request) {
	var form feedbackForm
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if mediaType != "application/json" || decodeJSON(r, &form) != nil {
		writeError(w, 400, "bad_request", "请检查反馈内容")
		return
	}
	form.Message = strings.TrimSpace(form.Message)
	form.Contact = strings.TrimSpace(form.Contact)
	if msg := form.validate(); msg != "" {
		writeError(w, 400, "bad_request", msg)
		return
	}
	b := &s.feedback
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now().UTC()
	for key, record := range b.limits {
		if !record.until.After(now) {
			delete(b.limits, key)
		}
	}
	ip := adminClientIP(r)
	limit := b.limits[ip]
	if limit.count >= 5 {
		writeError(w, 429, "rate_limited", "提交较频繁，请 10 分钟后再试")
		return
	}
	files, err := b.files()
	if err != nil || len(files) >= 1000 {
		writeError(w, 503, "unavailable", "反馈箱暂不可用，请稍后重试")
		return
	}
	id := fmt.Sprintf("%d-%s-%s", now.UnixMilli(), form.Kind, rand.Text())
	if err = b.save(feedbackEntry{form, id, now}); err != nil {
		writeError(w, 500, "save_failed", "反馈未保存，请稍后重试")
		return
	}
	if limit.count == 0 {
		limit.until = now.Add(10 * time.Minute)
	}
	limit.count++
	b.limits[ip] = limit
	writeJSON(w, 201, map[string]bool{"ok": true})
}

func (s *Server) listFeedback(w http.ResponseWriter, r *http.Request) {
	b := &s.feedback
	b.mu.Lock()
	defer b.mu.Unlock()
	files, err := b.files()
	if err != nil {
		writeError(w, 500, "read_failed", "无法打开反馈箱")
		return
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	offset = min(max(offset, 0), len(files))
	items := make([]feedbackEntry, 0, 10)
	for _, name := range files[offset:min(offset+10, len(files))] {
		var item feedbackEntry
		data, err := os.ReadFile(filepath.Join(b.dir, name))
		if err != nil || json.Unmarshal(data, &item) != nil {
			writeError(w, 500, "read_failed", "无法读取反馈内容")
			return
		}
		items = append(items, item)
	}
	writeJSON(w, 200, map[string]any{"items": items, "total": len(files)})
}

func (s *Server) deleteFeedback(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !feedbackID.MatchString(id) {
		writeError(w, 400, "bad_request", "无效的反馈编号")
		return
	}
	b := &s.feedback
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := os.Remove(filepath.Join(b.dir, id+".json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		writeError(w, 500, "delete_failed", "删除失败，请重试")
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
