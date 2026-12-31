package kugou

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

type shortLinkTransport struct{ target *url.URL }

func (tr shortLinkTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Host == "t1.kugou.com" {
		req = req.Clone(req.Context())
		req.URL.Scheme, req.URL.Host = tr.target.Scheme, tr.target.Host
	}
	return http.DefaultTransport.RoundTrip(req)
}

func mockShortLink(p *Provider, srv *httptest.Server) {
	u, _ := url.Parse(srv.URL)
	p.client.Transport = shortLinkTransport{u}
}

// 分享短链 → 302 到普通歌单页 → 解析出 specialid 并取到曲目。
func TestPlaylistResolvesShortLink(t *testing.T) {
	songs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/special/song" {
			t.Fatalf("意外路径 %s", r.URL.Path)
		}
		if r.URL.Query().Get("specialid") != "8525700" {
			t.Fatalf("specialid = %q", r.URL.Query().Get("specialid"))
		}
		fmt.Fprint(w, `{"status":1,"data":{"total":1,"info":[
          {"filename":"浅影阿 - 牡丹亭","hash":"E3DDA5DFCDC44BCF146E2BDC3916779A","duration":180}]}}`)
	}))
	defer songs.Close()

	// 短链服务：/abc → 302 到 www.kugou.com/yy/special/single/8525700.html
	short := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://www.kugou.com/yy/special/single/8525700.html", http.StatusFound)
	}))
	defer short.Close()

	p := New(Config{})
	p.mobileBase = songs.URL

	mockShortLink(p, short)
	pl, tracks, err := p.Playlist(context.Background(), "https://t1.kugou.com/abc")
	if err != nil {
		t.Fatalf("Playlist: %v", err)
	}
	if pl.ID != "8525700" || len(tracks) != 1 || tracks[0].Name != "牡丹亭" {
		t.Fatalf("解析结果不对: %+v %+v", pl, tracks)
	}
}

// 短链落到精选集：跟 302 拿到 gid 后走 gateway 取曲目。
func TestPlaylistShortLinkToCollection(t *testing.T) {
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("global_collection_id") != "collection_3_591535521_253_0" {
			t.Fatalf("gid = %q", r.URL.Query().Get("global_collection_id"))
		}
		fmt.Fprint(w, `{"status":1,"data":{"count":1,"list_info":{"name":"东方project"},
          "songs":[{"name":"凋叶棕 - Insert Coin","hash":"66CB3CAB25AEBB4148C20364299482D8",
                    "timelen":189074,"singerinfo":[{"name":"凋叶棕"}]}]}}`)
	}))
	defer gw.Close()

	short := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://m.kugou.com/share/zlist.html?global_collection_id=collection_3_591535521_253_0&listid=253", http.StatusFound)
	}))
	defer short.Close()

	p := New(Config{})
	p.gatewayBase = gw.URL
	mockShortLink(p, short)
	pl, tracks, err := p.Playlist(context.Background(), "https://t1.kugou.com/1eVt1e9G8V2")
	if err != nil {
		t.Fatalf("Playlist: %v", err)
	}
	if pl.Name != "东方project" || len(tracks) != 1 || tracks[0].Artist != "凋叶棕" {
		t.Fatalf("结果不对: %+v %+v", pl, tracks)
	}
}

// 直接贴精选集 ID/链接：走 gateway pubsongs 取曲目（不再报错）。
func TestPlaylistAcceptsCollectionStrings(t *testing.T) {
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"status":1,"data":{"count":1,"list_info":{"name":"东方project"},
          "songs":[{"name":"凋叶棕 - Insert Seed","hash":"66CB3CAB25AEBB4148C20364299482D8",
                    "timelen":100000,"singerinfo":[{"name":"凋叶棕"}]}]}}`)
	}))
	defer gw.Close()

	p := New(Config{})
	p.gatewayBase = gw.URL
	for _, in := range []string{
		"collection_3_591535521_253_0",
		"https://m.kugou.com/plist/list/collection_3_591535521_253_0?json=true",
	} {
		pl, tracks, err := p.Playlist(context.Background(), in)
		if err != nil {
			t.Fatalf("%q → 错误 %v", in, err)
		}
		if pl.Name != "东方project" || len(tracks) != 1 {
			t.Fatalf("%q → 结果不对: %+v %+v", in, pl, tracks)
		}
	}
}

// collectionGID 不能把 query 参数名 global_collection_id 当成 ID。
func TestCollectionGIDIgnoresParamName(t *testing.T) {
	cases := map[string]string{
		"collection_3_591535521_253_0": "collection_3_591535521_253_0",
		"https://m.kugou.com/share/zlist.html?global_collection_id=collection_3_591535521_253_0&listid=253": "collection_3_591535521_253_0",
		"global_collection_id=collection_id": "",
		"8525700":                            "",
	}
	for in, want := range cases {
		if got := collectionGID(in); got != want {
			t.Fatalf("collectionGID(%q) = %q, want %q", in, got, want)
		}
	}
}

// 不认识的链接给出可操作提示，而不是「ID 不合法」。
func TestPlaylistUnknownLinkHint(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html>nope</html>")
	}))
	defer srv.Close()

	p := New(Config{})
	mockShortLink(p, srv)
	_, _, err := p.Playlist(context.Background(), "https://t1.kugou.com/whatever")
	if err == nil || !strings.Contains(err.Error(), "没找到歌单 ID") {
		t.Fatalf("提示不对: %v", err)
	}
}

// 纯数字 ID 与普通歌单链接都能直接解析。
func TestResolvePlaylistIDForms(t *testing.T) {
	p := New(Config{})
	cases := map[string]string{
		"8525700": "8525700",
		"https://www.kugou.com/songlist/gcid_3zi4luitzfz082/":                "collection_3_952334034_15_0",
		"分享歌单 https://www.kugou.com/songlist/gcid_3zfk6p10z4z0cf?from=1 快来听": "collection_3_818128535_4_0",
		"gcid_3zi4luitzfz082": "collection_3_952334034_15_0",
		"https://www.kugou.com/yy/special/single/8525700.html":   "8525700",
		"https://m.kugou.com/plist/list/123456?json=true":        "123456",
		"http://www.kugou.com/yy/special/single/539039.html?x=1": "539039",
	}
	for in, want := range cases {
		got, err := p.resolvePlaylistID(context.Background(), in)
		if err != nil {
			t.Fatalf("%q → 错误 %v", in, err)
		}
		if got != want {
			t.Fatalf("%q → %q, want %q", in, got, want)
		}
	}
}

func TestWebCollectionLink(t *testing.T) {
	short := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://www.kugou.com/songlist/gcid_3zi4luitzfz082/", http.StatusFound)
	}))
	defer short.Close()
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("global_collection_id") != "collection_3_952334034_15_0" {
			t.Error("wrong collection")
		}
		fmt.Fprint(w, `{"status":1,"data":{"count":1,"songs":[{"name":"演示","hash":"abc"}]}}`)
	}))
	defer gw.Close()
	p := New(Config{})
	mockShortLink(p, short)
	p.gatewayBase = gw.URL
	_, tracks, err := p.Playlist(context.Background(), "https://t1.kugou.com/example")
	if err != nil || len(tracks) != 1 || tracks[0].Source != "kg" {
		t.Fatalf("playlist: %v, %v", tracks, err)
	}
	for _, raw := range []string{"gcid_3zi4luitzfz082oops", "https://www.kugou.com/songlist/gcid_bad/", "https://notkugou.com/songlist/gcid_3zi4luitzfz082/"} {
		if _, err := p.resolvePlaylistID(context.Background(), raw); err == nil {
			t.Errorf("accepted %q", raw)
		}
	}
}
