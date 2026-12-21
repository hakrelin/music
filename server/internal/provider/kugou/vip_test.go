package kugou

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/hakrelin/music/server/internal/provider"
)

func TestVIPPermission(t *testing.T) {
	const restricted = `{"status":0,"pay_type":3,"error":"需要付费","errcode":0}`
	for _, tc := range []struct {
		name, gateway, mobile string
		fee                   int
		denied, plays         bool
	}{
		{"mobile", "", restricted, 0, true, false},
		{"album", "", restricted, 4, false, false},
		{"auth", `{"error":"无播放权限"}`, "{}", 1, true, false},
		{"bad gateway", "not json", restricted, 1, false, false},
		{"unknown", `{"error":"illegal key"}`, "{}", 1, false, false},
		{"fallback", `{"error":"需要会员"}`, `{"url":"https://audio.invalid/ok"}`, 1, false, true},
		{"free", "", `{"errcode":1,"error":"权限不足"}`, 0, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newTestProvider(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/v5/url" {
					fmt.Fprint(w, tc.gateway)
				} else {
					fmt.Fprint(w, tc.mobile)
				}
			})
			if tc.gateway != "" {
				p.gatewayBase = p.playBase
				p.SetAuth("TEST", "123", "TEST")
			}
			tr := modelTrack("abc")
			tr.Fee = tc.fee
			tr.Cover = "set"
			err := p.Resolve(context.Background(), &tr)
			if errors.Is(err, provider.ErrVIPPermission) != tc.denied || (tr.URL != "") != tc.plays {
				t.Fatalf("url=%q error=%v", tr.URL, err)
			}
		})
	}
}
