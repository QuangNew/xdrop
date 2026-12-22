package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestFxTwitterRetweetAndArticle(t *testing.T) {
	s := newServer()
	s.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/status/9001":
			return response(200, `{"code":200,"tweet":{
				"id":"8001",
				"reposted_by":{"screen_name":"retweeter"},
				"author":{"screen_name":"origauthor"},
				"media":{"all":[{"type":"video","formats":[{"url":"https://video.twimg.com/ext_tw_video/1/pu/vid/720x1280/a.mp4","bitrate":900}]}]}
			}}`), nil
		case "/status/9002":
			return response(200, `{"code":200,"tweet":{
				"id":"9002",
				"author":{"screen_name":"writer"},
				"article":{
					"cover_media":{"media_info":{"__typename":"ApiImage","original_img_url":"https://pbs.twimg.com/media/cover.jpg","original_img_width":1600,"original_img_height":900}},
					"media_entities":[
						{"media_info":{"__typename":"ApiImage","original_img_url":"https://pbs.twimg.com/media/inline1.png","original_img_width":1200,"original_img_height":800}}
					]
				}
			}}`), nil
		default:
			return response(404, `{"code":404}`), nil
		}
	})
	h := s.handler()

	w := call(h, "/api/posts/9001")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"author":"origauthor"`) || !strings.Contains(w.Body.String(), "720x1280/a.mp4") {
		t.Fatalf("retweet failed: %d %s", w.Code, w.Body.String())
	}

	w = call(h, "/api/posts/9002")
	var artPost post
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &artPost) != nil || len(artPost.Media) != 2 {
		t.Fatalf("article failed: %d %s", w.Code, w.Body.String())
	}
	if artPost.Media[0].Options[0].URL != "https://pbs.twimg.com/media/cover.jpg?name=orig" ||
		artPost.Media[1].Options[0].URL != "https://pbs.twimg.com/media/inline1.png?name=orig" {
		t.Fatalf("unexpected article media: %+v", artPost.Media)
	}
}

func TestFallbackToGraphQLCardVMAP(t *testing.T) {
	s := newServer()
	s.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "api.fxtwitter.com":
			return response(200, `{"code":200,"tweet":{"id":"1349","author":{"screen_name":"caf"},"media":{}}}`), nil
		case "api.x.com":
			if strings.Contains(r.URL.Path, "guest/activate") {
				return response(200, `{"guest_token":"gt-123"}`), nil
			}
			return response(200, `{"data":{"tweetResult":{"result":{
				"__typename":"Tweet",
				"core":{"user_results":{"result":{"core":{"screen_name":"caf"},"privacy":{"protected":false}}}},
				"card":{"legacy":{"name":"poll2choice_video","binding_values":[
					{"key":"player_stream_url","value":{"string_value":"https://video.twimg.com/amplify_video/vmap/555.vmap"}},
					{"key":"player_image_large","value":{"image_value":{"url":"https://pbs.twimg.com/media/thumb.jpg"}}}
				]}}
			}}}}`), nil
		case "video.twimg.com":
			return response(200, `<vmap:VMAP xmlns:tw="http://twitter.com/schema/videoVMapV2.xsd" xmlns:vmap="http://www.iab.net/vmap-1.0"><vmap:Extensions><vmap:Extension><tw:amplify><tw:content><tw:videoVariants>
				<tw:videoVariant url="https%3A%2F%2Fvideo.twimg.com%2Famplify_video%2F555%2Fvid%2F320x320%2Flow.mp4" content_type="video/mp4" bit_rate="432000"/>
				<tw:videoVariant url="https%3A%2F%2Fvideo.twimg.com%2Famplify_video%2F555%2Fvid%2F720x720%2Fhi.mp4" content_type="video/mp4" bit_rate="1280000"/>
			</tw:videoVariants></tw:content></tw:amplify></vmap:Extension></vmap:Extensions></vmap:VMAP>`), nil
		case "api.vxtwitter.com":
			return response(200, `{"tweetID":"1349","media_extended":[]}`), nil
		default:
			t.Fatalf("unexpected host %s", r.URL.Host)
			return nil, nil
		}
	})
	h := s.handler()
	w := call(h, "/api/posts/1349")
	var p post
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil || len(p.Media) != 1 || len(p.Media[0].Options) != 2 {
		t.Fatalf("vmap fallback failed: %d %s", w.Code, w.Body.String())
	}
	if p.Media[0].Options[0].Quality != 720 || p.Media[0].Options[1].Quality != 320 || !strings.Contains(p.Media[0].Preview, "thumb.jpg") {
		t.Fatalf("unexpected vmap options: %+v", p.Media[0])
	}
}

func TestFallbackToVxTwitterForSensitivePost(t *testing.T) {
	s := newServer()
	s.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "api.fxtwitter.com":
			return response(404, `{"code":404,"message":"NOT_FOUND","tweet":null}`), nil
		case "api.x.com":
			if strings.Contains(r.URL.Path, "guest/activate") {
				return response(200, `{"guest_token":"gt-123"}`), nil
			}
			return response(200, `{"data":{"tweetResult":{"result":{"__typename":"TweetTombstone"}}}}`), nil
		case "api.vxtwitter.com":
			return response(200, `{
				"tweetID":"1621",
				"user_screen_name":"sensuser",
				"media_extended":[{
					"type":"video",
					"url":"https://video.twimg.com/ext_tw_video/1621/pu/vid/1266x720/clip.mp4",
					"thumbnail_url":"https://pbs.twimg.com/ext_tw_video_thumb/1621/pu/img/t.jpg",
					"duration_millis":24500,
					"size":{"width":1266,"height":720}
				}]
			}`), nil
		default:
			t.Fatalf("unexpected host %s", r.URL.Host)
			return nil, nil
		}
	})
	h := s.handler()
	w := call(h, "/api/posts/1621")
	var p post
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil || len(p.Media) != 1 {
		t.Fatalf("vxtwitter sensitive fallback failed: %d %s", w.Code, w.Body.String())
	}
	if p.Author != "sensuser" || p.Media[0].Duration != 24.5 || p.Media[0].Options[0].Quality != 720 {
		t.Fatalf("unexpected vxtwitter post: %+v", p)
	}
}

func TestGraphQLProtectedAndQueryFallback(t *testing.T) {
	s := newServer()
	var tokenCalls, gqlCalls int
	s.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Host {
		case "api.fxtwitter.com":
			if strings.HasSuffix(r.URL.Path, "/7001") {
				return response(401, `{"code":401,"message":"PRIVATE_TWEET","tweet":null}`), nil
			}
			return response(502, ""), nil
		case "api.x.com":
			if strings.Contains(r.URL.Path, "guest/activate") {
				tokenCalls++
				return response(200, `{"guest_token":"gt-fresh"}`), nil
			}
			if strings.Contains(r.URL.RawQuery, "7001") {
				return response(200, `{"data":{"tweetResult":{"result":{"__typename":"TweetUnavailable","reason":"Protected"}}}}`), nil
			}
			gqlCalls++
			if gqlCalls == 1 {
				return response(404, `{"message":"Query not found"}`), nil
			}
			if gqlCalls == 2 {
				return response(401, `{"errors":[{"message":"expired"}]}`), nil
			}
			return response(200, `{"data":{"tweetResult":{"result":{
				"__typename":"TweetWithVisibilityResults",
				"tweet":{
					"__typename":"Tweet",
					"core":{"user_results":{"result":{"core":{"screen_name":"okuser"},"privacy":{"protected":false}}}},
					"card":{"legacy":{"name":"unified_card","binding_values":[
						{"key":"unified_card","value":{"string_value":"{\"media_entities\":{\"1\":{\"type\":\"video\",\"media_url_https\":\"https://pbs.twimg.com/media/uc.jpg\",\"video_info\":{\"duration_millis\":5000,\"variants\":[{\"url\":\"https://video.twimg.com/amplify_video/1/vid/av01/1280x720/av1.mp4\",\"bitrate\":9000},{\"url\":\"https://video.twimg.com/amplify_video/1/vid/avc1/1280x720/h264.mp4\",\"bitrate\":2000}]}}}}"}}
					]}}
				}
			}}}}`), nil
		case "api.vxtwitter.com":
			return response(200, `<!DOCTYPE html><html>error</html>`), nil
		default:
			t.Fatalf("unexpected host %s", r.URL.Host)
			return nil, nil
		}
	})
	h := s.handler()

	// Protected tweet must return 404, not 502.
	w := call(h, "/api/posts/7001")
	if w.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for protected tweet, got %d %s", w.Code, w.Body.String())
	}

	// Query fallback + token refresh + TweetWithVisibilityResults + unified_card + H.264 preference over AV1.
	w = call(h, "/api/posts/7002")
	var p post
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &p) != nil || len(p.Media) != 1 {
		t.Fatalf("graphql fallback failed: %d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(p.Media[0].Options[0].URL, "/avc1/") || tokenCalls < 2 {
		t.Fatalf("expected avc1 preference and token refresh: opt=%+v tokenCalls=%d", p.Media[0].Options[0], tokenCalls)
	}
}

func TestResolveShortLink(t *testing.T) {
	s := newServer()
	s.client.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "t.co" {
			t.Fatalf("unexpected host %s", r.URL.Host)
		}
		res := response(301, "")
		if r.URL.Path == "/GoodCode12" {
			res.Header.Set("Location", "https://twitter.com/elonmusk/status/1585341984679469056/video/1")
		} else {
			res.Header.Set("Location", "https://example.org/not-a-tweet")
		}
		return res, nil
	})
	h := s.handler()

	w := call(h, "/api/resolve/GoodCode12")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"id":"1585341984679469056"`) {
		t.Fatalf("resolve failed: %d %s", w.Code, w.Body.String())
	}
	if w := call(h, "/api/resolve/OtherCode1"); w.Code != 404 {
		t.Fatalf("expected 404 for non-X redirect, got %d", w.Code)
	}
	if w := call(h, "/api/resolve/bad!code"); w.Code != 400 {
		t.Fatalf("expected 400 for invalid code, got %d", w.Code)
	}
}
