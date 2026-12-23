package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html"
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
	browserUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	discordUA = "Mozilla/5.0 (compatible; Discordbot/2.0; +https://discordapp.com)"
)

var (
	metaTagRe    = regexp.MustCompile(`(?is)<meta\s+[^>]+>`)
	metaAttrRe   = regexp.MustCompile(`(?is)([a-zA-Z0-9_:-]+)\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	jsonScriptRe = regexp.MustCompile(`(?is)<script[^>]+type=["']application/json["'][^>]*>(.*?)</script>`)
	titleTagRe   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	igHandleRe   = regexp.MustCompile(`\(@([A-Za-z0-9._]{1,30})\)`)
	fbTagResRe   = regexp.MustCompile(`(?:_|\.)(\d{3,4})p\b`)
	efgResRe     = regexp.MustCompile(`\.C\d\.(\d{3,4})\.`)
	ttVideoURLRe = regexp.MustCompile(`https?://(?:(?:www|m|vm|vt)\.)?tiktok\.com/(?:@[^/?#\s]+/(?:video|photo)|v|embed/v2)/([1-9]\d{4,24})`)
	igPostURLRe  = regexp.MustCompile(`https?://(?:www\.)?instagram\.com/(?:[^/?#\s]+/)?(?:p|reel|reels|tv)/([A-Za-z0-9_-]{5,40})`)
	fbVideoURLRe = regexp.MustCompile(`https?://(?:(?:www|m|web|mbasic)\.)?facebook\.com/(?:reel/|watch/?\?[^#\s]*\bv=|video\.php\?[^#\s]*\bv=|[^/?#\s]+/videos/(?:[^/?#\s]+/)?)([1-9]\d{4,24})`)
)

// --- Shared media helpers for TikTok / Instagram / Facebook ---

func extFromURL(raw, fallback string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return fallback
	}
	// Meta CDNs often transcode via `stp=dst-jpg_...` even when the path ends in `.png`.
	if stp := strings.ToLower(u.Query().Get("stp")); stp != "" {
		switch {
		case strings.Contains(stp, "dst-jpg"), strings.Contains(stp, "dst-jpeg"):
			return "jpg"
		case strings.Contains(stp, "dst-webp"):
			return "webp"
		case strings.Contains(stp, "dst-png"):
			return "png"
		}
	}
	ext := strings.ToLower(strings.TrimPrefix(path.Ext(u.Path), "."))
	switch ext {
	case "mp4", "jpg", "jpeg", "png", "webp", "gif":
		if ext == "jpeg" {
			return "jpg"
		}
		return ext
	}
	if f := strings.ToLower(u.Query().Get("format")); f != "" {
		switch f {
		case "jpg", "jpeg":
			return "jpg"
		case "png", "webp", "gif", "mp4":
			return f
		}
	}
	return fallback
}

// Parse Meta's base64 `efg` query parameter for exact resolution & duration when available.
func parseMetaEFG(raw string) (quality int, duration float64) {
	u, err := url.Parse(raw)
	if err != nil {
		return 0, 0
	}
	q := u.Query()
	if tag := q.Get("tag"); tag != "" {
		if m := fbTagResRe.FindStringSubmatch(tag); m != nil {
			quality, _ = strconv.Atoi(m[1])
		}
	}
	efg := q.Get("efg")
	if efg == "" {
		return quality, 0
	}
	decoded, err := base64.StdEncoding.DecodeString(efg)
	if err != nil {
		decoded, err = base64.RawStdEncoding.DecodeString(efg)
		if err != nil {
			decoded, err = base64.URLEncoding.DecodeString(efg)
			if err != nil {
				return quality, 0
			}
		}
	}
	var payload struct {
		VencodeTag string  `json:"vencode_tag"`
		DurationS  float64 `json:"duration_s"`
	}
	if json.Unmarshal(decoded, &payload) == nil {
		if payload.DurationS > 0 {
			duration = payload.DurationS
		}
		if quality == 0 && payload.VencodeTag != "" {
			if m := efgResRe.FindStringSubmatch(payload.VencodeTag); m != nil {
				quality, _ = strconv.Atoi(m[1])
			} else if m := fbTagResRe.FindStringSubmatch(payload.VencodeTag); m != nil {
				quality, _ = strconv.Atoi(m[1])
			}
		}
	}
	return quality, duration
}

func parseMetaTags(body string) map[string][]string {
	out := make(map[string][]string)
	for _, tag := range metaTagRe.FindAllString(body, 128) {
		var key, content string
		for _, m := range metaAttrRe.FindAllStringSubmatch(tag, 10) {
			name := strings.ToLower(m[1])
			val := m[2]
			if val == "" {
				val = m[3]
			}
			val = html.UnescapeString(strings.TrimSpace(val))
			switch name {
			case "property", "name":
				if key == "" {
					key = strings.ToLower(val)
				}
			case "content":
				content = val
			}
		}
		if key != "" && content != "" {
			out[key] = append(out[key], content)
		}
	}
	return out
}

func firstMeta(m map[string][]string, keys ...string) string {
	for _, k := range keys {
		if vals := m[k]; len(vals) > 0 && vals[0] != "" {
			return vals[0]
		}
	}
	return ""
}

func (s *server) followToMediaCDN(ctx context.Context, startURL, ua string) string {
	cur := strings.TrimSpace(startURL)
	for hops := 0; hops < 4; hops++ {
		if isAllowedMediaURL(cur) {
			return cur
		}
		u, err := url.Parse(cur)
		if err != nil || u.Scheme != "https" || u.User != nil {
			return ""
		}
		h := strings.ToLower(u.Host)
		if h != "tnktok.com" && h != "a.tnktok.com" && h != "kkinstagram.com" && h != "www.kkinstagram.com" && h != "www.tikwm.com" && h != "tikwm.com" {
			return ""
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, cur, nil)
		if err != nil {
			return ""
		}
		req.Header.Set("User-Agent", ua)
		res, err := s.client.Do(req)
		if err != nil {
			return ""
		}
		loc := res.Header.Get("Location")
		res.Body.Close()
		if res.StatusCode < 300 || res.StatusCode >= 400 || loc == "" {
			return ""
		}
		next, err := url.Parse(loc)
		if err != nil {
			return ""
		}
		cur = u.ResolveReference(next).String()
	}
	if isAllowedMediaURL(cur) {
		return cur
	}
	return ""
}

func finalizeDirectPost(id, author string, items []media) (*post, error) {
	p := &post{ID: id, Author: author}
	seen := make(map[string]bool)
	for _, item := range items {
		if len(item.Options) == 0 {
			continue
		}
		sig := item.Options[0].URL
		if seen[sig] {
			continue
		}
		seen[sig] = true
		sort.Slice(item.Options, func(i, j int) bool { return item.Options[i].Quality > item.Options[j].Quality })
		for i, opt := range item.Options {
			item.Options[i].Key = fmt.Sprintf("%s/%d/%d", id, len(p.Media)+1, opt.Quality)
		}
		p.Media = append(p.Media, item)
		if len(p.Media) == maxMedia {
			break
		}
	}
	if len(p.Media) == 0 {
		return nil, errEmpty
	}
	return p, nil
}

// =========================================================================
// 1. TIKTOK (Primary: tikwm.com API -> Fallback: tnktok.com / FixTok)
// =========================================================================

func (s *server) fetchTikTok(ctx context.Context, postKey, videoID string) (*post, error) {
	tCtx, tCancel := context.WithTimeout(ctx, 10*time.Second)
	p, err := s.fetchTikTokTikWM(tCtx, postKey, videoID)
	tCancel()
	if err == nil && p != nil && len(p.Media) > 0 {
		return p, nil
	}

	fCtx, fCancel := context.WithTimeout(ctx, 9*time.Second)
	fp, ferr := s.fetchTikTokTnktok(fCtx, postKey, videoID)
	fCancel()
	if ferr == nil && fp != nil && len(fp.Media) > 0 {
		return fp, nil
	}
	if err == errUnavailable && ferr == errUnavailable {
		return nil, errUnavailable
	}
	if err == errBusy || ferr == errBusy {
		return nil, errBusy
	}
	if err == errUnavailable {
		return nil, errUnavailable
	}
	return nil, errProvider
}

func (s *server) fetchTikTokTikWM(ctx context.Context, postKey, videoID string) (*post, error) {
	// Respect tikwm's ~1 req/s free limit gently when multiple requests arrive together.
	s.tikwmMu.Lock()
	wait := time.Until(s.tikwmLast.Add(1100 * time.Millisecond))
	if wait > 0 && wait < 2*time.Second {
		s.tikwmMu.Unlock()
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		s.tikwmMu.Lock()
	}
	s.tikwmLast = time.Now()
	s.tikwmMu.Unlock()

	target := "https://www.tiktok.com/@_/video/" + videoID
	endpoint := "https://www.tikwm.com/api/?" + url.Values{"url": {target}, "hd": {"1"}}.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errProvider
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	res, err := s.client.Do(req)
	if err != nil {
		return nil, errProvider
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusTooManyRequests {
		return nil, errBusy
	}
	if res.StatusCode != http.StatusOK {
		return nil, errProvider
	}
	var payload struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			ID          string   `json:"id"`
			Duration    float64  `json:"duration"`
			Cover       string   `json:"cover"`
			OriginCover string   `json:"origin_cover"`
			Play        string   `json:"play"`
			HDPlay      string   `json:"hdplay"`
			Size        int      `json:"size"`
			HDSize      int      `json:"hd_size"`
			Images      []string `json:"images"`
			Author      struct {
				UniqueID string `json:"unique_id"`
			} `json:"author"`
		} `json:"data"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&payload) != nil {
		return nil, errProvider
	}
	if payload.Code != 0 {
		msg := strings.ToLower(payload.Msg)
		if strings.Contains(msg, "limit") || strings.Contains(msg, "frequency") || strings.Contains(msg, "too fast") {
			return nil, errBusy
		}
		if strings.Contains(msg, "not found") || strings.Contains(msg, "private") || strings.Contains(msg, "deleted") || strings.Contains(msg, "pars") {
			return nil, errUnavailable
		}
		return nil, errProvider
	}

	d := payload.Data
	absURL := func(raw string) string {
		raw = strings.TrimSpace(raw)
		if strings.HasPrefix(raw, "/") {
			raw = "https://www.tikwm.com" + raw
		}
		if u := allowedMediaURL(raw); u != nil {
			return u.String()
		}
		return ""
	}

	// Photo slideshow posts (TikTok Photo Mode)
	if len(d.Images) > 0 {
		var items []media
		for _, img := range d.Images {
			u := absURL(img)
			if u == "" {
				continue
			}
			ext := extFromURL(u, "jpg")
			items = append(items, media{
				Type:    "photo",
				Preview: u,
				Options: []option{{Extension: ext, URL: u}},
			})
		}
		return finalizeDirectPost(postKey, d.Author.UniqueID, items)
	}

	// Video posts (HD + SD, no watermark)
	hd := absURL(d.HDPlay)
	sd := absURL(d.Play)
	var opts []option
	if hd != "" && hd != sd {
		opts = append(opts, option{Quality: 1080, Extension: "mp4", URL: hd, bitrate: d.HDSize})
	}
	if sd != "" {
		q := 720
		if hd == "" || hd == sd {
			q = 0
		}
		opts = append(opts, option{Quality: q, Extension: "mp4", URL: sd, bitrate: d.Size})
	}
	if len(opts) == 0 {
		return nil, errEmpty
	}
	thumb := absURL(d.Cover)
	if thumb == "" {
		thumb = absURL(d.OriginCover)
	}
	return finalizeDirectPost(postKey, d.Author.UniqueID, []media{{
		Type:     "video",
		Preview:  thumb,
		Duration: d.Duration,
		Options:  opts,
	}})
}

func (s *server) fetchTikTokTnktok(ctx context.Context, postKey, videoID string) (*post, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://tnktok.com/@_/video/"+videoID, nil)
	if err != nil {
		return nil, errProvider
	}
	req.Header.Set("User-Agent", discordUA)
	req.Header.Set("Accept", "text/html")
	res, err := s.client.Do(req)
	if err != nil {
		return nil, errProvider
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 512<<10))
	res.Body.Close()
	if err != nil || res.StatusCode >= 500 {
		return nil, errProvider
	}
	if res.StatusCode == http.StatusNotFound {
		return nil, errUnavailable
	}
	metas := parseMetaTags(string(body))
	author := ""
	if title := firstMeta(metas, "og:title", "twitter:title"); title != "" {
		if m := igHandleRe.FindStringSubmatch(title); m != nil {
			author = m[1]
		} else {
			author = strings.TrimPrefix(strings.Fields(title)[0], "@")
		}
	}
	thumb := ""
	if rawThumb := firstMeta(metas, "og:image", "twitter:image"); rawThumb != "" {
		if u := allowedMediaURL(rawThumb); u != nil {
			thumb = u.String()
		}
	}
	if rawVid := firstMeta(metas, "og:video:secure_url", "og:video", "twitter:player:stream"); rawVid != "" {
		direct := s.followToMediaCDN(ctx, rawVid, discordUA)
		if direct != "" {
			w, _ := strconv.Atoi(firstMeta(metas, "og:video:width"))
			h, _ := strconv.Atoi(firstMeta(metas, "og:video:height"))
			return finalizeDirectPost(postKey, author, []media{{
				Type:    "video",
				Preview: thumb,
				Options: []option{{Width: w, Height: h, Quality: min(w, h), Extension: "mp4", URL: direct}},
			}})
		}
	}
	if thumb != "" {
		return finalizeDirectPost(postKey, author, []media{{
			Type:    "photo",
			Preview: thumb,
			Options: []option{{Extension: extFromURL(thumb, "jpg"), URL: thumb}},
		}})
	}
	return nil, errUnavailable
}

// =========================================================================
// 2. INSTAGRAM (Primary: fxinstagram.com -> Fallback: kkinstagram.com -> embed)
// =========================================================================

func (s *server) fetchInstagram(ctx context.Context, postKey, shortcode string) (*post, error) {
	fCtx, fCancel := context.WithTimeout(ctx, 9*time.Second)
	p, fxErr := s.fetchInstagramFx(fCtx, postKey, shortcode)
	fCancel()
	if fxErr == nil && p != nil && len(p.Media) > 0 {
		return p, nil
	}

	kCtx, kCancel := context.WithTimeout(ctx, 8*time.Second)
	kp, kkErr := s.fetchInstagramKK(kCtx, postKey, shortcode)
	kCancel()
	if kkErr == nil && kp != nil && len(kp.Media) > 0 {
		return kp, nil
	}

	if fxErr == errUnavailable && kkErr == errUnavailable {
		return nil, errUnavailable
	}
	if fxErr == errBusy || kkErr == errBusy {
		return nil, errBusy
	}
	if fxErr == errUnavailable || kkErr == errUnavailable {
		return nil, errUnavailable
	}
	return nil, errProvider
}

func (s *server) fetchInstagramFx(ctx context.Context, postKey, shortcode string) (*post, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.fxinstagram.com/p/"+shortcode, nil)
	if err != nil {
		return nil, errProvider
	}
	req.Header.Set("User-Agent", discordUA)
	req.Header.Set("Accept", "text/html")
	res, err := s.client.Do(req)
	if err != nil {
		return nil, errProvider
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 512<<10))
	res.Body.Close()
	if err != nil {
		return nil, errProvider
	}
	if res.StatusCode == http.StatusNotFound {
		return nil, errUnavailable
	}
	if res.StatusCode == http.StatusTooManyRequests {
		return nil, errBusy
	}
	if res.StatusCode != http.StatusOK {
		return nil, errProvider
	}

	metas := parseMetaTags(string(body))
	author := ""
	if title := firstMeta(metas, "og:title", "twitter:title"); title != "" {
		if m := igHandleRe.FindStringSubmatch(title); m != nil {
			author = m[1]
		}
	}

	var videos []string
	seenV := make(map[string]bool)
	for _, k := range []string{"og:video:secure_url", "og:video"} {
		for _, raw := range metas[k] {
			if u := allowedMediaURL(raw); u != nil && !seenV[u.String()] {
				seenV[u.String()] = true
				videos = append(videos, u.String())
			}
		}
	}

	var images []string
	seenI := make(map[string]bool)
	for _, k := range []string{"og:image", "twitter:image"} {
		for _, raw := range metas[k] {
			if u := allowedMediaURL(raw); u != nil && !seenI[u.String()] {
				seenI[u.String()] = true
				images = append(images, u.String())
			}
		}
	}

	var items []media
	if len(videos) > 0 {
		w, _ := strconv.Atoi(firstMeta(metas, "og:video:width"))
		h, _ := strconv.Atoi(firstMeta(metas, "og:video:height"))
		for i, vURL := range videos {
			q, dur := parseMetaEFG(vURL)
			if q == 0 {
				q = min(w, h)
			}
			thumb := ""
			if i < len(images) {
				thumb = images[i]
			} else if len(images) > 0 {
				thumb = images[0]
			}
			items = append(items, media{
				Type:     "video",
				Preview:  thumb,
				Duration: dur,
				Options:  []option{{Width: w, Height: h, Quality: q, Extension: "mp4", URL: vURL}},
			})
		}
		return finalizeDirectPost(postKey, author, items)
	}

	if len(images) > 0 {
		for _, imgURL := range images {
			ext := extFromURL(imgURL, "jpg")
			items = append(items, media{
				Type:    "photo",
				Preview: imgURL,
				Options: []option{{Extension: ext, URL: imgURL}},
			})
		}
		return finalizeDirectPost(postKey, author, items)
	}

	if strings.Contains(strings.ToLower(string(body)), "not found") || strings.Contains(strings.ToLower(string(body)), "private") {
		return nil, errUnavailable
	}
	return nil, errProvider
}

func (s *server) fetchInstagramKK(ctx context.Context, postKey, shortcode string) (*post, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://kkinstagram.com/p/"+shortcode, nil)
	if err != nil {
		return nil, errProvider
	}
	req.Header.Set("User-Agent", discordUA)
	res, err := s.client.Do(req)
	if err != nil {
		return nil, errProvider
	}
	loc := res.Header.Get("Location")
	body, _ := io.ReadAll(io.LimitReader(res.Body, 256<<10))
	res.Body.Close()

	if res.StatusCode >= 300 && res.StatusCode < 400 && loc != "" {
		u := allowedMediaURL(loc)
		if u == nil {
			return nil, errUnavailable
		}
		ext := extFromURL(u.String(), "")
		if ext == "mp4" || strings.Contains(u.Path, "/o1/v/") {
			q, dur := parseMetaEFG(u.String())
			return finalizeDirectPost(postKey, "", []media{{
				Type:     "video",
				Duration: dur,
				Options:  []option{{Quality: q, Extension: "mp4", URL: u.String()}},
			}})
		}
		if ext == "" {
			ext = "jpg"
		}
		return finalizeDirectPost(postKey, "", []media{{
			Type:    "photo",
			Preview: u.String(),
			Options: []option{{Extension: ext, URL: u.String()}},
		}})
	}

	if res.StatusCode == http.StatusNotFound {
		return nil, errUnavailable
	}
	if res.StatusCode != http.StatusOK {
		return nil, errProvider
	}
	metas := parseMetaTags(string(body))
	if rawVid := firstMeta(metas, "og:video:secure_url", "og:video"); rawVid != "" {
		if u := allowedMediaURL(rawVid); u != nil {
			q, dur := parseMetaEFG(u.String())
			thumb := ""
			if ti := allowedMediaURL(firstMeta(metas, "og:image")); ti != nil {
				thumb = ti.String()
			}
			return finalizeDirectPost(postKey, "", []media{{
				Type:     "video",
				Preview:  thumb,
				Duration: dur,
				Options:  []option{{Quality: q, Extension: "mp4", URL: u.String()}},
			}})
		}
	}
	if rawImg := firstMeta(metas, "og:image"); rawImg != "" {
		if u := allowedMediaURL(rawImg); u != nil {
			return finalizeDirectPost(postKey, "", []media{{
				Type:    "photo",
				Preview: u.String(),
				Options: []option{{Extension: extFromURL(u.String(), "jpg"), URL: u.String()}},
			}})
		}
	}
	return nil, errUnavailable
}

// =========================================================================
// 3. FACEBOOK (Direct pure-Go HTML Relay JSON -> video.*.fbcdn.net)
// =========================================================================

type fbVideoMeta struct {
	hdURL    string
	sdURL    string
	progURLs []string
	thumb    string
	author   string
	duration float64
	width    int
	height   int
}

func (s *server) fetchFacebook(ctx context.Context, postKey, videoID string) (*post, error) {
	endpoints := []string{
		"https://www.facebook.com/watch/?v=" + videoID,
		"https://www.facebook.com/reel/" + videoID,
	}
	var lastErr = errUnavailable
	for _, ep := range endpoints {
		body, status, err := s.fetchFacebookHTML(ctx, ep)
		if err != nil {
			lastErr = err
			continue
		}
		if status == http.StatusNotFound {
			lastErr = errUnavailable
			continue
		}
		if status == http.StatusTooManyRequests {
			return nil, errBusy
		}
		if p, perr := extractFacebookPost(postKey, videoID, body); perr == nil && p != nil && len(p.Media) > 0 {
			return p, nil
		} else if perr != nil {
			lastErr = perr
		}
	}
	return nil, lastErr
}

func (s *server) fetchFacebookHTML(ctx context.Context, startURL string) (string, int, error) {
	cur := startURL
	for hops := 0; hops < 4; hops++ {
		u, err := url.Parse(cur)
		if err != nil || u.Scheme != "https" || !isFacebookHost(u.Host) {
			return "", 0, errUnavailable
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, cur, nil)
		if err != nil {
			return "", 0, errProvider
		}
		req.Header.Set("User-Agent", browserUA)
		req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
		req.Header.Set("Accept-Language", "en-US,en;q=0.9")
		req.Header.Set("Sec-Fetch-Dest", "document")
		req.Header.Set("Sec-Fetch-Mode", "navigate")
		req.Header.Set("Sec-Fetch-Site", "none")
		req.Header.Set("Accept-Language", "en-US,en;q=0.9")
		req.Header.Set("Sec-Fetch-Dest", "document")
		req.Header.Set("Sec-Fetch-Mode", "navigate")
		req.Header.Set("Sec-Fetch-Site", "none")
		res, err := s.client.Do(req)
		if err != nil {
			return "", 0, errProvider
		}
		if res.StatusCode >= 300 && res.StatusCode < 400 {
			loc := res.Header.Get("Location")
			res.Body.Close()
			if loc == "" {
				return "", res.StatusCode, errUnavailable
			}
			next, err := url.Parse(loc)
			if err != nil {
				return "", 0, errUnavailable
			}
			cur = u.ResolveReference(next).String()
			continue
		}
		body, readErr := io.ReadAll(io.LimitReader(res.Body, 4<<20))
		res.Body.Close()
		if readErr != nil {
			return "", res.StatusCode, errProvider
		}
		return string(body), res.StatusCode, nil
	}
	return "", 0, errProvider
}

func isFacebookHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	return h == "facebook.com" || strings.HasSuffix(h, ".facebook.com") || h == "fb.watch"
}

func collectFBSubtree(node any, out *fbVideoMeta) {
	switch v := node.(type) {
	case map[string]any:
		if s, ok := v["browser_native_hd_url"].(string); ok && s != "" && out.hdURL == "" {
			out.hdURL = s
		}
		if s, ok := v["playable_url_quality_hd"].(string); ok && s != "" && out.hdURL == "" {
			out.hdURL = s
		}
		if s, ok := v["browser_native_sd_url"].(string); ok && s != "" && out.sdURL == "" {
			out.sdURL = s
		}
		if s, ok := v["playable_url"].(string); ok && s != "" && out.sdURL == "" {
			out.sdURL = s
		}
		if s, ok := v["progressive_url"].(string); ok && s != "" {
			out.progURLs = append(out.progURLs, s)
		}
		if d, ok := v["playable_duration_in_ms"].(float64); ok && d > 0 && out.duration == 0 {
			out.duration = d / 1000.0
		}
		if w, ok := v["original_width"].(float64); ok && w > 100 && out.width == 0 {
			out.width = int(w)
		}
		if h, ok := v["original_height"].(float64); ok && h > 100 && out.height == 0 {
			out.height = int(h)
		}
		if pt, ok := v["preferred_thumbnail"].(map[string]any); ok && out.thumb == "" {
			if img, ok := pt["image"].(map[string]any); ok {
				if uri, ok := img["uri"].(string); ok && uri != "" {
					out.thumb = uri
				}
			}
		}
		if out.author == "" {
			if owner, ok := v["owner"].(map[string]any); ok {
				if name, ok := owner["name"].(string); ok && name != "" {
					out.author = name
				}
			}
		}
		if out.author == "" {
			if actors, ok := v["actors"].([]any); ok && len(actors) > 0 {
				if a0, ok := actors[0].(map[string]any); ok {
					if name, ok := a0["name"].(string); ok && name != "" {
						out.author = name
					}
				}
			}
		}
		for _, child := range v {
			collectFBSubtree(child, out)
		}
	case []any:
		for _, child := range v {
			collectFBSubtree(child, out)
		}
	}
}

func findFBVideoByID(node any, videoID string) (*fbVideoMeta, bool) {
	switch v := node.(type) {
	case map[string]any:
		idStr, _ := v["id"].(string)
		vidStr, _ := v["video_id"].(string)
		if idStr == videoID || vidStr == videoID {
			meta := &fbVideoMeta{}
			collectFBSubtree(v, meta)
			if meta.hdURL != "" || meta.sdURL != "" || len(meta.progURLs) > 0 {
				return meta, true
			}
		}
		for _, child := range v {
			if found, ok := findFBVideoByID(child, videoID); ok {
				return found, true
			}
		}
	case []any:
		for _, child := range v {
			if found, ok := findFBVideoByID(child, videoID); ok {
				return found, true
			}
		}
	}
	return nil, false
}

func extractFacebookPost(postKey, videoID, body string) (*post, error) {
	var best *fbVideoMeta
	var fallback *fbVideoMeta

	for _, m := range jsonScriptRe.FindAllStringSubmatch(body, -1) {
		raw := m[1]
		if !strings.Contains(raw, "browser_native_") && !strings.Contains(raw, "playable_url") && !strings.Contains(raw, "progressive_url") {
			continue
		}
		var doc any
		if json.Unmarshal([]byte(raw), &doc) != nil {
			continue
		}
		if strings.Contains(raw, videoID) {
			if found, ok := findFBVideoByID(doc, videoID); ok {
				best = found
				break
			}
		}
		if fallback == nil {
			cand := &fbVideoMeta{}
			collectFBSubtree(doc, cand)
			if cand.hdURL != "" || cand.sdURL != "" || len(cand.progURLs) > 0 {
				fallback = cand
			}
		}
	}
	if best == nil {
		best = fallback
	}
	if best == nil {
		return nil, errUnavailable
	}

	// Author fallback from HTML <meta property="og:title"> or <title>
	author := best.author
	if author == "" {
		metas := parseMetaTags(body)
		if t := firstMeta(metas, "og:title"); t != "" {
			if parts := strings.Split(t, "|"); len(parts) >= 2 {
				author = strings.TrimSpace(parts[len(parts)-1])
			}
		}
	}
	if author == "" {
		if m := titleTagRe.FindStringSubmatch(body); m != nil {
			t := html.UnescapeString(strings.TrimSpace(m[1]))
			t = strings.TrimSuffix(t, " | Facebook")
			if parts := strings.Split(t, "|"); len(parts) >= 2 {
				author = strings.TrimSpace(parts[len(parts)-1])
			}
		}
	}

	byQuality := make(map[int]option)
	addCandidate := func(raw string, defaultQ int) {
		u := allowedMediaURL(raw)
		if u == nil {
			return
		}
		q, dur := parseMetaEFG(u.String())
		if dur > 0 && best.duration == 0 {
			best.duration = dur
		}
		if q == 0 {
			q = defaultQ
		}
		br, _ := strconv.Atoi(u.Query().Get("bitrate"))
		prev, exists := byQuality[q]
		if !exists || br > prev.bitrate {
			byQuality[q] = option{
				Width:     best.width,
				Height:    best.height,
				Quality:   q,
				Extension: "mp4",
				URL:       u.String(),
				bitrate:   br,
			}
		}
	}

	if best.hdURL != "" {
		addCandidate(best.hdURL, 720)
	}
	if best.sdURL != "" {
		addCandidate(best.sdURL, 360)
	}
	for _, pu := range best.progURLs {
		addCandidate(pu, 0)
	}
	if len(byQuality) > 1 {
		delete(byQuality, 0)
	}
	var opts []option
	for _, opt := range byQuality {
		opts = append(opts, opt)
	}
	if len(opts) == 0 {
		return nil, errEmpty
	}

	thumb := ""
	if best.thumb != "" {
		if tu := allowedMediaURL(best.thumb); tu != nil {
			thumb = tu.String()
		}
	}
	return finalizeDirectPost(postKey, author, []media{{
		Type:     "video",
		Preview:  thumb,
		Duration: best.duration,
		Options:  opts,
	}})
}

// =========================================================================
// 4. UNIFIED SHORT / SHARE LINK RESOLVER (t.co, vt/vm.tiktok, fb.watch, fb/ig share)
// =========================================================================

func isAllowedShortHost(host string) bool {
	h := strings.ToLower(strings.TrimSpace(host))
	switch h {
	case "t.co",
		"vt.tiktok.com", "vm.tiktok.com", "tiktok.com", "www.tiktok.com", "m.tiktok.com",
		"fb.watch", "facebook.com", "www.facebook.com", "m.facebook.com", "web.facebook.com", "l.facebook.com",
		"instagram.com", "www.instagram.com":
		return true
	}
	return false
}

func extractPlatformKeyFromURL(raw string) (id, canonical string, ok bool) {
	if m := statusURLInRe.FindStringSubmatch(raw); m != nil {
		return m[1], "https://x.com/i/status/" + m[1], true
	}
	if m := ttVideoURLRe.FindStringSubmatch(raw); m != nil {
		return "tt_" + m[1], "https://www.tiktok.com/@_/video/" + m[1], true
	}
	if m := igPostURLRe.FindStringSubmatch(raw); m != nil {
		return "ig_" + m[1], "https://www.instagram.com/p/" + m[1] + "/", true
	}
	if m := fbVideoURLRe.FindStringSubmatch(raw); m != nil {
		return "fb_" + m[1], "https://www.facebook.com/watch/?v=" + m[1], true
	}
	return "", "", false
}

func (s *server) resolveURL(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	raw := strings.TrimSpace(r.URL.Query().Get("url"))
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || len(raw) > 2048 || !isAllowedShortHost(u.Host) {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": "Liên kết rút gọn không được hỗ trợ."})
		return
	}
	if id, canon, ok := extractPlatformKeyFromURL(raw); ok {
		json.NewEncoder(w).Encode(map[string]string{"id": id, "url": canon})
		return
	}
	select {
	case s.lookups <- struct{}{}:
		defer func() { <-s.lookups }()
	default:
		w.WriteHeader(http.StatusTooManyRequests)
		json.NewEncoder(w).Encode(map[string]string{"error": errBusy.Error()})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	cur := "https://" + u.Host + u.RequestURI()
	for hops := 0; hops < 5; hops++ {
		cu, perr := url.Parse(cur)
		if perr != nil || cu.Scheme != "https" || !isAllowedShortHost(cu.Host) {
			break
		}
		req, rerr := http.NewRequestWithContext(ctx, http.MethodGet, cur, nil)
		if rerr != nil {
			break
		}
		req.Header.Set("User-Agent", browserUA)
		req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
		req.Header.Set("Accept-Language", "en-US,en;q=0.9")
		req.Header.Set("Sec-Fetch-Dest", "document")
		req.Header.Set("Sec-Fetch-Mode", "navigate")
		req.Header.Set("Sec-Fetch-Site", "none")
		res, doErr := s.client.Do(req)
		if doErr != nil {
			w.WriteHeader(http.StatusBadGateway)
			json.NewEncoder(w).Encode(map[string]string{"error": errProvider.Error()})
			return
		}
		loc := res.Header.Get("Location")
		var snippet string
		if loc == "" && res.StatusCode == http.StatusOK {
			b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
			snippet = string(b)
		}
		res.Body.Close()

		if loc != "" {
			nextU, nerr := url.Parse(loc)
			if nerr != nil {
				break
			}
			resolved := cu.ResolveReference(nextU).String()
			if id, canon, ok := extractPlatformKeyFromURL(resolved); ok {
				json.NewEncoder(w).Encode(map[string]string{"id": id, "url": canon})
				return
			}
			cur = resolved
			continue
		}
		if snippet != "" {
			if id, canon, ok := extractPlatformKeyFromURL(snippet); ok {
				json.NewEncoder(w).Encode(map[string]string{"id": id, "url": canon})
				return
			}
		}
		break
	}
	w.WriteHeader(http.StatusNotFound)
	json.NewEncoder(w).Encode(map[string]string{"error": "Liên kết rút gọn không trỏ tới bài đăng công khai được hỗ trợ."})
}
