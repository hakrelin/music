// Package sharelink handles public playlist share URLs without carrying login cookies.
package sharelink

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var link = regexp.MustCompile(`https?://[^\s<>，。！、【】“”《》]+`)

// Extract accepts a plain ID, a URL or the share text copied by a music app.
func Extract(raw string) string {
	if s := link.FindString(raw); s != "" {
		return strings.TrimRight(s, "）)]},;；")
	}
	return strings.TrimSpace(raw)
}

// Next reads one Location header. The caller must validate each host before fetching it.
func Next(ctx context.Context, client *http.Client, u *url.URL, agent string) (*url.URL, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", agent)
	c := *client
	c.Jar = nil
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 300 || resp.StatusCode >= 400 {
		return nil, http.ErrNoLocation
	}
	return resp.Location()
}
