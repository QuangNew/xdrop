package main

import (
	"context"
	"encoding/xml"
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
	"time"
)

const (
	userAgent = "XDrop/1.0"
	maxMedia  = 16
)

var (
	postID         = regexp.MustCompile(`^[1-9][0-9]{0,19}$`)
	ttPostKey      = regexp.MustCompile(`^tt_[1-9][0-9]{4,24}$`)
	igPostKey      = regexp.MustCompile(`^ig_[A-Za-z0-9_-]{5,40}$`)
	fbPostKey      = regexp.MustCompile(`^fb_[1-9][0-9]{4,24}$`)
	dimensions     = regexp.MustCompile(`/(\d{2,5})x(\d{2,5})/`)
	errUnavailable = errors.New("Bài đăng không tồn tại hoặc không công khai.")
	errEmpty       = errors.New("Bài đăng này không có video, ảnh hoặc GIF có thể tải.")
	errProvider    = errors.New("Không lấy được dữ liệu từ nền tảng. Vui lòng thử lại sau.")
	errBusy        = errors.New("Có quá nhiều yêu cầu. Vui lòng thử lại sau ít giây.")
	errFile        = errors.New("Không tải được tệp này. Hãy tải lại thông tin bài đăng.")
	errProtected   = errors.New("protected")
)

func isValidPostKey(id string) bool {
	return postID.MatchString(id) || ttPostKey.MatchString(id) || igPostKey.MatchString(id) || fbPostKey.MatchString(id)
}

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
	preferred bool
}

type format struct {
	URL         string
	Bitrate     int    `json:"bitrate"`
	BitRate     int    `json:"bit_rate"`
	ContentType string `json:"content_type"`
	Codec       string `json:"codec"`
	Width       int
	Height      int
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

type articleMediaInfo struct {
	TypeName     string `json:"__typename"`
	OrigURL      string `json:"original_img_url"`
	OrigWidth    int    `json:"original_img_width"`
	OrigHeight   int    `json:"original_img_height"`
	DurationMS   int    `json:"duration_millis"`
	Variants     []format
	PreviewImage struct {
		OrigURL string `json:"original_img_url"`
	} `json:"preview_image"`
}

type articleMediaItem struct {
	MediaInfo articleMediaInfo `json:"media_info"`
}

type articleData struct {
	CoverMedia    *articleMediaItem  `json:"cover_media"`
	MediaEntities []articleMediaItem `json:"media_entities"`
}

func (a *articleData) toAttachments() []attachment {
	if a == nil {
		return nil
	}
	var items []articleMediaItem
	if a.CoverMedia != nil {
		items = append(items, *a.CoverMedia)
	}
	items = append(items, a.MediaEntities...)
	var out []attachment
	for _, it := range items {
		mi := it.MediaInfo
		switch mi.TypeName {
		case "ApiImage":
			if mi.OrigURL != "" {
				out = append(out, attachment{
					Type:   "photo",
					URL:    mi.OrigURL,
					Width:  mi.OrigWidth,
					Height: mi.OrigHeight,
				})
			}
		case "ApiVideo", "ApiGif":
			kind := "video"
			if mi.TypeName == "ApiGif" {
				kind = "gif"
			}
			out = append(out, attachment{
				Type:      kind,
				Thumbnail: mi.PreviewImage.OrigURL,
				Duration:  float64(mi.DurationMS) / 1000.0,
				Variants:  mi.Variants,
			})
		}
	}
	return out
}

func (s *server) fetchPost(ctx context.Context, id string) (*post, error) {
	switch {
	case strings.HasPrefix(id, "tt_"):
		return s.fetchTikTok(ctx, id, strings.TrimPrefix(id, "tt_"))
	case strings.HasPrefix(id, "ig_"):
		return s.fetchInstagram(ctx, id, strings.TrimPrefix(id, "ig_"))
	case strings.HasPrefix(id, "fb_"):
		return s.fetchFacebook(ctx, id, strings.TrimPrefix(id, "fb_"))
	}
	// 1. Primary: FxTwitter (fast, Cloudflare-cached, multi-resolution).
	fxCtx, fxCancel := context.WithTimeout(ctx, 8*time.Second)
	p, fxErr := s.fetchFxTwitter(fxCtx, id)
	fxCancel()
	if fxErr == nil && p != nil && len(p.Media) > 0 {
		return p, nil
	}
	if errors.Is(fxErr, errProtected) {
		return nil, errUnavailable
	}

	// 2. Resilient parallel fallback: Direct X Guest GraphQL + VxTwitter.
	// GraphQL recovers card/poll/VMAP videos, articles, and FxTwitter outages;
	// VxTwitter recovers sensitive/age-gated posts where both FxTwitter and guest GraphQL fail.
	type result struct {
		post *post
		err  error
	}
	gqlCh := make(chan result, 1)
	vxCh := make(chan result, 1)

	fbCtx, fbCancel := context.WithCancel(ctx)
	defer fbCancel()

	go func() {
		c, cancel := context.WithTimeout(fbCtx, 10*time.Second)
		defer cancel()
		gp, ge := s.fetchGraphQL(c, id)
		gqlCh <- result{gp, ge}
	}()
	go func() {
		c, cancel := context.WithTimeout(fbCtx, 8*time.Second)
		defer cancel()
		vp, ve := s.fetchVxTwitter(c, id)
		vxCh <- result{vp, ve}
	}()

	gqlRes := <-gqlCh
	if gqlRes.err == nil && gqlRes.post != nil && len(gqlRes.post.Media) > 0 {
		return gqlRes.post, nil
	}
	if errors.Is(gqlRes.err, errProtected) {
		return nil, errUnavailable
	}

	vxRes := <-vxCh
	if vxRes.err == nil && vxRes.post != nil && len(vxRes.post.Media) > 0 {
		return vxRes.post, nil
	}

	// Reconcile errors when all three providers yielded no downloadable media.
	if errors.Is(fxErr, errEmpty) || errors.Is(gqlRes.err, errEmpty) || errors.Is(vxRes.err, errEmpty) {
		return nil, errEmpty
	}
	if errors.Is(gqlRes.err, errUnavailable) {
		return nil, errUnavailable
	}
	if errors.Is(fxErr, errUnavailable) {
		return nil, errUnavailable
	}
	if errors.Is(fxErr, errBusy) || errors.Is(gqlRes.err, errBusy) || errors.Is(vxRes.err, errBusy) {
		return nil, errBusy
	}
	return nil, errProvider
}

func buildPost(id, author string, groups ...[]attachment) (*post, error) {
	p := &post{ID: id, Author: author}
	for _, files := range groups {
		seen := make(map[string]bool)
		for _, src := range files {
			item := src.toMedia()
			if len(item.Options) == 0 {
				continue
			}
			sig := item.Options[0].URL
			if seen[sig] {
				continue
			}
			seen[sig] = true
			for i, opt := range item.Options {
				item.Options[i].Key = fmt.Sprintf("%s/%d/%d", id, len(p.Media)+1, opt.Quality)
			}
			p.Media = append(p.Media, item)
			if len(p.Media) == maxMedia {
				break
			}
		}
		if len(p.Media) > 0 {
			return p, nil
		}
	}
	return nil, errEmpty
}

func cdnURL(raw, host string) *url.URL {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.Host != host || u.User != nil || len(raw) > 4096 {
		return nil
	}
	return u
}

func isAllowedMediaHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "" || strings.Contains(h, ":") {
		return false
	}
	switch h {
	case "video.twimg.com", "pbs.twimg.com", "cdninstagram.com":
		return true
	}
	for _, suffix := range []string{
		".fbcdn.net",
		".cdninstagram.com",
		".tiktokcdn.com",
		".tiktokcdn-us.com",
		".tiktokcdn-eu.com",
		".tiktokcdn-in.com",
		".tiktokcdn-asia.com",
		".tiktokv.com",
		".tiktokv.us",
		".byteoversea.com",
		".ibyteimg.com",
		".ibytedtos.com",
		".muscdn.com",
		".tikwm.com",
	} {
		if strings.HasSuffix(h, suffix) && len(h) > len(suffix) {
			return true
		}
	}
	return false
}

func allowedMediaURL(raw string) *url.URL {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || len(raw) > 4096 || !isAllowedMediaHost(u.Host) {
		return nil
	}
	return u
}

func isAllowedMediaURL(raw string) bool {
	return allowedMediaURL(raw) != nil
}

func thumbnail(raw string) string {
	u := allowedMediaURL(raw)
	if u == nil {
		return ""
	}
	if u.Host == "pbs.twimg.com" {
		q := u.Query()
		q.Set("name", "small")
		u.RawQuery = q.Encode()
	}
	return u.String()
}

func isPreferredCodec(u *url.URL, codec string) bool {
	c := strings.ToLower(codec)
	if strings.Contains(c, "av01") || strings.Contains(c, "vp9") || strings.Contains(c, "hev") {
		return false
	}
	p := strings.ToLower(u.Path)
	if strings.Contains(p, "/av01/") || strings.Contains(p, "/vp9/") || strings.Contains(p, "/hev1/") {
		return false
	}
	return true
}

func (a attachment) toMedia() media {
	kind := strings.ToLower(a.Type)
	switch kind {
	case "image":
		kind = "photo"
	case "animated_gif":
		kind = "gif"
	}
	item := media{Type: kind, Preview: thumbnail(a.Thumbnail), Duration: a.Duration}
	switch kind {
	case "photo":
		u := cdnURL(a.URL, "pbs.twimg.com")
		if u == nil || !strings.HasPrefix(u.Path, "/media/") {
			return item
		}
		q := u.Query()
		ext := strings.ToLower(strings.TrimPrefix(path.Ext(u.Path), "."))
		if ext == "" {
			ext = strings.ToLower(q.Get("format"))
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
		formats := make([]format, 0, len(a.Formats)+len(a.Variants)+1)
		formats = append(formats, a.Formats...)
		formats = append(formats, a.Variants...)
		if a.URL != "" {
			formats = append(formats, format{URL: a.URL, Width: a.Width, Height: a.Height})
		}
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
			br := f.Bitrate
			if f.BitRate > br {
				br = f.BitRate
			}
			pref := isPreferredCodec(u, f.Codec)
			q := min(f.Width, f.Height)
			prev, exists := byQuality[q]
			better := !exists || (pref && !prev.preferred) || (pref == prev.preferred && br > prev.bitrate)
			if better {
				byQuality[q] = option{
					Width:     f.Width,
					Height:    f.Height,
					Quality:   q,
					Extension: "mp4",
					URL:       u.String(),
					bitrate:   br,
					preferred: pref,
				}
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

type vmapDoc struct {
	Extensions struct {
		Extension []struct {
			Amplify struct {
				Content struct {
					MediaFiles []struct {
						URL string `xml:",chardata"`
					} `xml:"MediaFiles>MediaFile"`
					Variants []struct {
						URL         string `xml:"url,attr"`
						ContentType string `xml:"content_type,attr"`
						BitRate     int    `xml:"bit_rate,attr"`
					} `xml:"videoVariants>videoVariant"`
				} `xml:"content"`
			} `xml:"amplify"`
		} `xml:"Extension"`
	} `xml:"Extensions"`
}

func (s *server) fetchVMAP(ctx context.Context, rawURL, thumb string) (attachment, bool) {
	u := cdnURL(rawURL, "video.twimg.com")
	if u == nil || !strings.HasSuffix(u.Path, ".vmap") {
		return attachment{}, false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return attachment{}, false
	}
	req.Header.Set("User-Agent", userAgent)
	res, err := s.client.Do(req)
	if err != nil {
		return attachment{}, false
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return attachment{}, false
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 256<<10))
	if err != nil {
		return attachment{}, false
	}
	return parseVMAP(body, thumb)
}

func parseVMAP(body []byte, thumb string) (attachment, bool) {
	var doc vmapDoc
	if err := xml.Unmarshal(body, &doc); err != nil {
		return attachment{}, false
	}
	var formats []format
	for _, ext := range doc.Extensions.Extension {
		c := ext.Amplify.Content
		for _, v := range c.Variants {
			decoded, err := url.QueryUnescape(strings.TrimSpace(v.URL))
			if err != nil {
				decoded = strings.TrimSpace(v.URL)
			}
			formats = append(formats, format{
				URL:         decoded,
				Bitrate:     v.BitRate,
				ContentType: v.ContentType,
			})
		}
		for _, mf := range c.MediaFiles {
			if raw := strings.TrimSpace(mf.URL); raw != "" {
				formats = append(formats, format{URL: raw})
			}
		}
	}
	if len(formats) == 0 {
		return attachment{}, false
	}
	return attachment{
		Type:      "video",
		Thumbnail: thumb,
		Formats:   formats,
	}, true
}
