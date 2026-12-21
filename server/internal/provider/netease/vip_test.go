package netease

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/hakrelin/music/server/internal/model"
	"github.com/hakrelin/music/server/internal/provider"
)

func TestVIPPermission(t *testing.T) {
	const denied = `{"code":200,"data":[{"url":null,"fee":1,"code":-110}]}`
	for _, tc := range []struct {
		name, first, second string
		fee                 int
		denied, plays       bool
	}{
		{"anonymous", denied, denied, 0, true, false},
		{"login", `{"code":301}`, `{"code":301}`, 1, true, false},
		{"album", denied, `{"code":200,"data":[{"code":-110,"fee":4}]}`, 1, false, false},
		{"unavailable", denied, `{"code":200,"data":[{"code":404,"fee":1}]}`, 1, false, false},
		{"fallback", denied, `{"code":200,"data":[{"url":"https://audio.invalid/ok","br":128000}]}`, 1, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				if calls.Add(1) == 1 {
					fmt.Fprint(w, tc.first)
				} else {
					fmt.Fprint(w, tc.second)
				}
			}))
			defer srv.Close()
			p := New(Config{})
			p.baseURL = srv.URL
			track := model.Track{ID: "123", Fee: tc.fee}
			err := p.ResolveFresh(context.Background(), &track, false)
			if errors.Is(err, provider.ErrVIPPermission) != tc.denied || (track.URL != "") != tc.plays || calls.Load() != 2 {
				t.Fatalf("url=%q calls=%d error=%v", track.URL, calls.Load(), err)
			}
		})
	}
}
