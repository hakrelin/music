package hub

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

// Only the loopback LiveKit instance receives server API calls.
const mediaOrigin = "http://127.0.0.1:7880"

type KTVService struct {
	disabled atomic.Bool
	owner    atomic.Pointer[Room]
	key      string
	secret   []byte
}

func NewKTVService(key, secret string) (*KTVService, error) {
	if key == "" && secret == "" {
		return nil, nil
	}
	if key == "" || len(secret) < 32 {
		return nil, errors.New("KTV 需要完整的 LiveKit 服务凭据")
	}
	return &KTVService{key: key, secret: []byte(secret)}, nil
}

func (s *KTVService) sign(identity string, grant map[string]any) (string, error) {
	now := time.Now()
	return jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"iss": s.key, "sub": identity, "nbf": now.Unix() - 5, "exp": now.Unix() + 60, "video": grant,
	}).SignedString(s.secret)
}

func (s *KTVService) ticketLocked(c *Client, req string, k *ktvStage, singer bool) {
	grant := map[string]any{"room": k.stream, "roomJoin": true, "canSubscribe": !singer, "canPublish": singer, "canPublishData": false}
	if singer {
		grant["canPublishSources"] = []string{"microphone"}
	}
	token, err := s.sign(k.members[c], grant)
	if err != nil {
		c.sendErrorCode("ktv", "语音授权失败", req)
		return
	}
	c.sendJSON(map[string]string{"t": "ktv.ticket", "req": req, "token": token, "stream": k.stream})
}

// On self-hosted LiveKit a JWT may still be valid after an eviction. Check
// current room membership again at the signaling boundary on each reconnect.
func (s *KTVService) allowed(raw string) bool {
	r := s.owner.Load()
	if s.disabled.Load() || r == nil || len(raw) > 8192 {
		return false
	}
	claims := struct {
		jwt.RegisteredClaims
		Video struct {
			Room    string `json:"room"`
			Join    bool   `json:"roomJoin"`
			Publish bool   `json:"canPublish"`
		} `json:"video"`
	}{}
	_, err := jwt.ParseWithClaims(raw, &claims, func(t *jwt.Token) (any, error) { return s.secret, nil }, jwt.WithValidMethods([]string{"HS256"}), jwt.WithIssuer(s.key), jwt.WithExpirationRequired())
	if err != nil || !claims.Video.Join || claims.Subject == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	k := r.ktv
	if k == nil || k.stream == "" || claims.Video.Room != k.stream || len(k.line) == 0 {
		return false
	}
	for c, id := range k.members {
		if id == claims.Subject {
			return (c == k.line[0]) == claims.Video.Publish
		}
	}
	return false
}

func (s *KTVService) Handler(next http.Handler) http.Handler {
	if s == nil {
		return next
	}
	u, _ := url.Parse(mediaOrigin)
	proxy := httputil.NewSingleHostReverseProxy(u)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/rtc" && !strings.HasPrefix(r.URL.Path, "/rtc/") {
			next.ServeHTTP(w, r)
			return
		}
		if r.Method != "GET" || !s.allowed(r.URL.Query().Get("access_token")) {
			http.Error(w, "KTV session expired", http.StatusUnauthorized)
			return
		}
		r.Header.Del("Cookie")
		r.Header.Del("Authorization")
		proxy.ServeHTTP(w, r)
	})
}

func (s *KTVService) retire(stream, identity string) {
	method := "DeleteRoom"
	body := map[string]string{"room": stream}
	grant := map[string]any{"roomCreate": true}
	if identity != "" {
		method = "RemoveParticipant"
		body["identity"] = identity
		grant = map[string]any{"roomAdmin": true, "room": stream}
	}
	token, err := s.sign("", grant)
	if err != nil {
		return
	}
	raw, _ := json.Marshal(body)
	client := http.Client{Timeout: 4 * time.Second}
	for i := 0; i < 2; i++ {
		req, _ := http.NewRequest("POST", mediaOrigin+"/twirp/livekit.RoomService/"+method, bytes.NewReader(raw))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err == nil {
			io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
			resp.Body.Close()
			if resp.StatusCode == 200 || resp.StatusCode == 404 {
				return
			}
		}
		time.Sleep(400 * time.Millisecond)
	}
}
