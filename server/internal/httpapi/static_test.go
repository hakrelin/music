package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestMissingChunkDoesNotServeRoomHTML(t *testing.T) {
	s, handler, _ := newTestServer(t)
	s.static = fstest.MapFS{
		"index.html":         {Data: []byte("room shell")},
		"assets/KtvStage.js": {Data: []byte("loaded()")},
	}
	for _, tc := range []struct {
		path, cache, body string
		status            int
	}{
		{"/assets/KtvStage-old.js", "no-store", "404 page not found\n", http.StatusNotFound},
		{"/assets/KtvStage.js", "public, max-age=31536000, immutable", "loaded()", http.StatusOK},
		{"/room/touhou", "no-cache", "room shell", http.StatusOK},
	} {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if w.Code != tc.status || w.Header().Get("Cache-Control") != tc.cache || w.Body.String() != tc.body {
			t.Errorf("%s: got %d, %q, %q", tc.path, w.Code, w.Header().Get("Cache-Control"), w.Body.String())
		}
	}
}
