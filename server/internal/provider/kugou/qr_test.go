package kugou

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// web 签名必须对参数顺序不敏感，且固定输入得到固定输出。
func TestWebSign(t *testing.T) {
	a := map[string]string{"appid": "1001", "plat": "4", "srcappid": "2919"}
	b := map[string]string{"srcappid": "2919", "plat": "4", "appid": "1001"}
	if webSign(a, "") != webSign(b, "") {
		t.Fatal("签名对参数顺序敏感了")
	}
	if len(webSign(a, "")) != 32 {
		t.Fatalf("签名长度 = %d", len(webSign(a, "")))
	}
	// signature 自身不参与计算
	a["signature"] = "deadbeef"
	if webSign(a, "") != webSign(b, "") {
		t.Fatal("signature 被算进签名了")
	}
}

// 出码：解析 qrcode / qrcode_img，并补上 data: 前缀。
func TestQRCreate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/qrcode" {
			t.Fatalf("路径 = %s", r.URL.Path)
		}
		q := r.URL.Query()
		for _, k := range []string{"appid", "type", "plat", "qrcode_txt", "srcappid", "mid", "clientver", "clienttime", "signature", "dfid"} {
			if q.Get(k) == "" {
				t.Fatalf("缺少参数 %s", k)
			}
		}
		if h := r.Header.Get("mid"); h == "" {
			t.Fatal("缺少 mid 请求头")
		}
		fmt.Fprint(w, `{"status":1,"error_code":0,"data":{"qrcode":"KEY123","qrcode_img":"iVBORw0KGgo="}}`)
	}))
	defer srv.Close()

	p := New(Config{})
	p.loginEndPoint = srv.URL
	qr, err := p.QRCreate(context.Background())
	if err != nil {
		t.Fatalf("QRCreate: %v", err)
	}
	if qr.Key != "KEY123" {
		t.Fatalf("key = %q", qr.Key)
	}
	if !strings.HasPrefix(qr.Image, "data:image/png;base64,") {
		t.Fatalf("图片没有补 data URL 前缀: %q", qr.Image)
	}
}

// 轮询：status=4 时把 token/userid 记进 provider。
func TestQRPollConfirmed(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/get_userinfo_qrcode" {
			t.Fatalf("路径 = %s", r.URL.Path)
		}
		if r.URL.Query().Get("qrcode") != "KEY123" {
			t.Fatalf("qrcode = %q", r.URL.Query().Get("qrcode"))
		}
		fmt.Fprint(w, `{"status":1,"error_code":0,"data":{"status":4,"token":"TOKEN-XYZ","userid":123456,"nickname":"kugou-user"}}`)
	}))
	defer srv.Close()

	p := New(Config{})
	p.loginEndPoint = srv.URL
	st, err := p.QRPoll(context.Background(), "KEY123")
	if err != nil {
		t.Fatalf("QRPoll: %v", err)
	}
	if st.Status != 4 || st.Token != "TOKEN-XYZ" || st.UserID != "123456" {
		t.Fatalf("状态不对: %+v", st)
	}
	if p.Token() != "TOKEN-XYZ" || p.UserID() != "123456" {
		t.Fatalf("登录态没记下来: token=%q userid=%q", p.Token(), p.UserID())
	}
}

// 等待中（status=1）不能误判成已登录。
func TestQRPollWaiting(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"status":1,"error_code":0,"data":{"status":1}}`)
	}))
	defer srv.Close()

	p := New(Config{})
	p.loginEndPoint = srv.URL
	st, err := p.QRPoll(context.Background(), "KEY")
	if err != nil {
		t.Fatalf("QRPoll: %v", err)
	}
	if st.Status != 1 || p.Token() != "" {
		t.Fatalf("等待态处理不对: %+v token=%q", st, p.Token())
	}
}

// 空 key 直接报错，不发请求。
func TestQRPollEmptyKey(t *testing.T) {
	p := New(Config{})
	if _, err := p.QRPoll(context.Background(), "  "); err == nil {
		t.Fatal("空 key 应当报错")
	}
}

// 登录后取址请求要带上 token / userid。
func TestResolveSendsAuthWhenLoggedIn(t *testing.T) {
	var gotToken, gotUserID string
	p := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/app/i/getSongInfo.php":
			gotToken = r.URL.Query().Get("token")
			gotUserID = r.URL.Query().Get("userid")
			fmt.Fprint(w, `{"errcode":0,"url":"http://fs.kugou.com/a.mp3","timeLength":100,"songName":"x","singerName":"y"}`)
		default:
			t.Fatalf("意外路径 %s", r.URL.Path)
		}
	})
	p.SetAuth("TOKEN-1", "999", "")
	tr := modelTrack("hash1")
	if err := p.Resolve(context.Background(), &tr); err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if gotToken != "TOKEN-1" || gotUserID != "999" {
		t.Fatalf("取址没带登录态: token=%q userid=%q", gotToken, gotUserID)
	}
}
