package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

var byteRange = regexp.MustCompile(`^bytes=(?:[0-9]+-[0-9]*|-[0-9]+)$`)

func (s *server) resolve(ctx context.Context, key string) (option, error) {
	id, _, ok := strings.Cut(key, "/")
	if !ok || len(key) > 32 {
		return option{}, errFile
	}
	p, err := s.lookup(ctx, id)
	if err != nil {
		return option{}, err
	}
	for _, item := range p.Media {
		for _, opt := range item.Options {
			if opt.Key == key {
				return opt, nil
			}
		}
	}
	return option{}, errFile
}

func (o option) filename() string {
	parts := strings.Split(o.Key, "/")
	name := "X_" + parts[0] + "_" + parts[1]
	if o.Quality > 0 {
		name += "_" + parts[2] + "p"
	}
	return name + "." + o.Extension
}

func (s *server) open(ctx context.Context, o option, partial, validator string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.URL, nil)
	if err != nil {
		return nil, errFile
	}
	req.Header.Set("User-Agent", userAgent)
	if byteRange.MatchString(partial) {
		req.Header.Set("Range", partial)
		if validator != "" {
			req.Header.Set("If-Range", validator)
		}
	}
	for attempt := 0; attempt < 2; attempt++ {
		res, err := s.client.Do(req)
		if err == nil {
			if res.StatusCode == http.StatusOK || (req.Header.Get("Range") != "" &&
				(res.StatusCode == http.StatusPartialContent || res.StatusCode == http.StatusRequestedRangeNotSatisfiable)) {
				return res, nil
			}
			res.Body.Close()
			if res.StatusCode < 500 {
				break
			}
		}
		if ctx.Err() != nil {
			break
		}
	}
	return nil, errFile
}

func (s *server) download(w http.ResponseWriter, r *http.Request) {
	var finished bool
	if id := r.URL.Query().Get("transfer"); transferID.MatchString(id) && r.Method == http.MethodGet {
		t := s.startTransfer(id)
		defer func() {
			t.ok = finished
			close(t.done)
		}()
	}
	select {
	case s.downloads <- struct{}{}:
		defer func() { <-s.downloads }()
	default:
		http.Error(w, errBusy.Error(), http.StatusTooManyRequests)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	ctx, cancel := context.WithTimeout(r.Context(), 29*time.Minute)
	defer cancel()
	key := r.PathValue("id") + "/" + r.PathValue("index") + "/" + r.PathValue("quality")
	o, err := s.resolve(ctx, key)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	res, err := s.open(ctx, o, r.Header.Get("Range"), r.Header.Get("If-Range"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		w.Header().Set("Content-Range", res.Header.Get("Content-Range"))
		w.WriteHeader(res.StatusCode)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, o.filename()))
	for _, h := range []string{"Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"} {
		if value := res.Header.Get(h); value != "" {
			w.Header().Set(h, value)
		}
	}
	w.WriteHeader(res.StatusCode)
	if _, err := io.Copy(w, res.Body); err != nil {
		panic(http.ErrAbortHandler)
	}
	finished = http.NewResponseController(w).Flush() == nil && ctx.Err() == nil
}
