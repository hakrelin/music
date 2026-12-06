package kugou

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/hakrelin/music/server/internal/provider"
)

// 酷狗歌词：LRC（纯文本）与 KRC（逐字 + 内嵌翻译）。
//
// KRC 文件结构（社区文档 + 实测一致）：
//
//	krc1 头（4 字节） → 去掉
//	其余字节逐位 XOR（16 字节固定 key）
//	zlib 解压 → UTF-8 文本
//
// 文本里：
//
//	[ti:..] [ar:..] [al:..] [offset:0]   ← 元数据
//	[language:<base64 JSON>]             ← 翻译/罗马音（content[].type：0 罗马音，1 翻译）
//	[1990,3450]<0,180,0>the <180,170,0>sky, …   ← 正文：起始ms,时长ms + 逐字标签
var (
	krcXorKey = []byte{64, 71, 97, 119, 94, 50, 116, 71, 81, 54, 49, 45, 206, 210, 110, 105}
	krcBody   = regexp.MustCompile(`^\[(\d+),(\d+)\](.*)$`)
	krcWord   = regexp.MustCompile(`<\d+,\d+,\d+>([^<]*)`)
)

// LyricFull 返回 LRC 与翻译（有的话）。翻译来自 KRC 的 [language:] 头；
// 拿不到 KRC 就退回纯 LRC，Trans 为空。
func (p *Provider) LyricFull(ctx context.Context, id string) (provider.LyricResult, error) {
	hash := strings.TrimSpace(id)
	if hash == "" {
		return provider.LyricResult{}, fmt.Errorf("酷狗曲目缺少 hash")
	}
	cand, err := p.lyricCandidate(ctx, hash)
	if err != nil {
		return provider.LyricResult{}, err
	}
	// 先按 KRC 取：既有正文也能拿到翻译
	if raw, err := p.lyricDownload(ctx, cand, "krc"); err == nil && raw != "" {
		if text, derr := decodeKRC(raw); derr == nil {
			lrc, trans := parseKRC(text)
			if strings.TrimSpace(lrc) != "" {
				return provider.LyricResult{Lrc: lrc, Trans: trans}, nil
			}
		}
	}
	// 退回纯 LRC
	raw, err := p.lyricDownload(ctx, cand, "lrc")
	if err != nil {
		return provider.LyricResult{}, err
	}
	data, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return provider.LyricResult{}, fmt.Errorf("酷狗歌词解码失败: %w", err)
	}
	lrc := strings.TrimPrefix(string(data), "\ufeff")
	return provider.LyricResult{Lrc: strings.TrimSpace(lrc)}, nil
}

type lyricCandidate struct {
	id        string
	accessKey string
}

func (p *Provider) lyricCandidate(ctx context.Context, hash string) (lyricCandidate, error) {
	u := fmt.Sprintf("%s/search?ver=1&man=yes&client=mobi&keyword=&duration=&hash=%s",
		p.lyricBase, url.QueryEscape(hash))
	var resp lyricSearchResp
	if err := p.getJSON(ctx, u, &resp); err != nil {
		return lyricCandidate{}, err
	}
	for _, c := range resp.Candidates {
		id := strings.TrimSpace(string(c.ID))
		key := strings.TrimSpace(c.AccessKey)
		if id != "" && key != "" {
			return lyricCandidate{id: id, accessKey: key}, nil
		}
	}
	return lyricCandidate{}, fmt.Errorf("酷狗没有该曲目的歌词")
}

// lyricDownload 取 base64 内容（fmt 为 lrc 或 krc）。
func (p *Provider) lyricDownload(ctx context.Context, c lyricCandidate, format string) (string, error) {
	u := fmt.Sprintf("%s/download?ver=1&client=pc&id=%s&accesskey=%s&fmt=%s&charset=utf8",
		p.lyricCdn, url.QueryEscape(c.id), url.QueryEscape(c.accessKey), format)
	var resp lyricDownloadResp
	if err := p.getJSON(ctx, u, &resp); err != nil {
		return "", err
	}
	if strings.TrimSpace(resp.Content) == "" {
		return "", fmt.Errorf("酷狗歌词内容为空")
	}
	return resp.Content, nil
}

// decodeKRC 解开 KRC：去头 → XOR → zlib。
func decodeKRC(b64 string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return "", fmt.Errorf("KRC base64 解码失败: %w", err)
	}
	if bytes.HasPrefix(raw, []byte("krc1")) {
		raw = raw[4:]
	}
	buf := make([]byte, len(raw))
	for i := range raw {
		buf[i] = raw[i] ^ krcXorKey[i%len(krcXorKey)]
	}
	zr, err := zlib.NewReader(bytes.NewReader(buf))
	if err != nil {
		return "", fmt.Errorf("KRC 解压失败: %w", err)
	}
	defer zr.Close()
	out, err := io.ReadAll(zr)
	if err != nil {
		return "", fmt.Errorf("KRC 读取失败: %w", err)
	}
	return string(out), nil
}

// parseKRC 把 KRC 文本转成「标准 LRC + 翻译 LRC」。
//
// 正文行 [起始ms,时长ms]<逐字标签>… 里的逐字标签按顺序拼起来就是这一行的歌词；
// [language:] 里的 content[].lyricContent 是逐行翻译数组，与正文行一一对应。
func parseKRC(text string) (lrc, trans string) {
	var lrcB, transB strings.Builder
	var translations []string
	offset := 0

	lines := strings.Split(text, "\n")
	// 第一遍：取翻译表与 offset
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[language:") && strings.HasSuffix(line, "]") {
			translations = parseKRCLanguage(line[len("[language:") : len(line)-1])
			continue
		}
		if strings.HasPrefix(line, "[offset:") && strings.HasSuffix(line, "]") {
			if v, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(line, "[offset:"), "]")); err == nil {
				offset = v
			}
		}
	}
	// 第二遍：正文
	idx := 0
	for _, line := range lines {
		line = strings.TrimSpace(line)
		m := krcBody.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		startMs, err := strconv.Atoi(m[1])
		if err != nil {
			continue
		}
		if offset != 0 {
			startMs += offset
			if startMs < 0 {
				startMs = 0
			}
		}
		var textB strings.Builder
		for _, w := range krcWord.FindAllStringSubmatch(m[3], -1) {
			textB.WriteString(w[1])
		}
		content := strings.TrimSpace(textB.String())
		if content == "" {
			continue
		}
		stamp := lrcStamp(startMs)
		lrcB.WriteString(stamp)
		lrcB.WriteString(content)
		lrcB.WriteString("\n")
		if idx < len(translations) {
			if t := strings.TrimSpace(translations[idx]); t != "" {
				transB.WriteString(stamp)
				transB.WriteString(t)
				transB.WriteString("\n")
			}
		}
		idx++
	}
	return strings.TrimRight(lrcB.String(), "\n"), strings.TrimRight(transB.String(), "\n")
}

// parseKRCLanguage 解 [language:...] 里的 base64 JSON，返回按行排列的翻译（type=1）。
func parseKRCLanguage(b64 string) []string {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(b64))
	if err != nil {
		return nil
	}
	var payload struct {
		Content []struct {
			Type         int        `json:"type"`
			LyricContent [][]string `json:"lyricContent"`
		} `json:"content"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil
	}
	for _, item := range payload.Content {
		if item.Type != 1 { // 1 = 翻译；0 = 罗马音
			continue
		}
		out := make([]string, 0, len(item.LyricContent))
		for _, row := range item.LyricContent {
			if len(row) > 0 {
				out = append(out, row[0])
			} else {
				out = append(out, "")
			}
		}
		return out
	}
	return nil
}

// lrcStamp 把毫秒转成 [mm:ss.xx]。
func lrcStamp(ms int) string {
	if ms < 0 {
		ms = 0
	}
	m := ms / 60000
	s := (ms % 60000) / 1000
	cs := (ms % 1000) / 10
	return fmt.Sprintf("[%02d:%02d.%02d]", m, s, cs)
}
