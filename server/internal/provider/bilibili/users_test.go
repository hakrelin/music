package bilibili

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSearchUsersAndPublicFavorites(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		switch r.URL.Path {
		case "/x/web-interface/wbi/search/type":
			if q.Get("keyword") != "茶会" || q.Get("search_type") != "bili_user" || q.Get("page") != "2" || q.Get("page_size") != "10" {
				t.Errorf("wrong search parameters: %v", q)
			}
			fmt.Fprint(w, `{"code":0,"data":{"numResults":31,"result":[
 {"mid":42,"uname":"<em>茶会</em> &amp; 音乐","upic":"//i0.hdslb.com/a.jpg"},
 {"mid":42,"uname":"重复"},{"mid":0,"uname":"无效"},{"mid":99,"uname":"茶会"}]}}`)
		case "/x/v3/fav/folder/created/list-all":
			if r.Header.Get("Cookie") != "" || q.Get("up_mid") != "42" {
				t.Error("expected anonymous folder request for UID 42")
			}
			fmt.Fprint(w, `{"code":0,"data":{"list":[
 {"mid":42,"id":12345,"fid":456,"title":"午后 &amp; 茶","attr":22,"media_count":8},
 {"mid":42,"id":12346,"title":"私密","attr":23},
 {"mid":43,"id":12347,"title":"其他用户","attr":22}],"season":[{"id":99,"title":"合集"}]}}`)
		default:
			t.Errorf("unexpected endpoint %s", r.URL.Path)
		}
	}))
	defer srv.Close()
	p := New(Config{UseLogin: true, Cookie: "SESSDATA=test; buvid3=demo; buvid4=demo"})
	p.apiBase = srv.URL
	p.wbiMixin = "test"
	p.wbiExp = time.Now().Add(time.Hour)
	ctx := context.Background()
	users, total, err := p.SearchUsers(ctx, " 茶会 ", 2, 10)
	if err != nil || total != 31 || len(users) != 2 || users[0].Nick != "茶会 & 音乐" || users[0].ID != "42" || users[0].Avatar != "https://i0.hdslb.com/a.jpg" {
		t.Fatalf("unexpected users %v, %d, %v", users, total, err)
	}
	folders, err := p.UserPlaylists(ctx, users[0].ID)
	if err != nil || len(folders) != 1 || folders[0].ID != "ml12345" || folders[0].Count != 8 || folders[0].Name != "午后 & 茶" {
		t.Fatalf("unexpected folders %v, %v", folders, err)
	}
	for _, uid := range []string{"", "-1", "0", "42&up_mid=43", "bad"} {
		if _, err := p.UserPlaylists(ctx, uid); err == nil {
			t.Errorf("invalid uid %q accepted", uid)
		}
	}
}

func TestPublicFavoritesEmptyAndError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("up_mid") == "2" {
			fmt.Fprint(w, `{"code":0,"data":null}`)
			return
		}
		fmt.Fprint(w, `{"code":-412,"data":null}`)
	}))
	defer srv.Close()
	p := New(Config{})
	p.apiBase = srv.URL
	if l, err := p.UserPlaylists(context.Background(), "2"); err != nil || len(l) != 0 {
		t.Fatalf("expected empty folders: %v %v", l, err)
	}
	if _, err := p.UserPlaylists(context.Background(), "3"); err == nil {
		t.Error("upstream failure should not appear as empty folders")
	}
}
