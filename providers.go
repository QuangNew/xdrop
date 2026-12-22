package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	xWebBearer = "Bearer AAAAAAAAAAAAAAAAAAAAANRILgAAAAAAnNwIzUejRCOuH5E6I8xnZz4puTs%3D1Zv7ttfk8LF81IUq16cHjhLTvJu4FA33AGWWjCpTnA"
	gqlFeatures = `{"creator_subscriptions_tweet_preview_api_enabled":true,"communities_web_enable_tweet_community_results_fetch":true,"c9s_tweet_anatomy_moderator_badge_enabled":true,"articles_preview_enabled":true,"responsive_web_edit_tweet_api_enabled":true,"graphql_is_translatable_rweb_tweet_is_translatable_enabled":true,"view_counts_everywhere_api_enabled":true,"longform_notetweets_consumption_enabled":true,"responsive_web_twitter_article_tweet_consumption_enabled":true,"tweet_awards_web_tipping_enabled":false,"creator_subscriptions_quote_tweet_preview_api_enabled":false,"freedom_of_speech_not_reach_fetch_enabled":true,"standardized_nudges_misinfo":true,"tweet_with_visibility_results_prefer_gql_limited_actions_policy_enabled":true,"rweb_video_timestamps_enabled":true,"longform_notetweets_rich_text_read_enabled":true,"longform_notetweets_inline_media_enabled":true,"responsive_web_enhance_cards_enabled":false,"responsive_web_graphql_exclude_directive_enabled":true,"verified_phone_label_enabled":false,"responsive_web_graphql_skip_user_profile_image_extensions_enabled":false,"responsive_web_graphql_timeline_navigation_enabled":true,"responsive_web_media_download_video_enabled":false,"tweetypie_unmention_optimization_enabled":true,"vibe_api_enabled":true,"responsive_web_text_conversations_enabled":false,"interactive_text_enabled":true,"blue_business_profile_image_shape_enabled":true,"rweb_tipjar_consumption_enabled":true,"responsive_web_grok_analyze_button_fetch_enabled":false,"responsive_web_grok_analyze_post_followups_enabled":false,"responsive_web_grok_share_attachment_enabled":false,"responsive_web_grok_image_annotation_enabled":false,"responsive_web_jetfuel_frame":false,"premium_content_api_read_enabled":false,"profile_label_improvements_pcf_label_in_post_enabled":false}`
	gqlFieldToggles = `{"withArticleRichContentState":true,"withArticlePlainText":false,"withGrokAnalyze":false,"withDisallowedReplyControls":false}`
)

var (
	gqlQueryIDs = []string{
		"qxWQxcMLiTPcavz9Qy5hwQ",
		"2ICDjqPd81tulZcYrtpTuQ",
	}
	shortCodeRe   = regexp.MustCompile(`^[A-Za-z0-9]{4,20}$`)
	statusURLInRe = regexp.MustCompile(`https?://(?:(?:mobile|www|m)\.)?(?:twitter|x)\.com/(?:i/web/|[\w]{1,15}/)?status(?:es)?/([1-9]\d{0,19})`)
)

// --- Provider 1: FxTwitter ---

type fxPost struct {
	ID         string
	RepostedBy json.RawMessage `json:"reposted_by"`
	Author     struct {
		ScreenName string `json:"screen_name"`
		Protected  bool
	}
	Media struct {
		All      []attachment
		Photos   []attachment
		Videos   []attachment
		External *struct {
			Type   string
			URL    string
			Width  int
			Height int
		}
	}
	Article *articleData
	Quote   *fxPost
}

func (s *server) fxAttachments(ctx context.Context, t *fxPost) []attachment {
	if t == nil || t.Author.Protected {
		return nil
	}
	files := append([]attachment(nil), t.Media.All...)
	if len(files) == 0 {
		files = append(files, t.Media.Photos...)
		files = append(files, t.Media.Videos...)
	}
	if t.Media.External != nil && t.Media.External.URL != "" {
		if att, ok := s.fetchVMAP(ctx, t.Media.External.URL, ""); ok {
			files = append(files, att)
		} else if cdnURL(t.Media.External.URL, "video.twimg.com") != nil {
			files = append(files, attachment{
				Type:   "video",
				URL:    t.Media.External.URL,
				Width:  t.Media.External.Width,
				Height: t.Media.External.Height,
			})
		}
	}
	files = append(files, t.Article.toAttachments()...)
	return files
}

func (s *server) fetchFxTwitter(ctx context.Context, id string) (*post, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.fxtwitter.com/status/"+id, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	res, err := s.client.Do(req)
	if err != nil {
		return nil, errProvider
	}
	defer res.Body.Close()
	var data struct {
		Code    int
		Message string
		Tweet   *fxPost
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if err != nil {
		return nil, errProvider
	}
	if res.StatusCode == http.StatusOK {
		if json.Unmarshal(body, &data) != nil {
			return nil, errProvider
		}
	} else {
		_ = json.Unmarshal(body, &data)
		if data.Code == 0 {
			data.Code = res.StatusCode
		}
	}
	switch data.Code {
	case 404:
		return nil, errUnavailable
	case 401:
		if strings.EqualFold(data.Message, "PRIVATE_TWEET") {
			return nil, errUnavailable
		}
		return nil, errProvider
	case 403:
		return nil, errProvider
	case 429:
		return nil, errBusy
	case 200:
	default:
		return nil, errProvider
	}
	tweet := data.Tweet
	if tweet == nil {
		return nil, errUnavailable
	}
	if tweet.Author.Protected {
		return nil, errProtected
	}
	reposted := len(tweet.RepostedBy) > 0 && string(tweet.RepostedBy) != "null"
	if tweet.ID != "" && tweet.ID != id && !reposted {
		return nil, errUnavailable
	}
	return buildPost(id, tweet.Author.ScreenName, s.fxAttachments(ctx, tweet), s.fxAttachments(ctx, tweet.Quote))
}

// --- Provider 2: Direct X Guest GraphQL ---

func (s *server) getGuestToken(ctx context.Context, refresh bool) (string, error) {
	s.guestMu.Lock()
	if !refresh && s.guestToken != "" && time.Now().Before(s.guestExp) {
		tok := s.guestToken
		s.guestMu.Unlock()
		return tok, nil
	}
	s.guestMu.Unlock()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.x.com/1.1/guest/activate.json", nil)
	if err != nil {
		return "", errProvider
	}
	req.Header.Set("Authorization", xWebBearer)
	req.Header.Set("User-Agent", "Mozilla/5.0")
	res, err := s.client.Do(req)
	if err != nil {
		return "", errProvider
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusTooManyRequests {
		return "", errBusy
	}
	if res.StatusCode != http.StatusOK {
		return "", errProvider
	}
	var payload struct {
		GuestToken string `json:"guest_token"`
	}
	if json.NewDecoder(io.LimitReader(res.Body, 64<<10)).Decode(&payload) != nil || payload.GuestToken == "" {
		return "", errProvider
	}
	s.guestMu.Lock()
	s.guestToken = payload.GuestToken
	s.guestExp = time.Now().Add(45 * time.Minute)
	s.guestMu.Unlock()
	return payload.GuestToken, nil
}

type gqlMediaEntity struct {
	Type          string `json:"type"`
	MediaURLHTTPS string `json:"media_url_https"`
	OriginalInfo  struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	} `json:"original_info"`
	VideoInfo struct {
		DurationMS int      `json:"duration_millis"`
		Variants   []format `json:"variants"`
	} `json:"video_info"`
}

func (m gqlMediaEntity) toAttachment() attachment {
	att := attachment{
		Type:     m.Type,
		Width:    m.OriginalInfo.Width,
		Height:   m.OriginalInfo.Height,
		Duration: float64(m.VideoInfo.DurationMS) / 1000.0,
		Variants: m.VideoInfo.Variants,
	}
	if strings.EqualFold(m.Type, "photo") {
		att.URL = m.MediaURLHTTPS
	} else {
		att.Thumbnail = m.MediaURLHTTPS
	}
	return att
}

type gqlBindingValue struct {
	Key   string `json:"key"`
	Value struct {
		StringValue string `json:"string_value"`
		ImageValue  struct {
			URL    string `json:"url"`
			Width  int    `json:"width"`
			Height int    `json:"height"`
		} `json:"image_value"`
	} `json:"value"`
}

type gqlTweetResult struct {
	TypeName string          `json:"__typename"`
	Reason   string          `json:"reason"`
	Tweet    *gqlTweetResult `json:"tweet"`
	Core     struct {
		UserResults struct {
			Result struct {
				Core struct {
					ScreenName string `json:"screen_name"`
				} `json:"core"`
				Legacy struct {
					ScreenName string `json:"screen_name"`
					Protected  bool   `json:"protected"`
				} `json:"legacy"`
				Privacy struct {
					Protected bool `json:"protected"`
				} `json:"privacy"`
			} `json:"result"`
		} `json:"user_results"`
	} `json:"core"`
	Legacy struct {
		ExtendedEntities struct {
			Media []gqlMediaEntity `json:"media"`
		} `json:"extended_entities"`
		Entities struct {
			Media []gqlMediaEntity `json:"media"`
		} `json:"entities"`
		RetweetedStatusResult *struct {
			Result *gqlTweetResult `json:"result"`
		} `json:"retweeted_status_result"`
	} `json:"legacy"`
	Card *struct {
		Legacy struct {
			Name          string            `json:"name"`
			BindingValues []gqlBindingValue `json:"binding_values"`
		} `json:"legacy"`
	} `json:"card"`
	Article *struct {
		ArticleResults struct {
			Result *articleData `json:"result"`
		} `json:"article_results"`
	} `json:"article"`
	QuotedStatusResult *struct {
		Result *gqlTweetResult `json:"result"`
	} `json:"quoted_status_result"`
}

func unwrapGQLTweet(r *gqlTweetResult) *gqlTweetResult {
	for r != nil && r.TypeName == "TweetWithVisibilityResults" && r.Tweet != nil {
		r = r.Tweet
	}
	return r
}

func (r *gqlTweetResult) screenName() string {
	u := r.Core.UserResults.Result
	if u.Core.ScreenName != "" {
		return u.Core.ScreenName
	}
	return u.Legacy.ScreenName
}

func (r *gqlTweetResult) isProtected() bool {
	u := r.Core.UserResults.Result
	return u.Privacy.Protected || u.Legacy.Protected
}

func (s *server) gqlCardAttachments(ctx context.Context, r *gqlTweetResult) []attachment {
	if r == nil || r.Card == nil {
		return nil
	}
	bvals := make(map[string]gqlBindingValue, len(r.Card.Legacy.BindingValues))
	for _, bv := range r.Card.Legacy.BindingValues {
		bvals[bv.Key] = bv
	}
	var out []attachment

	// Unified cards (carousels, video_website, promo/brand cards).
	if uc, ok := bvals["unified_card"]; ok && uc.Value.StringValue != "" {
		var parsed struct {
			MediaEntities map[string]gqlMediaEntity `json:"media_entities"`
		}
		if json.Unmarshal([]byte(uc.Value.StringValue), &parsed) == nil {
			for _, me := range parsed.MediaEntities {
				out = append(out, me.toAttachment())
			}
		}
	}

	// Poll video cards, amplify cards, video DM cards, promo video convo cards (VMAP XML).
	vmapPairs := [][2]string{
		{"player_stream_url", "player_image"},
		{"cover_player_stream_url", "cover_player_image"},
		{"amplify_url_vmap", "player_image"},
		{"player_url", "player_image"},
		{"cover_player_url", "cover_player_image"},
	}
	seenVMAP := make(map[string]bool)
	for _, pair := range vmapPairs {
		bv, ok := bvals[pair[0]]
		if !ok || bv.Value.StringValue == "" {
			continue
		}
		raw := strings.TrimSpace(bv.Value.StringValue)
		if seenVMAP[raw] {
			continue
		}
		seenVMAP[raw] = true
		thumb := ""
		for _, suffix := range []string{"_large", "_original", "", "_x_large", "_small"} {
			if tb, ok := bvals[pair[1]+suffix]; ok && tb.Value.ImageValue.URL != "" {
				thumb = tb.Value.ImageValue.URL
				break
			}
		}
		if att, ok := s.fetchVMAP(ctx, raw, thumb); ok {
			out = append(out, att)
		} else if u := cdnURL(raw, "video.twimg.com"); u != nil && strings.HasSuffix(u.Path, ".mp4") {
			out = append(out, attachment{Type: "video", URL: u.String(), Thumbnail: thumb})
		}
	}
	return out
}

func (s *server) gqlAttachments(ctx context.Context, r *gqlTweetResult) []attachment {
	r = unwrapGQLTweet(r)
	if r == nil || r.TypeName != "Tweet" || r.isProtected() {
		return nil
	}
	var out []attachment
	mediaList := r.Legacy.ExtendedEntities.Media
	if len(mediaList) == 0 {
		mediaList = r.Legacy.Entities.Media
	}
	for _, m := range mediaList {
		out = append(out, m.toAttachment())
	}
	out = append(out, s.gqlCardAttachments(ctx, r)...)
	if r.Article != nil && r.Article.ArticleResults.Result != nil {
		out = append(out, r.Article.ArticleResults.Result.toAttachments()...)
	}
	return out
}

func (s *server) fetchGraphQL(ctx context.Context, id string) (*post, error) {
	vars, _ := json.Marshal(map[string]any{
		"tweetId":                id,
		"withCommunity":          false,
		"includePromotedContent": false,
		"withVoice":              false,
	})
	params := url.Values{}
	params.Set("variables", string(vars))
	params.Set("features", gqlFeatures)
	params.Set("fieldToggles", gqlFieldToggles)
	encoded := params.Encode()

	token, err := s.getGuestToken(ctx, false)
	if err != nil {
		return nil, err
	}

	var lastErr = errProvider
	for _, qid := range gqlQueryIDs {
		for attempt := 0; attempt < 2; attempt++ {
			endpoint := "https://api.x.com/graphql/" + qid + "/TweetResultByRestId?" + encoded
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
			if err != nil {
				return nil, errProvider
			}
			req.Header.Set("Authorization", xWebBearer)
			req.Header.Set("x-guest-token", token)
			req.Header.Set("User-Agent", "Mozilla/5.0")
			req.Header.Set("x-twitter-active-user", "yes")
			req.Header.Set("x-twitter-client-language", "en")

			res, err := s.client.Do(req)
			if err != nil {
				lastErr = errProvider
				break
			}
			body, readErr := io.ReadAll(io.LimitReader(res.Body, 2<<20))
			res.Body.Close()
			if readErr != nil {
				lastErr = errProvider
				break
			}

			// Refresh guest token once on auth/rate errors.
			if (res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden || res.StatusCode == http.StatusTooManyRequests) && attempt == 0 {
				if res.StatusCode == http.StatusTooManyRequests {
					lastErr = errBusy
				}
				if newTok, tokErr := s.getGuestToken(ctx, true); tokErr == nil {
					token = newTok
					continue
				}
				break
			}
			// Query ID rotated / deprecated -> try next query ID.
			if res.StatusCode == http.StatusNotFound {
				lastErr = errProvider
				break
			}
			if res.StatusCode != http.StatusOK {
				if res.StatusCode == http.StatusTooManyRequests {
					lastErr = errBusy
				} else {
					lastErr = errProvider
				}
				break
			}

			var envelope struct {
				Data struct {
					TweetResult struct {
						Result *gqlTweetResult `json:"result"`
					} `json:"tweetResult"`
				} `json:"data"`
			}
			if json.Unmarshal(body, &envelope) != nil {
				return nil, errProvider
			}
			r := unwrapGQLTweet(envelope.Data.TweetResult.Result)
			if r == nil {
				return nil, errUnavailable
			}
			switch r.TypeName {
			case "TweetUnavailable":
				if strings.EqualFold(r.Reason, "Protected") {
					return nil, errProtected
				}
				return nil, errUnavailable
			case "TweetTombstone":
				// Guest tokens cannot read sensitive/age-gated posts; let VxTwitter handle them.
				return nil, errProvider
			case "Tweet":
			default:
				return nil, errProvider
			}
			if r.isProtected() {
				return nil, errProtected
			}

			author := r.screenName()
			var groups [][]attachment
			if r.Legacy.RetweetedStatusResult != nil && r.Legacy.RetweetedStatusResult.Result != nil {
				rt := unwrapGQLTweet(r.Legacy.RetweetedStatusResult.Result)
				if rt != nil && rt.TypeName == "Tweet" && !rt.isProtected() {
					if rtAuthor := rt.screenName(); rtAuthor != "" {
						author = rtAuthor
					}
					groups = append(groups, s.gqlAttachments(ctx, rt))
					if rt.QuotedStatusResult != nil {
						groups = append(groups, s.gqlAttachments(ctx, rt.QuotedStatusResult.Result))
					}
				}
			}
			groups = append(groups, s.gqlAttachments(ctx, r))
			if r.QuotedStatusResult != nil {
				groups = append(groups, s.gqlAttachments(ctx, r.QuotedStatusResult.Result))
			}
			return buildPost(id, author, groups...)
		}
	}
	return nil, lastErr
}

// --- Provider 3: VxTwitter (excels at sensitive / age-gated posts) ---

type vxMedia struct {
	Type          string `json:"type"`
	URL           string `json:"url"`
	ThumbnailURL  string `json:"thumbnail_url"`
	DurationMS    int    `json:"duration_millis"`
	Size          struct {
		Width  int `json:"width"`
		Height int `json:"height"`
	} `json:"size"`
}

type vxPost struct {
	TweetID        string    `json:"tweetID"`
	UserScreenName string    `json:"user_screen_name"`
	MediaExtended  []vxMedia `json:"media_extended"`
	Retweet        *vxPost   `json:"retweet"`
	QRT            *vxPost   `json:"qrt"`
}

func vxAttachments(v *vxPost) []attachment {
	if v == nil {
		return nil
	}
	var out []attachment
	for _, m := range v.MediaExtended {
		if m.URL == "" {
			continue
		}
		out = append(out, attachment{
			Type:      m.Type,
			URL:       m.URL,
			Thumbnail: m.ThumbnailURL,
			Width:     m.Size.Width,
			Height:    m.Size.Height,
			Duration:  float64(m.DurationMS) / 1000.0,
		})
	}
	return out
}

func (s *server) fetchVxTwitter(ctx context.Context, id string) (*post, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://api.vxtwitter.com/Twitter/status/"+id, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	res, err := s.client.Do(req)
	if err != nil {
		return nil, errProvider
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusTooManyRequests {
		return nil, errBusy
	}
	if res.StatusCode == http.StatusNotFound {
		return nil, errUnavailable
	}
	if res.StatusCode != http.StatusOK {
		return nil, errProvider
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if err != nil {
		return nil, errProvider
	}
	trimmed := strings.TrimSpace(string(body))
	if !strings.HasPrefix(trimmed, "{") {
		return nil, errUnavailable
	}
	var vp vxPost
	if json.Unmarshal(body, &vp) != nil || vp.TweetID == "" {
		return nil, errProvider
	}
	return buildPost(id, vp.UserScreenName, vxAttachments(&vp), vxAttachments(vp.Retweet), vxAttachments(vp.QRT))
}

// --- Shortlink Resolver (https://t.co/{code}) ---

func (s *server) resolveShort(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	code := r.PathValue("code")
	if !shortCodeRe.MatchString(code) {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": "Liên kết rút gọn không hợp lệ."})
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
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://t.co/"+code, nil)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		json.NewEncoder(w).Encode(map[string]string{"error": errProvider.Error()})
		return
	}
	req.Header.Set("User-Agent", userAgent)
	res, err := s.client.Do(req)
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		json.NewEncoder(w).Encode(map[string]string{"error": errProvider.Error()})
		return
	}
	defer res.Body.Close()

	candidate := res.Header.Get("Location")
	if candidate == "" {
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 32<<10))
		candidate = string(raw)
	}
	if match := statusURLInRe.FindStringSubmatch(candidate); match != nil {
		json.NewEncoder(w).Encode(map[string]string{
			"id":  match[1],
			"url": "https://x.com/i/status/" + match[1],
		})
		return
	}
	w.WriteHeader(http.StatusNotFound)
	json.NewEncoder(w).Encode(map[string]string{"error": "Liên kết t.co không trỏ tới bài đăng X công khai."})
}
