package main

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestTikTokVideoPhotoAndFallback(t *testing.T) {
	s := newServer()
	s.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "www.tikwm.com":
			q := r.URL.Query().Get("url")
			switch {
			case strings.Contains(q, "7106594312292453675"):
				return response(200, `{"code":0,"msg":"success","data":{
					"id":"7106594312292453675","duration":24,
					"cover":"https://p19-common-sign.tiktokcdn-us.com/cover.jpg",
					"hdplay":"https://v16-notes.tiktokcdn-us.com/hd.mp4",
					"play":"https://v16m.tiktokcdn-us.com/sd.mp4",
					"hd_size":3360445,"size":3288875,
					"author":{"unique_id":"tiktok"}
				}}`), nil
			case strings.Contains(q, "7695401554454596886"):
				return response(200, `{"code":0,"msg":"success","data":{
					"id":"7695401554454596886",
					"images":["https://p16-common-sign.tiktokcdn-us.com/img1.jpeg","https://p16-common-sign.tiktokcdn-us.com/img2.webp"],
					"author":{"unique_id":"slides"}
				}}`), nil
			case strings.Contains(q, "7000000000000000001"):
				return response(429, ""), nil
			default:
				return response(200, `{"code":-1,"msg":"Url parsing is failed! Please check url."}`), nil
			}
		case "tnktok.com":
			if strings.Contains(r.URL.Path, "7000000000000000001") {
				if strings.HasSuffix(r.URL.Path, ".mp4") {
					res := response(302, "")
					res.Header.Set("Location", "https://v16m-default.tiktokcdn-us.com/fallback.mp4")
					return res, nil
				}
				return response(200, `<html><head>
					<meta property="og:title" content="Creator (@fbcreator)">
					<meta property="og:video" content="https://tnktok.com/generate/video/7000000000000000001.mp4">
					<meta property="og:video:width" content="720">
					<meta property="og:video:height" content="1280">
				</head></html>`), nil
			}
			return response(404, "not found"), nil
		default:
			t.Fatalf("unexpected host %s", r.URL.Host)
			return nil, nil
		}
	})
	h := s.handler()

	// HD + SD video
	w := call(h, "/api/posts/tt_7106594312292453675")
	var p post
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil || len(p.Media) != 1 || len(p.Media[0].Options) != 2 {
		t.Fatalf("tiktok video failed: %d %s", w.Code, w.Body.String())
	}
	if p.Author != "tiktok" || p.Media[0].Options[0].Quality != 1080 || p.Media[0].Options[1].Quality != 720 {
		t.Fatalf("unexpected tiktok video: %+v", p)
	}

	// Photo slideshow
	w = call(h, "/api/posts/tt_7695401554454596886")
	p = post{}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil || len(p.Media) != 2 || p.Media[0].Type != "photo" || p.Media[1].Options[0].Extension != "webp" {
		t.Fatalf("tiktok slideshow failed: %d %s", w.Code, w.Body.String())
	}

	// Fallback to tnktok on tikwm 429
	w = call(h, "/api/posts/tt_7000000000000000001")
	p = post{}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil || !strings.Contains(p.Media[0].Options[0].URL, "tiktokcdn-us.com/fallback.mp4") {
		t.Fatalf("tiktok fallback failed: %d %s", w.Code, w.Body.String())
	}

	// Deleted video cleanly returns 404 (not 502)
	if w := call(h, "/api/posts/tt_7999999999999999999"); w.Code != 404 {
		t.Fatalf("expected 404 for deleted tiktok, got %d %s", w.Code, w.Body.String())
	}
}

func TestInstagramFxAndKKFallbackAndMetaSTP(t *testing.T) {
	s := newServer()
	s.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "www.fxinstagram.com":
			switch r.URL.Path {
			case "/p/VideoCode1":
				return response(200, `<html><head>
					<meta property="og:title" content="Demo (@demo_ig)">
					<meta property="og:video" content="https://scontent-sin2-3.cdninstagram.com/o1/v/t2/f2/m86/clip.mp4?efg=eyJ2ZW5jb2RlX3RhZyI6Inhwdl9wcm9ncmVzc2l2ZS5JTlNUQUdSQU0uQ0xJUFMuQzMuNzIwLmRhc2hfYmFzZWxpbmVfMV92MSIsImR1cmF0aW9uX3MiOjQ1fQ%3D%3D">
					<meta property="og:image" content="https://scontent-sin2-3.cdninstagram.com/v/thumb.jpg">
				</head></html>`), nil
			case "/p/PhotoSTP1":
				return response(200, `<html><head>
					<meta property="og:title" content="Art (@art_ig)">
					<meta property="og:image" content="https://scontent-sin2-2.cdninstagram.com/v/t51.71878-15/pic_n.png?stp=dst-jpg_e35_tt6">
				</head></html>`), nil
			default:
				return response(502, ""), nil
			}
		case "kkinstagram.com":
			res := response(302, "")
			res.Header.Set("Location", "https://instagram.fntr10-1.fna.fbcdn.net/o1/v/t2/f2/m86/kkclip.mp4")
			return res, nil
		default:
			t.Fatalf("unexpected host %s", r.URL.Host)
			return nil, nil
		}
	})
	h := s.handler()

	// Video with efg resolution (720) & duration (45s)
	w := call(h, "/api/posts/ig_VideoCode1")
	var p post
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil || len(p.Media) != 1 {
		t.Fatalf("ig video failed: %d %s", w.Code, w.Body.String())
	}
	if p.Author != "demo_ig" || p.Media[0].Duration != 45 || p.Media[0].Options[0].Quality != 720 {
		t.Fatalf("unexpected ig video: %+v", p)
	}

	// Photo with .png path transcoded via stp=dst-jpg -> must report extension "jpg"
	w = call(h, "/api/posts/ig_PhotoSTP1")
	p = post{}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil || p.Media[0].Options[0].Extension != "jpg" {
		t.Fatalf("ig stp photo failed: %d %s", w.Code, w.Body.String())
	}

	// Fallback to kkinstagram redirect
	w = call(h, "/api/posts/ig_Fallback1")
	p = post{}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil || !strings.Contains(p.Media[0].Options[0].URL, "fbcdn.net") {
		t.Fatalf("ig kk fallback failed: %d %s", w.Code, w.Body.String())
	}
}

func TestFacebookExactIDExtractionAndFilename(t *testing.T) {
	s := newServer()
	s.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "www.facebook.com" {
			t.Fatalf("unexpected host %s", r.URL.Host)
		}
		// Contains a decoy suggested reel first, then the requested video ID 1595816185633783.
		htmlDoc := `<html><head><title>Clip | DemoPage | Facebook</title></head><body>
		<script type="application/json">{"data":{"suggested":{"id":"999999999999","browser_native_hd_url":"https://video.xx.fbcdn.net/wrong.mp4"},"video":{"id":"1595816185633783","playable_duration_in_ms":33800,"original_width":1080,"original_height":1920,"owner":{"name":"DemoPage"},"preferred_thumbnail":{"image":{"uri":"https://scontent.xx.fbcdn.net/thumb.jpg"}},"browser_native_hd_url":"https://video.fsgn2-3.fna.fbcdn.net/hd.mp4?tag=progressive_h264-basic-gen2_720p&bitrate=1800000","browser_native_sd_url":"https://video.fsgn2-7.fna.fbcdn.net/sd.mp4?tag=progressive_h264-basic-gen2_360p&bitrate=400000"}}}</script>
		</body></html>`
		return response(200, htmlDoc), nil
	})
	h := s.handler()

	w := call(h, "/api/posts/fb_1595816185633783")
	var p post
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil || len(p.Media) != 1 || len(p.Media[0].Options) != 2 {
		t.Fatalf("fb video failed: %d %s", w.Code, w.Body.String())
	}
	if p.Author != "DemoPage" || p.Media[0].Duration != 33.8 || p.Media[0].Options[0].Quality != 720 || strings.Contains(p.Media[0].Options[0].URL, "wrong.mp4") {
		t.Fatalf("unexpected fb video: %+v", p)
	}
	if got := p.Media[0].Options[0].filename(); got != "FB_1595816185633783_1_720p.mp4" {
		t.Fatalf("unexpected fb filename: %s", got)
	}
}

func TestUnifiedShortURLResolver(t *testing.T) {
	s := newServer()
	s.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		res := response(302, "")
		switch r.URL.Host {
		case "fb.watch":
			if r.Header.Get("Sec-Fetch-Mode") != "navigate" {
				t.Errorf("missing Sec-Fetch-Mode navigate header")
			}
			res.Header.Set("Location", "https://www.facebook.com/watch/?v=1561665975384013")
		case "vt.tiktok.com":
			res.Header.Set("Location", "https://www.tiktok.com/@tiktok/video/7106594312292453675")
		default:
			t.Fatalf("unexpected host %s", r.URL.Host)
		}
		return res, nil
	})
	h := s.handler()

	w := call(h, "/api/resolve?url="+url.QueryEscape("https://fb.watch/HxPu0fSyeH/"))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"id":"fb_1561665975384013"`) {
		t.Fatalf("fb.watch resolve failed: %d %s", w.Code, w.Body.String())
	}
	w = call(h, "/api/resolve?url="+url.QueryEscape("https://vt.tiktok.com/ZSNtest123/"))
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"id":"tt_7106594312292453675"`) {
		t.Fatalf("vt.tiktok resolve failed: %d %s", w.Code, w.Body.String())
	}
	// SSRF protection: reject arbitrary hosts
	if w := call(h, "/api/resolve?url="+url.QueryEscape("https://169.254.169.254/latest/meta-data")); w.Code != 400 {
		t.Fatalf("expected 400 for disallowed host, got %d", w.Code)
	}
}
