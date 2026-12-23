package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"path"
	"strings"
	"sync"
	"time"
)

//go:embed web
var assets embed.FS

type entry struct {
	ready   chan struct{}
	post    *post
	err     error
	expires time.Time
}

type server struct {
	directOnly bool
	client     *http.Client
	mu         sync.Mutex
	cache      map[string]*entry
	transfers  map[string]*transfer
	lookups    chan struct{}
	downloads  chan struct{}
	guestMu    sync.Mutex
	guestToken string
	guestExp   time.Time
	tikwmMu    sync.Mutex
	tikwmLast  time.Time
}

func newServer() *server {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.MaxIdleConnsPerHost = 12
	transport.ResponseHeaderTimeout = 18 * time.Second
	return &server{
		client: &http.Client{
			Transport:     transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		directOnly: os.Getenv("XDROP_DIRECT_ONLY") == "1",
		cache:      make(map[string]*entry),
		transfers:  make(map[string]*transfer),
		lookups:    make(chan struct{}, 10),
		downloads:  make(chan struct{}, 12),
	}
}

// Share in-flight requests as well as recent results between lookups and downloads.
func (s *server) lookup(ctx context.Context, id string) (*post, error) {
	if !isValidPostKey(id) {
		return nil, errUnavailable
	}
	s.mu.Lock()
	if e := s.cache[id]; e != nil && (e.expires.IsZero() || time.Now().Before(e.expires)) {
		s.mu.Unlock()
		select {
		case <-e.ready:
			return e.post, e.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	select {
	case s.lookups <- struct{}{}:
	default:
		s.mu.Unlock()
		return nil, errBusy
	}
	if len(s.cache) >= 256 {
		var oldest string
		for key, e := range s.cache {
			if !e.expires.IsZero() && (oldest == "" || e.expires.Before(s.cache[oldest].expires)) {
				oldest = key
			}
		}
		delete(s.cache, oldest)
	}
	e := &entry{ready: make(chan struct{})}
	s.cache[id] = e
	s.mu.Unlock()

	// A cancelled caller must not cancel another caller's shared request.
	fetchCtx, cancel := context.WithTimeout(context.Background(), 22*time.Second)
	defer cancel()
	e.post, e.err = s.fetchPost(fetchCtx, id)
	ttl := 10 * time.Minute
	if e.err != nil {
		ttl = 5 * time.Second
	}
	if e.err == errProvider {
		ttl = time.Second
	}
	s.mu.Lock()
	e.expires = time.Now().Add(ttl)
	close(e.ready)
	<-s.lookups
	s.mu.Unlock()
	return e.post, e.err
}

func (s *server) api(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	p, err := s.lookup(r.Context(), r.PathValue("id"))
	if err != nil {
		code := http.StatusBadGateway
		switch {
		case errors.Is(err, errUnavailable):
			code = http.StatusNotFound
		case errors.Is(err, errEmpty):
			code = http.StatusUnprocessableEntity
		case errors.Is(err, errBusy):
			code = http.StatusTooManyRequests
		}
		w.WriteHeader(code)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	json.NewEncoder(w).Encode(struct {
		*post
		DirectOnly bool `json:"directOnly"`
	}{p, s.directOnly})
}

func staticFile(name string) http.HandlerFunc {
	raw, err := assets.ReadFile(name)
	if err != nil {
		panic(err)
	}
	var zipped bytes.Buffer
	ext := path.Ext(name)
	switch ext {
	case ".html", ".js", ".mjs", ".css", ".svg":
		z := gzip.NewWriter(&zipped)
		z.Write(raw)
		z.Close()
	}
	contentType := mime.TypeByExtension(ext)
	if ext == ".js" || ext == ".mjs" {
		contentType = "text/javascript; charset=utf-8"
	}
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		if ext == ".html" || ext == ".js" || ext == ".mjs" || ext == ".css" {
			w.Header().Set("Cache-Control", "no-cache")
		}
		if contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}
		body := raw
		if zipped.Len() > 0 {
			w.Header().Set("Vary", "Accept-Encoding")
			if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
				body = zipped.Bytes()
				w.Header().Set("Content-Encoding", "gzip")
			}
		}
		w.Write(body)
	}
}

func (s *server) handler() http.Handler {
	mux := http.NewServeMux()
	err := fs.WalkDir(assets, "web", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		route := strings.TrimPrefix(name, "web")
		if route == "/index.html" {
			route = "/{$}"
		}
		mux.HandleFunc("GET "+route, staticFile(name))
		return nil
	})
	if err != nil {
		panic(err)
	}
	mux.HandleFunc("GET /api/posts/{id}", s.api)
	mux.HandleFunc("GET /api/resolve", s.resolveURL)
	mux.HandleFunc("GET /api/resolve/{code}", s.resolveShort)
	if !s.directOnly {
		mux.HandleFunc("GET /download/{id}/{index}/{quality}", s.download)
	}
	mux.HandleFunc("GET /api/transfers/{id}", s.transferStatus)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; connect-src 'self' https://video.twimg.com https://pbs.twimg.com https://*.fbcdn.net https://*.cdninstagram.com https://cdninstagram.com https://*.tiktokcdn.com https://*.tiktokcdn-us.com https://*.tiktokcdn-eu.com https://*.tiktokcdn-in.com https://*.tiktokcdn-asia.com https://*.tiktokv.com https://*.tiktokv.us https://*.byteoversea.com https://*.ibyteimg.com https://*.ibytedtos.com https://*.muscdn.com https://*.tikwm.com; img-src 'self' https://pbs.twimg.com https://*.fbcdn.net https://*.cdninstagram.com https://cdninstagram.com https://*.tiktokcdn.com https://*.tiktokcdn-us.com https://*.tiktokcdn-eu.com https://*.tiktokcdn-in.com https://*.tiktokcdn-asia.com https://*.tiktokv.com https://*.tiktokv.us https://*.byteoversea.com https://*.ibyteimg.com https://*.ibytedtos.com https://*.muscdn.com https://*.tikwm.com; object-src 'none'; base-uri 'none'; frame-ancestors 'self'")
		mux.ServeHTTP(w, r)
	})
}

func main() {
	addr := os.Getenv("ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           newServer().handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		IdleTimeout:       60 * time.Second,
		WriteTimeout:      30 * time.Minute,
		MaxHeaderBytes:    32 << 10,
	}
	log.Printf("XDrop listening on http://%s", addr)
	log.Fatal(srv.ListenAndServe())
}
