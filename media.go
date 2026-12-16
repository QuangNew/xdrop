package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

var (
	postID         = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)
	dimensions     = regexp.MustCompile(`/(\d{2,5})x(\d{2,5})/`)
	errUnavailable = errors.New("Bài đăng không tồn tại hoặc không công khai.")
	errEmpty       = errors.New("Bài đăng này không có video, ảnh hoặc GIF có thể tải.")
	errProvider    = errors.New("Không lấy được dữ liệu từ X. Vui lòng thử lại sau.")
	errBusy        = errors.New("Có quá nhiều yêu cầu. Vui lòng thử lại sau ít giây.")
	errFile        = errors.New("Không tải được tệp này. Hãy tải lại thông tin bài đăng.")
)

type post struct {
	ID     string  `json:"id"`
	Author string  `json:"author"`
	Media  []media `json:"media"`
}

type media struct {
	Type     string   `json:"type"`
	Preview  string   `json:"preview"`
	Duration float64  `json:"duration"`
	Options  []option `json:"options"`
}

type option struct {
	Width     int    `json:"width"`
	Height    int    `json:"height"`
	Quality   int    `json:"quality"`
	Extension string `json:"extension"`
	Key       string `json:"key"`
	URL       string `json:"src"`
	bitrate   int
}

type format struct {
	URL     string
	Bitrate int
	Width   int
	Height  int
}

type attachment struct {
	Type      string
	URL       string
	Thumbnail string `json:"thumbnail_url"`
	Width     int
	Height    int
	Duration  float64
	Formats   []format
	Variants  []format
}

type fxPost struct {
	ID     string
	Author struct {
		ScreenName string `json:"screen_name"`
		Protected  bool
	}
	Media struct {
		All    []attachment
		Photos []attachment
		Videos []attachment
	}
	Quote *fxPost
}

func (s *server) fetchPost(ctx context.Context, id string) (*post, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.fxtwitter.com/status/"+id, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	res, err := s.client.Do(req)
	if err != nil {
		return nil, errProvider
	}
	defer res.Body.Close()
	var data struct {
		Code  int
		Tweet *fxPost
	}
	if res.StatusCode == http.StatusOK {
		if json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&data) != nil {
			return nil, errProvider
		}
	} else {
		data.Code = res.StatusCode
	}
	switch data.Code {
	case 404:
		return nil, errUnavailable
	case 401, 403:
		return nil, errProvider
	case 429:
		return nil, errBusy
	case 200:
	default:
		return nil, errProvider
	}
	tweet := data.Tweet
	if tweet == nil || tweet.ID != id || tweet.Author.Protected {
		return nil, errUnavailable
	}
	p := &post{ID: id, Author: tweet.Author.ScreenName}
	for _, t := range []*fxPost{tweet, tweet.Quote} {
		if t == nil || t.Author.Protected {
			continue
		}
		files := t.Media.All
		if len(files) == 0 {
			files = append(t.Media.Photos, t.Media.Videos...)
		}
		for _, src := range files {
			item := src.toMedia()
			if len(item.Options) == 0 {
				continue
			}
			for i, opt := range item.Options {
				item.Options[i].Key = fmt.Sprintf("%s/%d/%d", id, len(p.Media)+1, opt.Quality)
			}
			p.Media = append(p.Media, item)
			if len(p.Media) == 4 {
				break
			}
		}
		if len(p.Media) != 0 {
			return p, nil
		}
	}
	return nil, errEmpty
}

func cdnURL(raw, host string) *url.URL {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != host || u.User != nil || len(raw) > 4096 {
		return nil
	}
	return u
}

func thumbnail(raw string) string {
	u := cdnURL(raw, "pbs.twimg.com")
	if u == nil {
		return ""
	}
	q := u.Query()
	q.Set("name", "small")
	u.RawQuery = q.Encode()
	return u.String()
}

func (a attachment) toMedia() media {
	item := media{Type: a.Type, Preview: thumbnail(a.Thumbnail), Duration: a.Duration}
	switch a.Type {
	case "photo":
		u := cdnURL(a.URL, "pbs.twimg.com")
		if u == nil || !strings.HasPrefix(u.Path, "/media/") {
			return item
		}
		q := u.Query()
		ext := strings.ToLower(strings.TrimPrefix(path.Ext(u.Path), "."))
		if ext == "" {
			ext = q.Get("format")
		}
		switch ext {
		case "jpg", "png", "webp", "jpeg", "gif":
		default:
			return item
		}
		q.Set("name", "orig")
		u.RawQuery = q.Encode()
		item.Preview = thumbnail(a.URL)
		item.Options = []option{{Width: a.Width, Height: a.Height, Extension: ext, URL: u.String()}}
	case "video", "gif":
		byQuality := make(map[int]option)
		formats := append(a.Formats, a.Variants...)
		formats = append(formats, format{URL: a.URL, Width: a.Width, Height: a.Height})
		for _, f := range formats {
			u := cdnURL(f.URL, "video.twimg.com")
			if u == nil || !strings.HasSuffix(u.Path, ".mp4") {
				continue
			}
			// The CDN path often has the only dimensions for an individual MP4.
			if match := dimensions.FindStringSubmatch(u.Path); match != nil {
				f.Width, _ = strconv.Atoi(match[1])
				f.Height, _ = strconv.Atoi(match[2])
			}
			q := min(f.Width, f.Height)
			if prev, exists := byQuality[q]; !exists || f.Bitrate > prev.bitrate {
				byQuality[q] = option{Width: f.Width, Height: f.Height, Quality: q, Extension: "mp4", URL: f.URL, bitrate: f.Bitrate}
			}
		}
		if len(byQuality) > 1 {
			delete(byQuality, 0)
		}
		for _, opt := range byQuality {
			item.Options = append(item.Options, opt)
		}
		sort.Slice(item.Options, func(i, j int) bool { return item.Options[i].Quality > item.Options[j].Quality })
	}
	return item
}
