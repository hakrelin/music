package httpapi

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/hakrelin/music/server/internal/config"
	"github.com/hakrelin/music/server/internal/provider/netease"
)

func TestNeteaseRenewal(t *testing.T) {
	const endpoint = "/api/admin/netease/renewal"
	const save = "/api/admin/config/netease"
	for _, name := range []string{"success", "stale", "network", "disk", "override", "clear", "unchanged"} {
		t.Run(name, func(t *testing.T) {
			s, h, path := newTestServer(t)
			enable := map[string]bool{"enabled": true}
			if doJSON(t, h, "POST", endpoint, enable).Code != 401 {
				t.Fatal("missing admin check")
			}
			auth := doJSON(t, h, "POST", "/api/admin/login", map[string]string{"password": "root-secret"}).Result().Cookies()
			post := func(route string, body any, want int) {
				t.Helper()
				if rec := doJSON(t, h, "POST", route, body, auth...); rec.Code != want {
					t.Fatalf("status: %d", rec.Code)
				}
			}
			post(endpoint, enable, 400)
			post(save, map[string]string{"cookie": "MUSIC_U=old"}, 200)
			never := func(context.Context, string) (string, error) { t.Fatal("unexpected renewal"); return "", nil }
			s.renewIfDue(t.Context(), never)
			if name == "override" {
				s.meta.EnvOverrides = []string{"MUSIC_NETEASE_COOKIE"}
				post(endpoint, enable, 409)
				return
			}
			post(endpoint, enable, 200)
			want := "MUSIC_U=old"
			s.renewIfDue(t.Context(), func(ctx context.Context, cookie string) (string, error) {
				if cookie != want {
					t.Fatal("wrong cookie")
				}
				s.renewIfDue(ctx, never)
				switch name {
				case "network":
					return "", netease.ErrRenewUnavailable
				case "unchanged":
					return "", netease.ErrSameCredential
				case "disk":
					if err := os.Rename(path, path+".original"); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(path, 0700); err != nil {
						t.Fatal(err)
					}
				case "stale":
					want = "MUSIC_U=manual"
					post(save, map[string]string{"cookie": want}, 200)
				case "clear":
					want = ""
					post(save, map[string]bool{"clear": true}, 200)
				case "success":
					want = "MUSIC_U=new"
				}
				return "MUSIC_U=new", nil
			})
			if name == "disk" {
				if !s.wyRenew.Failed {
					t.Fatal("expected save failure")
				}
				path += ".original"
			}
			sec, _, err := config.LoadSecrets(path)
			if err != nil || sec.Netease.Cookie == nil || *sec.Netease.Cookie != want || s.cfg.NeteaseCookie != want || s.netease.Cookie() != want {
				t.Fatal("session persistence mismatch")
			}
			if name == "success" && (!sec.Netease.AutoRenew || sec.Netease.RenewedAt == 0) {
				t.Fatal("missing renewal record")
			}
			if name == "clear" && sec.Netease.AutoRenew {
				t.Fatal("still enabled after logout")
			}
			if name == "unchanged" {
				result := sec.Netease.LastRenewal
				if result.Failed || !result.Unchanged || sec.Netease.RenewedAt != 0 || result.AttemptedAt == 0 || result.Next-result.AttemptedAt != 43200 {
					t.Fatalf("unexpected unchanged record: %#v", result)
				}
				restarted := New(Options{Config: s.cfg, Meta: config.Meta{Secrets: sec, SecretsPath: path}})
				restarted.renewIfDue(t.Context(), never)
			}
			if name == "network" && (time.Until(time.Unix(s.wyRenew.Next, 0)) > time.Hour || !s.wyRenew.Failed) {
				t.Fatal("expected retry")
			}
			if name != "stale" {
				s.renewIfDue(t.Context(), never)
			}
			rec := doJSON(t, h, "GET", endpoint, nil, auth...)
			if rec.Code != 200 || strings.Contains(rec.Body.String(), "MUSIC_U=") {
				t.Fatal("unsafe response")
			}
		})
	}
}
