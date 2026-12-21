package httpapi

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFeedbackInbox(t *testing.T) {
	s, h, _ := newTestServer(t)
	const public = "/api/feedback"
	const admin = "/api/admin/feedback"
	for _, f := range []feedbackForm{
		{"account", "提供音乐包", " "}, {"platform", " ", ""}, {"bad", "hi", ""},
		{"bug", "MUSIC_U=test", ""}, {"other", "内容", "密码：test"},
		{"other", strings.Repeat("字", 1001), ""},
	} {
		if got := doJSON(t, h, "POST", public, f); got.Code != 400 {
			t.Fatalf("invalid form: %d", got.Code)
		}
	}
	req := httptest.NewRequest("POST", public, strings.NewReader(`{"kind":"other","message":"test"}`))
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != 403 {
		t.Fatalf("cross-site: %d", rec.Code)
	}
	form := feedbackForm{"account", "  提供音乐包  ", "hello@example.invalid"}
	for _, kind := range []string{"account", "platform", "bug", "other", "bug"} {
		form.Kind = kind
		if got := doJSON(t, h, "POST", public, form); got.Code != 201 || strings.Contains(got.Body.String(), form.Contact) {
			t.Fatalf("POST: %s", got.Body)
		}
	}
	if got := doJSON(t, h, "POST", public, form); got.Code != 429 {
		t.Fatalf("rate limit: %d", got.Code)
	}
	// 用相同数据目录重新构建服务，确认重启后可见。
	h = New(Options{Config: s.cfg, Hub: s.hub, Registry: s.reg}).Handler()
	if got := doJSON(t, h, "GET", admin, nil); got.Code != 401 {
		t.Fatal("public read")
	}
	cookie := doJSON(t, h, "POST", "/api/admin/login", map[string]string{"password": "root-secret"}).Result().Cookies()[0]
	var data struct {
		Total int
		Items []feedbackEntry
	}
	get := func(path string) {
		t.Helper()
		got := doJSON(t, h, "GET", path, nil, cookie)
		if got.Code != 200 || json.Unmarshal(got.Body.Bytes(), &data) != nil {
			t.Fatalf("GET: %s", got.Body)
		}
	}
	get(admin + "?offset=4")
	if data.Total != 5 || len(data.Items) != 1 || data.Items[0].Message != "提供音乐包" || data.Items[0].Contact != form.Contact {
		t.Fatal("pagination or persistence")
	}
	path := admin + "/" + data.Items[0].ID
	if got := doJSON(t, h, "DELETE", path, nil); got.Code != 401 {
		t.Fatal("public deletion")
	}
	if got := doJSON(t, h, "DELETE", admin+"/bad", nil, cookie); got.Code != 400 {
		t.Fatal("invalid ID")
	}
	if got := doJSON(t, h, "DELETE", path, nil, cookie); got.Code != 200 {
		t.Fatal("delete failed")
	}
	get(admin)
	if data.Total != 4 {
		t.Fatal("deletion not persisted")
	}
}
