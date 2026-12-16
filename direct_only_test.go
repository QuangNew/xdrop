package main

import (
	"encoding/json"
	"net/http"
	"testing"
)

func TestDirectOnlyDoesNotServeMedia(t *testing.T) {
	t.Setenv("XDROP_DIRECT_ONLY", "1")
	s := newServer()
	var requests int
	s.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.Host != "api.fxtwitter.com" {
			t.Fatalf("unexpected upstream %s", r.URL.Host)
		}
		return response(http.StatusOK, example), nil
	})
	h := s.handler()
	w := call(h, "/api/posts/123")
	var post struct {
		DirectOnly bool    `json:"directOnly"`
		Media      []media `json:"media"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &post) != nil ||
		!post.DirectOnly || len(post.Media) == 0 || post.Media[0].Options[0].URL == "" {
		t.Fatalf("unexpected API reply: %d %s", w.Code, w.Body.String())
	}
	w = call(h, "/download/123/1/1080")
	if w.Code != http.StatusNotFound || requests != 1 {
		t.Fatalf("download must not call upstream: status=%d requests=%d", w.Code, requests)
	}
}
