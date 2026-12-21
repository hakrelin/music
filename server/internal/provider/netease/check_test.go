package netease

import (
	"io"
	"net/http"
	"testing"
)

func TestCheckSession(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       error
	}{
		{"active", `{"code":200,"profile":{"userId":123,"vipType":0}}`, nil},
		{"expired", `{"code":301}`, ErrSessionExpired},
		{"anonymous", `{"code":200,"account":null,"profile":null}`, ErrSessionExpired},
		{"incomplete", `{"code":200}`, ErrRenewUnavailable},
		{"unavailable", `{"code":500}`, ErrRenewUnavailable},
		{"verification", `{"code":-462}`, ErrRenewUnavailable},
		{"no profile", `{"code":200,"account":{"id":123},"profile":null}`, ErrRenewUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newMockProvider(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/weapi/w/nuser/account/get" {
					t.Error("unexpected request")
				}
				io.WriteString(w, tc.body)
			})
			p.SetCookie("MUSIC_U=test")
			if err := p.CheckSession(t.Context()); err != tc.want {
				t.Fatalf("got %v, expected %v", err, tc.want)
			}
		})
	}
}
