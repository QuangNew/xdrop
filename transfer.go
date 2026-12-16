package main

import (
	"net/http"
	"regexp"
	"time"
)

// A native attachment has no browser completion event. Keep only the result
// of the stream so the page can wait without buffering the file in JavaScript.
var transferID = regexp.MustCompile(`^[0-9a-f]{32}$`)

type transfer struct {
	start time.Time
	done  chan struct{}
	ok    bool // published by closing done
}

func (s *server) startTransfer(id string) *transfer {
	t := &transfer{start: time.Now(), done: make(chan struct{})}
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.transfers) >= 256 {
		var oldest string
		for k, prev := range s.transfers {
			select {
			case <-prev.done:
				if oldest == "" || prev.start.Before(s.transfers[oldest].start) {
					oldest = k
				}
			default:
			}
		}
		delete(s.transfers, oldest)
	}
	s.transfers[id] = t
	return t
}

func (s *server) transferStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	s.mu.Lock()
	t := s.transfers[r.PathValue("id")]
	s.mu.Unlock()
	if t == nil {
		// The status request can arrive before the download request.
		w.Write([]byte("missing"))
		return
	}
	select {
	case <-r.Context().Done():
	case <-time.After(12 * time.Second):
		w.Write([]byte("sending"))
	case <-t.done:
		if t.ok {
			w.Write([]byte("sent"))
		} else {
			w.Write([]byte("failed"))
		}
	}
}
