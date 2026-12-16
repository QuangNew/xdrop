package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (fn roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }

func response(code int, content string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(content))}
}

func call(h http.Handler, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

const example = `{"code":200,"tweet":{"id":"123","author":{"screen_name":"test"},"media":{"all":[
	{"type":"video","formats":[
		{"url":"https://video.twimg.com/vid/playlist.m3u8"},
		{"url":"https://video.twimg.com/vid/360x640/low.mp4"},
		{"url":"https://video.twimg.com/vid/1080x1920/medium.mp4","bitrate":500},
		{"url":"https://video.twimg.com/vid/1080x1920/high.mp4?tag=14","bitrate":900}
	]},
	{"type":"photo","url":"https://pbs.twimg.com/media/name.jpg"},
	{"type":"gif","url":"https://video.twimg.com/tweet_video/gif.mp4","height":320,"width":460}
]}}}`

func TestLookupAndCache(t *testing.T) {
	s := newServer()
	var n atomic.Int32
	s.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://api.fxtwitter.com/status/123" {
			t.Errorf("unexpected url %s", r.URL)
		}
		n.Add(1)
		return response(200, example), nil
	})
	h := s.handler()
	var wg sync.WaitGroup
	for i := 0; i < 25; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			w := call(h, "/api/posts/123")
			if w.Code != 200 || !strings.Contains(w.Body.String(), `"src":"https://video.twimg.com/vid/1080x1920/high.mp4?tag=14"`) || strings.Contains(w.Body.String(), "playlist.m3u8") {
				t.Errorf("response %d %s", w.Code, w.Body.String())
			}
		}()
	}
	wg.Wait()
	if n.Load() != 1 {
		t.Fatalf("lookups = %d", n.Load())
	}
	p, err := s.lookup(context.Background(), "123")
	if err != nil || len(p.Media) != 3 {
		t.Fatalf("post %+v, %v", p, err)
	}
	video := p.Media[0].Options
	if len(video) != 2 || video[0].Quality != 1080 || video[1].Quality != 360 || !strings.Contains(video[0].URL, "high.mp4?tag=14") {
		t.Fatal(video)
	}
	if p.Media[1].Options[0].URL != "https://pbs.twimg.com/media/name.jpg?name=orig" || p.Media[2].Options[0].Key != "123/3/320" {
		t.Fatal(p.Media)
	}
}

func TestStreamingAndResume(t *testing.T) {
	s := newServer()
	var attempts int
	s.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "api.fxtwitter.com":
			return response(200, example), nil
		case "pbs.twimg.com":
			return response(200, "jpeg"), nil
		case "video.twimg.com":
			attempts++
			if attempts == 1 {
				return response(502, ""), nil
			}
			if r.Header.Get("Range") == "bytes=2-" && r.Header.Get("If-Range") == "tag" {
				res := response(206, "deo")
				res.Header.Set("Content-Range", "bytes 2-4/5")
				return res, nil
			}
			return response(200, "video"), nil
		default:
			t.Fatalf("unexpected url %v", r.URL)
			return nil, nil
		}
	})
	h := s.handler()
	r := httptest.NewRequest("GET", "/download/123/1/1080", nil)
	r.Header.Set("Range", "bytes=2-")
	r.Header.Set("If-Range", "tag")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 206 || w.Body.String() != "deo" || w.Header().Get("Content-Range") != "bytes 2-4/5" || attempts != 2 {
		t.Fatal(w)
	}
	for key, name := range map[string]string{"123/1/1080": "X_123_1_1080p.mp4", "123/2/0": "X_123_2.jpg"} {
		w = call(h, "/download/"+key)
		if w.Code != 200 || w.Header().Get("Content-Disposition") != `attachment; filename="`+name+`"` {
			t.Fatal(w)
		}
	}
}

func TestTransferWaitsForEntireFile(t *testing.T) {
	s := newServer()
	input, output := io.Pipe()
	defer input.Close()
	defer output.Close()
	s.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "api.fxtwitter.com" {
			return response(200, example), nil
		}
		res := response(200, "")
		res.Body = input
		return res, nil
	})
	h := s.handler()
	const id = "00112233445566778899aabbccddeeff"
	status := func() string { return call(h, "/api/transfers/"+id).Body.String() }
	if status() != "missing" {
		t.Fatal("unknown transfer should not count as complete")
	}
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() { result <- call(h, "/download/123/1/1080?transfer="+id) }()
	if _, err := io.WriteString(output, "first"); err != nil {
		t.Fatal(err)
	}
	done := make(chan string, 1)
	go func() { done <- status() }()
	select {
	case got := <-done:
		t.Fatalf("returned %q before EOF", got)
	case <-time.After(50 * time.Millisecond):
	}
	if _, err := io.WriteString(output, "last"); err != nil {
		t.Fatal(err)
	}
	output.Close()
	if w := <-result; w.Body.String() != "firstlast" {
		t.Fatal(w)
	}
	if got := <-done; got != "sent" || status() != "sent" {
		t.Fatalf("unexpected completion %q", got)
	}
	call(h, "/download/123/1/999?transfer="+id)
	if status() != "failed" {
		t.Fatal("failure was reported as success")
	}
}

func TestRejectUnavailableAndInvalidMedia(t *testing.T) {
	s := newServer()
	s.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		id := strings.TrimPrefix(r.URL.Path, "/status/")
		switch id {
		case "1":
			return response(404, `{"code":404}`), nil
		case "2":
			return response(200, `{"code":200,"tweet":{"id":"2","author":{"protected":true}}}`), nil
		case "3":
			return response(502, ""), nil
		case "4":
			return response(429, ""), nil
		default:
			return response(200, fmt.Sprintf(`{"code":200,"tweet":{"id":"%s","media":{"all":[{"type":"video","url":"https://example.org/video.mp4"}]}}}`, id)), nil
		}
	})
	h := s.handler()
	for id, code := range map[string]int{"1": 404, "2": 404, "3": 502, "4": 429, "5": 422, "invalid": 404} {
		w := call(h, "/api/posts/"+id)
		if w.Code != code || !json.Valid(w.Body.Bytes()) {
			t.Errorf("expected %d, got %d: %s", code, w.Code, w.Body.String())
		}
	}
	if w := call(h, "/bundle?file=1/1/0"); w.Code != 404 {
		t.Errorf("removed archive endpoint returned %d", w.Code)
	}
}
