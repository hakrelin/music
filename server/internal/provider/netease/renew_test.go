package netease

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestRenewSession(t *testing.T) {
	const old = "MUSIC_U=old; __csrf=oldcsrf; device=phone; stale=gone"
	for _, tc := range []struct {
		name string
		want error
	}{
		{"success", nil},
		{"expired", ErrSessionExpired},
		{"no token", ErrNoRenewal},
		{"unchanged", ErrSameCredential},
		{"same with ttl", ErrSameCredential},
		{"deleted", ErrCredentialCleared},
		{"rejected", ErrRefreshRejected},
		{"expired after rejection", ErrSessionExpired},
		{"missing code", ErrRenewUnavailable},
		{"different account", ErrAccountMismatch},
		{"network", ErrRenewUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			p := newMockProvider(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/weapi/w/nuser/account/get":
					if tc.name == "expired" || (tc.name == "expired after rejection" && requests.Load() > 0) {
						w.Write([]byte(`{"code":200,"profile":null}`))
						return
					}
					if r.Header.Get("Cookie") != old && tc.name == "different account" {
						w.Write([]byte(`{"code":200,"profile":{"userId":9}}`))
						return
					}
					w.Write([]byte(`{"code":200,"profile":{"userId":7,"vipType":11}}`))
				case "/weapi/login/token/refresh":
					if requests.Add(1) > 1 {
						t.Error("unexpected second refresh")
					}
					if tc.name == "expired" || r.Header.Get("Cookie") != old {
						t.Error("unexpected refresh request")
					}
					switch tc.name {
					case "network":
						http.Error(w, "confidential", 503)
						return
					case "missing code":
						w.Write([]byte(`{}`))
						return
					case "rejected", "expired after rejection":
						w.Write([]byte(`{"code":301,"message":"confidential"}`))
						return
					case "no token":
					case "deleted":
						w.Header().Add("Set-Cookie", "MUSIC_U=new; Max-Age=0")
					case "unchanged":
						w.Header().Add("Set-Cookie", "MUSIC_U=old")
					case "same with ttl":
						w.Header().Add("Set-Cookie", "MUSIC_U=old; Max-Age=86400")
					default:
						w.Header().Add("Set-Cookie", "MUSIC_U=new; HttpOnly")
					}
					w.Header().Add("Set-Cookie", "__csrf=newcsrf")
					w.Header().Add("Set-Cookie", "stale=; Max-Age=0")
					w.Write([]byte(`{"code":200}`))
				default:
					t.Errorf("unexpected path %s", r.URL.Path)
				}
			})
			p.SetCookie(old)
			got, err := p.RenewSession(context.Background(), old)
			if !errors.Is(err, tc.want) || p.Cookie() != old {
				t.Fatalf("unexpected error or live session changed: %v", err)
			}
			if tc.name == "rejected" && (!strings.Contains(err.Error(), "301") || strings.Contains(err.Error(), "confidential")) {
				t.Error("expected safe rejection code")
			}
			if err == nil && got != "MUSIC_U=new; __csrf=newcsrf; device=phone" || err != nil && got != "" {
				t.Error("wrong candidate")
			}
		})
	}
}
