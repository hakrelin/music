package hub

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/hakrelin/music/server/internal/model"
	"github.com/hakrelin/music/server/internal/provider"
	"github.com/hakrelin/music/server/internal/provider/demo"
)

type deniedProvider struct{ *demo.Provider }

func (*deniedProvider) Name() string                                { return "wy" }
func (*deniedProvider) Resolve(context.Context, *model.Track) error { return provider.ErrVIPPermission }

func TestVIPEventOnlyOnPlaybackFailure(t *testing.T) {
	for _, tc := range []string{"pick", "auto", "cache", "preload", "import", "refresh", "nextRefresh"} {
		t.Run(tc, func(t *testing.T) {
			var buf bytes.Buffer
			reg := provider.NewRegistry()
			reg.Register(&deniedProvider{demo.New()})
			h := New(Options{Registry: reg, PrimaryProvider: "wy", Logger: slog.New(slog.NewTextHandler(&buf, nil))})
			r, _ := h.CreateRoom("vip", "", false, "")
			tr := model.Track{QueueID: "next", ID: "123", Source: "wy", Name: "A\nB", Artist: "s", Duration: 20}
			r.queue = []model.Track{tr}
			switch tc {
			case "pick":
				r.queue[0].Nick = "private"
				r.doStart()
			case "auto":
				r.queue = append([]model.Track{{QueueID: "prev", ID: "456", Source: "wy"}}, tr)
				r.doAdvance("natural")
			case "cache":
				h.SetCacheCallbacks(nil, func(string, string) (string, bool) { return "https://cache.invalid/song", true })
				r.doStart()
			case "preload":
				h.resolveMedia(context.Background(), &tr, "", false)
			case "import":
				h.checkTrack(context.Background(), "wy", "123")
			case "refresh", "nextRefresh":
				if tc == "nextRefresh" {
					r.queue = append([]model.Track{{QueueID: "prev", ID: "456", Source: "wy"}}, tr)
					r.nextID = tr.QueueID
				}
				c := &Client{hub: h, room: r, send: make(chan []byte, 1)}
				c.handleMediaRefresh(&inMsg{ID: tr.QueueID})
			}
			want := tc == "pick" || tc == "auto" || tc == "refresh"
			origin := "auto"
			if tc == "pick" {
				origin = "pick"
			}
			if (strings.Contains(buf.String(), "msg=vip_playback_denied")) != want || strings.Contains(buf.String(), "private") ||
				(want && !strings.Contains(buf.String(), "source=wy track=123 origin="+origin+" title=A+B artist=s")) {
				t.Fatalf("log=%s", buf.String())
			}
		})
	}
}
