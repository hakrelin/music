package kugou

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// buildKRC 造一个 KRC 响应体：krc1 + XOR + zlib 压缩 + base64。
func buildKRC(t *testing.T, text string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	if _, err := zw.Write([]byte(text)); err != nil {
		t.Fatalf("zlib 写入: %v", err)
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("zlib 关闭: %v", err)
	}
	raw := append([]byte("krc1"), buf.Bytes()...)
	for i := range raw[4:] {
		raw[4+i] ^= krcXorKey[i%len(krcXorKey)]
	}
	return base64.StdEncoding.EncodeToString(raw)
}

// 翻译 JSON：content[0].type=1 的 lyricContent 与正文行一一对应。
func buildLanguage(t *testing.T, rows []string) string {
	t.Helper()
	lc := make([][]string, 0, len(rows))
	for _, r := range rows {
		lc = append(lc, []string{r})
	}
	payload := map[string]any{
		"version": 1,
		"content": []map[string]any{
			{"type": 0, "lyricContent": [][]string{{"romaji"}}},
			{"type": 1, "lyricContent": lc},
		},
	}
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("json: %v", err)
	}
	return base64.StdEncoding.EncodeToString(b)
}

func TestDecodeKRCAndParseWithTranslation(t *testing.T) {
	text := strings.Join([]string{
		"[ti:Flower of Life]",
		"[ar:陽花]",
		"[offset:0]",
		"[language:" + buildLanguage(t, []string{"", "作词:capo", "天空、大地、太阳、风"}) + "]",
		"[0,660]<0,66,0>Flower<66,66,0> <132,66,0>of<198,66,0> <264,66,0>Life",
		"[660,660]<0,165,0>作<165,165,0>詞<330,165,0>:<495,165,0>capo",
		"[1990,3450]<0,180,0>the <180,170,0>sky, <1080,170,0>the <1250,60,0>earth,",
	}, "\n")

	got, err := decodeKRC(buildKRC(t, text))
	if err != nil {
		t.Fatalf("decodeKRC: %v", err)
	}
	if got != text {
		t.Fatalf("解密结果不一致:\n%q\n%q", got, text)
	}

	lrc, trans := parseKRC(got)
	if !strings.Contains(lrc, "[00:00.00]Flower of Life") {
		t.Fatalf("LRC 第一行不对:\n%s", lrc)
	}
	if !strings.Contains(lrc, "[00:01.99]the sky, the earth,") {
		t.Fatalf("LRC 正文不对:\n%s", lrc)
	}
	if strings.Contains(lrc, "[ti:") || strings.Contains(lrc, "[language:") {
		t.Fatalf("LRC 里混进了元数据/翻译头:\n%s", lrc)
	}
	// 翻译从第二行开始（第一行是空串）
	if strings.Contains(trans, "[00:00.00]") {
		t.Fatalf("空翻译不该输出:\n%s", trans)
	}
	if !strings.Contains(trans, "[00:00.66]作词:capo") {
		t.Fatalf("翻译行不对:\n%s", trans)
	}
	if !strings.Contains(trans, "[00:01.99]天空、大地、太阳、风") {
		t.Fatalf("第三行翻译不对:\n%s", trans)
	}
}

// KRC 拿不到时退回纯 LRC。
func TestLyricFullFallsBackToLRC(t *testing.T) {
	lrcText := "[ti:x]\n[00:01.00]hello\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/search":
			fmt.Fprint(w, `{"status":200,"candidates":[{"id":1,"accesskey":"K"}]}`)
		case r.URL.Path == "/download":
			if r.URL.Query().Get("fmt") == "krc" {
				fmt.Fprint(w, `{"status":200,"content":""}`) // 没有 KRC
				return
			}
			fmt.Fprintf(w, `{"status":200,"content":%q}`, base64.StdEncoding.EncodeToString([]byte(lrcText)))
		default:
			t.Fatalf("意外路径 %s", r.URL.Path)
		}
	}))
	defer srv.Close()

	p := New(Config{})
	p.lyricBase = srv.URL
	p.lyricCdn = srv.URL
	res, err := p.LyricFull(context.Background(), "hash")
	if err != nil {
		t.Fatalf("LyricFull: %v", err)
	}
	if !strings.Contains(res.Lrc, "hello") || res.Trans != "" {
		t.Fatalf("回落结果不对: %+v", res)
	}
}

// Lyric() 仍然只返回 LRC 文本（兼容旧调用）。
func TestLyricReturnsLRCOnly(t *testing.T) {
	text := "[0,500]<0,10,0>hi"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/search":
			fmt.Fprint(w, `{"status":200,"candidates":[{"id":1,"accesskey":"K"}]}`)
		case r.URL.Path == "/download":
			fmt.Fprintf(w, `{"status":200,"content":%q}`, buildKRC(t, text))
		}
	}))
	defer srv.Close()

	p := New(Config{})
	p.lyricBase = srv.URL
	p.lyricCdn = srv.URL
	lrc, err := p.Lyric(context.Background(), "hash")
	if err != nil {
		t.Fatalf("Lyric: %v", err)
	}
	if !strings.Contains(lrc, "hi") {
		t.Fatalf("歌词不对: %q", lrc)
	}
}

// 语言表只取 type=1（翻译），忽略 type=0（罗马音）。
func TestParseKRCLanguagePicksTranslation(t *testing.T) {
	rows := parseKRCLanguage(buildLanguage(t, []string{"a", "b"}))
	if len(rows) != 2 || rows[0] != "a" || rows[1] != "b" {
		t.Fatalf("翻译行 = %v", rows)
	}
}

func TestLRCStamp(t *testing.T) {
	cases := map[int]string{
		0:      "[00:00.00]",
		660:    "[00:00.66]",
		1990:   "[00:01.99]",
		61000:  "[01:01.00]",
		359999: "[05:59.99]",
	}
	for ms, want := range cases {
		if got := lrcStamp(ms); got != want {
			t.Fatalf("lrcStamp(%d) = %q, want %q", ms, got, want)
		}
	}
}
