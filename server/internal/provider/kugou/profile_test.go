package kugou

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestAccountProfile(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.URL.Path != "/v3/get_my_info" || r.Header.Get("x-router") != "usercenter.kugou.com" {
			t.Error("wrong user center request")
		}
		switch calls.Add(1) {
		case 1:
			fmt.Fprint(w, `{"status":1,"data":{"nickname":"测试听众","pic":"http://imge.kugou.com/user.jpg"}}`)
		case 2:
			w.WriteHeader(503)
		default:
			fmt.Fprint(w, `{"status":1,"data":{"userid":11,"nickname":"其他用户","pic":"https://imge.kugou.com/other.jpg"}}`)
		}
	}))
	defer server.Close()
	p := New(Config{})
	p.gatewayBase = server.URL
	ctx := t.Context()
	if p.AccountProfile(ctx, "11", false) != (Profile{}) {
		t.Fatal("unexpected anonymous profile")
	}
	p.SetAuth("test", "11", "123")
	got := p.AccountProfile(ctx, "11", false)
	if got.Nickname != "测试听众" || got.Avatar != "https://imge.kugou.com/user.jpg" {
		t.Fatal("missing profile")
	}
	if p.AccountProfile(ctx, "11", false) != got || calls.Load() != 1 {
		t.Fatal("did not reuse profile on reload")
	}
	if p.AccountProfile(ctx, "11", true) != got || calls.Load() != 2 {
		t.Fatal("lost cached profile on service failure")
	}
	p.SetAuth("new", "22", "123")
	if p.AccountProfile(ctx, "22", false) != (Profile{}) {
		t.Fatal("previous account profile leaked")
	}
	if p.rememberProfile("test", "11", got) != (Profile{}) {
		t.Fatal("accepted stale profile after account switch")
	}
}

func TestAvatarURL(t *testing.T) {
	for _, raw := range []string{"", "https://imge.kugou.com.example.org/a.jpg", "https://user@imge.kugou.com/a.jpg", "javascript:alert(1)", "https://imge.kugou.com:8080/image"} {
		if avatarURL(raw) != "" {
			t.Errorf("unexpected avatar URL %q", raw)
		}
	}
	if avatarURL("//imge.kugou.com/{size}/p.jpg") != "https://imge.kugou.com/165/p.jpg" {
		t.Error("invalid avatar size")
	}
}
