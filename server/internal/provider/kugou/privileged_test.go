package kugou

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 登录态取址：参数、key、签名、cookie 都对时返回 url 数组里的第一条。
func TestPrivilegedURL(t *testing.T) {
	var sawKey, sawToken, sawQuality, sawSign bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v5/url" {
			t.Fatalf("路径 = %s", r.URL.Path)
		}
		q := r.URL.Query()
		sawKey = q.Get("key") != ""
		sawToken = q.Get("token") == "TOK"
		sawQuality = q.Get("quality") == "320"
		sawSign = q.Get("signature") != ""
		if h := r.Header.Get("x-router"); h != "trackercdn.kugou.com" {
			t.Fatalf("x-router = %q", h)
		}
		if c := r.Header.Get("Cookie"); !strings.Contains(c, "token=TOK") {
			t.Fatalf("Cookie 没带 token: %q", c)
		}
		fmt.Fprint(w, `{"status":1,"extName":"mp3","url":["http://fs.kugou.com/a.mp3"],
          "backupUrl":["http://fs2.kugou.com/a.mp3"]}`)
	}))
	defer srv.Close()

	p := New(Config{})
	p.gatewayBase = srv.URL
	p.SetAuth("TOK", "999", "MID123")

	u, ext, err := p.privilegedURL(context.Background(), "ABCDEF0123", "320")
	if err != nil {
		t.Fatalf("privilegedURL: %v", err)
	}
	if u != "https://fs.kugou.com/a.mp3" || ext != "mp3" {
		t.Fatalf("返回不对: %q %q", u, ext)
	}
	if !sawKey || !sawToken || !sawQuality || !sawSign {
		t.Fatalf("参数缺失 key=%v token=%v quality=%v sign=%v", sawKey, sawToken, sawQuality, sawSign)
	}
}

// 未登录时直接报错，不发请求。
func TestPrivilegedURLRequiresLogin(t *testing.T) {
	p := New(Config{})
	if _, _, err := p.privilegedURL(context.Background(), "abc", "320"); err == nil {
		t.Fatal("未登录应当报错")
	}
}

// 服务端返回 status=0 且无地址时，应带出错误信息。
func TestPrivilegedURLNoURL(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"status":0,"error":"illegal key","error_code":35104}`)
	}))
	defer srv.Close()
	p := New(Config{})
	p.gatewayBase = srv.URL
	p.SetAuth("TOK", "999", "MID")
	if _, _, err := p.privilegedURL(context.Background(), "abc", "320"); err == nil || !strings.Contains(err.Error(), "illegal key") {
		t.Fatalf("错误信息没透传: %v", err)
	}
}

// key = md5(hash + signSalt + appid + mid + userid)，hash 需小写。
func TestPrivSignKey(t *testing.T) {
	hash := "d174cba0884a80f5f8bce2e513e34ac7"
	mid := "62775424640234891713038089276061986693"
	sum := md5.Sum([]byte(hash + signKeySalt + "1005" + mid + "591535521"))
	want := hex.EncodeToString(sum[:])
	if got := privSignKey(hash, mid, "591535521"); got != want {
		t.Fatalf("key = %q, want %q", got, want)
	}
	if privSignKey(hash, mid, "") != privSignKey(hash, mid, "0") {
		t.Fatal("空 userid 应当按 0 处理")
	}
}

// 音质归一化与降档链。
func TestQualityChain(t *testing.T) {
	cases := map[string][]string{
		"":     {"320", "128"},
		"flac": {"flac", "320", "128"},
		"128":  {"128", "320"},
		"high": {"320", "128"},
	}
	for in, want := range cases {
		p := New(Config{Quality: in})
		got := p.qualityChain()
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Fatalf("qualityChain(%q) = %v, want %v", in, got, want)
		}
	}
}

// 登录后 Resolve 优先走 /v5/url，成功就不再碰 tracker。
func TestResolveUsesPrivilegedWhenLoggedIn(t *testing.T) {
	trackerCalled := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v5/url":
			fmt.Fprint(w, `{"status":1,"extName":"mp3","url":["http://fs.kugou.com/priv.mp3"]}`)
		default:
			trackerCalled = true
			fmt.Fprint(w, `{"status":2}`)
		}
	}))
	defer srv.Close()

	p := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/i/v2/") {
			trackerCalled = true
			return
		}
		// fillMetaFromPlayInfo 可能会打到 getSongInfo，这里给个空壳即可
		fmt.Fprint(w, `{"errcode":0,"songName":"x","singerName":"y","timeLength":100}`)
	})
	p.gatewayBase = srv.URL
	p.SetAuth("TOK", "999", "MID")

	tr := modelTrack("hash1")
	if err := p.Resolve(context.Background(), &tr); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if tr.URL != "https://fs.kugou.com/priv.mp3" {
		t.Fatalf("URL = %q", tr.URL)
	}
	if trackerCalled {
		t.Fatal("登录态取成功后不该再打 tracker")
	}
}
