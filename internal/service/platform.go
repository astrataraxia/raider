package service

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/astrataraxia/raider/internal/config"
	"github.com/astrataraxia/raider/internal/model"
	"github.com/astrataraxia/raider/pkg/apperr"
	"github.com/astrataraxia/raider/pkg/util"
)

const (
	maxJSONBodyBytes     = 16 << 20
	maxDrainBodyBytes    = 64 << 10
	maxChzzkPages        = 500
	soopMaxConcurrency   = 4
	soopCategoryCacheTTL = time.Hour
)

var chzzkThumbReplacer = strings.NewReplacer("{type}", "480", "{TYPE}", "480")

func doJSON(ctx context.Context, hc *http.Client, method, rawURL string, body []byte, headers map[string]string, name string, dst any) error {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, r)
	if err != nil {
		return apperr.ClassifyRequest(name, err, ctx)
	}
	req.Header.Set("User-Agent", "Raider/0.1")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := hc.Do(req)
	if err != nil {
		return apperr.ClassifyRequest(name, err, ctx)
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, maxDrainBodyBytes))
		_ = resp.Body.Close()
	}()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return apperr.HTTP(name, resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxJSONBodyBytes)).Decode(dst); err != nil {
		return apperr.New(apperr.ErrContract, name+" response contract was invalid.", err)
	}
	return nil
}

func clientDefaults(hc *http.Client, baseURL, fallback string, now func() time.Time) (*http.Client, string, func() time.Time) {
	if hc == nil {
		hc = &http.Client{}
	}
	if strings.TrimSpace(baseURL) == "" {
		baseURL = fallback
	}
	return hc, strings.TrimRight(baseURL, "/"), util.DefaultNow(now)
}

type ChzzkClient struct {
	hc      *http.Client
	baseURL string
	opts    config.ChzzkOptions
	now     func() time.Time
}

func NewChzzkClient(hc *http.Client, baseURL string, opts config.ChzzkOptions, now func() time.Time) *ChzzkClient {
	hc, baseURL, now = clientDefaults(hc, baseURL, "https://openapi.chzzk.naver.com", now)
	return &ChzzkClient{hc, baseURL, opts, now}
}

func (c *ChzzkClient) Platform() model.Platform { return model.PlatformChzzk }

type chzzkLiveItem struct {
	LiveID                                                                      int64
	LiveTitle, LiveThumbnailImageURL, LiveCategoryValue, ChannelID, ChannelName string
	ConcurrentUserCount                                                         int
	Tags                                                                        []string
}

func mapChzzkLives(items []chzzkLiveItem, at time.Time, dst *[]model.Stream) int {
	excluded := 0
	for _, item := range items {
		chID := strings.TrimSpace(item.ChannelID)
		if item.LiveID <= 0 || chID == "" {
			excluded++
			continue
		}
		tags := item.Tags
		if cat := strings.TrimSpace(item.LiveCategoryValue); cat != "" {
			tags = make([]string, len(item.Tags), len(item.Tags)+1)
			copy(tags, item.Tags)
			tags = append(tags, cat)
		}
		thumb := chzzkThumbReplacer.Replace(item.LiveThumbnailImageURL)
		st, err := model.NewStream(
			model.PlatformChzzk, strconv.FormatInt(item.LiveID, 10), chID, item.ChannelName,
			item.LiveTitle, item.ConcurrentUserCount, thumb, "https://chzzk.naver.com/live/"+url.PathEscape(chID), tags, at,
		)
		if err != nil {
			excluded++
			continue
		}
		*dst = append(*dst, st)
	}
	return excluded
}

func (c *ChzzkClient) Collect(ctx context.Context, publishPartial PartialPublisher) ([]model.Stream, error) {
	if !c.opts.IsConfigured() {
		return nil, apperr.New(apperr.ErrConfiguration, "CHZZK ClientId and ClientSecret are required.", nil)
	}
	headers := map[string]string{"Client-Id": c.opts.ClientID, "Client-Secret": c.opts.ClientSecret}
	var streams []model.Stream
	seenCursors := make(map[string]struct{}, 16)
	excluded, next := 0, ""
	for page := range maxChzzkPages {
		u := c.baseURL + "/open/v1/lives?size=20"
		if next != "" {
			u += "&next=" + url.QueryEscape(next)
		}
		var payload struct {
			Code    int
			Content *struct {
				Data []chzzkLiveItem
				Page *struct{ Next string }
			}
		}
		if err := doJSON(ctx, c.hc, http.MethodGet, u, nil, headers, "CHZZK", &payload); err != nil {
			return nil, err
		}
		if payload.Code != 200 || payload.Content == nil || payload.Content.Data == nil || payload.Content.Page == nil {
			return nil, apperr.New(apperr.ErrContract, "CHZZK response contract was invalid.", nil)
		}
		excluded += mapChzzkLives(payload.Content.Data, c.now(), &streams)
		next = strings.TrimSpace(payload.Content.Page.Next)
		if page == 0 && publishPartial != nil && len(streams) > 0 && next != "" {
			publishPartial(model.OrderAndDeduplicate(streams))
		}
		if next == "" {
			break
		}
		if _, dup := seenCursors[next]; dup {
			slog.Warn("CHZZK pagination cursor repeated; stopping early", "pages", page+1)
			break
		}
		seenCursors[next] = struct{}{}
	}
	if excluded > 0 {
		slog.Warn("Excluded invalid live streams", "platform", "Chzzk", "excludedCount", excluded)
	}
	return model.OrderAndDeduplicate(streams), nil
}

func (c *ChzzkClient) CreateAuthorizationURL(state string) (string, error) {
	if strings.TrimSpace(state) == "" || !c.opts.CanLogin() {
		return "", fmt.Errorf("CHZZK login is not configured or state is empty")
	}
	q := url.Values{"clientId": {c.opts.ClientID}, "redirectUri": {c.opts.RedirectURI}, "state": {state}}
	return "https://chzzk.naver.com/account-interlock?" + q.Encode(), nil
}

func (c *ChzzkClient) Exchange(ctx context.Context, code, state string) (*model.ChzzkUser, error) {
	if strings.TrimSpace(code) == "" || strings.TrimSpace(state) == "" {
		return nil, nil
	}
	body, err := json.Marshal(map[string]string{
		"grantType": "authorization_code", "clientId": c.opts.ClientID, "clientSecret": c.opts.ClientSecret,
		"code": code, "state": state, "redirectUri": c.opts.RedirectURI,
	})
	if err != nil {
		return nil, err
	}
	var tok struct {
		AccessToken string
		Content     struct{ AccessToken string }
	}
	if doJSON(ctx, c.hc, http.MethodPost, c.baseURL+"/auth/v1/token", body, map[string]string{
		"Content-Type": "application/json", "Client-Id": c.opts.ClientID, "Client-Secret": c.opts.ClientSecret,
	}, "CHZZK", &tok) != nil {
		return nil, nil
	}
	token := firstNonEmpty(tok.AccessToken, tok.Content.AccessToken)
	var me struct {
		ChannelID, ChannelName, Nickname, Name string
		Content                                struct{ ChannelID, ChannelName, Nickname, Name string }
	}
	if token == "" || doJSON(ctx, c.hc, http.MethodGet, c.baseURL+"/open/v1/users/me", nil, map[string]string{"Authorization": "Bearer " + token}, "CHZZK", &me) != nil {
		return nil, nil
	}
	cid, name := firstNonEmpty(me.ChannelID, me.Content.ChannelID), firstNonEmpty(me.ChannelName, me.Content.ChannelName, me.Nickname, me.Content.Nickname, me.Name, me.Content.Name)
	if cid == "" || name == "" {
		return nil, nil
	}
	return &model.ChzzkUser{ChannelID: cid, ChannelName: name}, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

type SoopClient struct {
	hc           *http.Client
	baseURL      string
	opts         config.SoopOptions
	now          func() time.Time
	retryDelay   time.Duration
	catMu        sync.RWMutex
	catNames     map[string]string
	catFetchedAt time.Time
}

func NewSoopClient(hc *http.Client, baseURL string, opts config.SoopOptions, now func() time.Time) *SoopClient {
	hc, baseURL, now = clientDefaults(hc, baseURL, "https://openapi.sooplive.com", now)
	return &SoopClient{hc: hc, baseURL: baseURL, opts: opts, now: now, retryDelay: time.Second}
}

func (c *SoopClient) Platform() model.Platform { return model.PlatformSoop }

func (c *SoopClient) Collect(ctx context.Context, publishPartial PartialPublisher) ([]model.Stream, error) {
	if !c.opts.IsConfigured() {
		return nil, apperr.New(apperr.ErrConfiguration, "SOOP ClientId is required.", nil)
	}
	totalCount, firstBroads, err := c.getPageWithRetry(ctx, 1)
	if err != nil {
		return nil, err
	}
	pageCount := int(math.Ceil(float64(totalCount) / 60))
	if pageCount > 100 {
		return nil, apperr.New(apperr.ErrContract, "SOOP response contract was invalid.", nil)
	}
	cats := c.getCategoryNames(ctx)
	streams := make([]model.Stream, 0, min(totalCount, 6000))
	excluded := mapSoopBroadcasts(firstBroads, cats, c.now(), &streams)
	if publishPartial != nil && len(streams) > 0 && pageCount > 1 {
		publishPartial(model.OrderAndDeduplicate(streams))
	}
	if pageCount > 1 {
		pages, err := c.fetchRemainingPages(ctx, pageCount)
		if err != nil {
			return nil, err
		}
		at := c.now()
		for _, broads := range pages {
			excluded += mapSoopBroadcasts(broads, cats, at, &streams)
		}
	}
	if excluded > 0 {
		slog.Warn("Excluded invalid live streams", "platform", "Soop", "excludedCount", excluded)
	}
	return model.OrderAndDeduplicate(streams), nil
}

func (c *SoopClient) fetchRemainingPages(ctx context.Context, pageCount int) ([][]soopBroadcast, error) {
	remaining := pageCount - 1
	results := make([][]soopBroadcast, remaining)
	if remaining == 1 {
		_, broads, err := c.getPageWithRetry(ctx, 2)
		if err != nil {
			return nil, err
		}
		results[0] = broads
		return results, nil
	}
	fetchCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	jobs := make(chan int, remaining)
	for p := 2; p <= pageCount; p++ {
		jobs <- p
	}
	close(jobs)

	var (
		wg       sync.WaitGroup
		errOnce  sync.Once
		firstErr error
	)
	workers := min(soopMaxConcurrency, remaining)
	for range workers {
		wg.Go(func() {
			for p := range jobs {
				if fetchCtx.Err() != nil {
					return
				}
				_, broads, err := c.getPageWithRetry(fetchCtx, p)
				if err != nil {
					errOnce.Do(func() {
						firstErr = err
						cancel()
					})
					return
				}
				results[p-2] = broads
			}
		})
	}
	wg.Wait()
	if firstErr != nil {
		return nil, firstErr
	}
	return results, nil
}

type soopBroadcast struct {
	BroadcastNumber string `json:"broad_no"`
	UserId          string `json:"user_id"`
	UserNickname    string `json:"user_nick"`
	Title           string `json:"broad_title"`
	Thumbnail       string `json:"broad_thumb"`
	TotalViewCount  string `json:"total_view_cnt"`
	CategoryNumber  string `json:"broad_cate_no"`
}

type soopCategory struct {
	Name     string         `json:"cate_name"`
	Number   string         `json:"cate_no"`
	Children []soopCategory `json:"child"`
}

func (c *SoopClient) getPageWithRetry(ctx context.Context, pageNo int) (int, []soopBroadcast, error) {
	u := c.baseURL + "/broad/list?client_id=" + url.QueryEscape(c.opts.ClientID) + "&select_key=cate&order_type=broad_start&page_no=" + strconv.Itoa(pageNo)
	for attempt := 1; ; attempt++ {
		var p struct {
			TotalCount *int            `json:"total_cnt"`
			PageNumber string          `json:"page_no"`
			Result     *int            `json:"result"`
			Broadcasts []soopBroadcast `json:"broad"`
		}
		err := doJSON(ctx, c.hc, http.MethodGet, u, nil, nil, "SOOP", &p)
		if err == nil {
			if p.Result != nil && *p.Result < 0 {
				kind := apperr.ErrContract
				if *p.Result == -1104 {
					kind = apperr.ErrAuthentication
				}
				return 0, nil, apperr.New(kind, "SOOP API returned negative result.", nil)
			}
			if rNo, convErr := strconv.Atoi(strings.TrimSpace(p.PageNumber)); convErr != nil || rNo != pageNo || p.TotalCount == nil || *p.TotalCount < 0 || p.Broadcasts == nil {
				return 0, nil, apperr.New(apperr.ErrContract, "SOOP response contract was invalid.", nil)
			}
			return *p.TotalCount, p.Broadcasts, nil
		}
		ce := apperr.ClassifyRequest("SOOP", err, ctx)
		if attempt >= 3 || !ce.Kind.CanRetryImmediately() || ctx.Err() != nil {
			return 0, nil, ce
		}
		if !util.Sleep(ctx, c.retryDelay) {
			return 0, nil, apperr.ClassifyRequest("SOOP", ctx.Err(), ctx)
		}
	}
}

func (c *SoopClient) getCategoryNames(ctx context.Context) map[string]string {
	now := c.now()
	c.catMu.RLock()
	if len(c.catNames) > 0 && now.Sub(c.catFetchedAt) < soopCategoryCacheTTL {
		cached := c.catNames
		c.catMu.RUnlock()
		return cached
	}
	c.catMu.RUnlock()

	out := map[string]string{}
	var p struct {
		Categories []soopCategory `json:"broad_category"`
	}
	if doJSON(ctx, c.hc, http.MethodGet, c.baseURL+"/broad/category/list?client_id="+url.QueryEscape(c.opts.ClientID)+"&locale=ko_KR", nil, nil, "SOOP", &p) == nil {
		var walk func([]soopCategory)
		walk = func(cats []soopCategory) {
			for _, cat := range cats {
				if no, name := strings.TrimSpace(cat.Number), strings.TrimSpace(cat.Name); no != "" && name != "" && out[no] == "" {
					out[no] = name
				}
				walk(cat.Children)
			}
		}
		walk(p.Categories)
	}
	if len(out) > 0 {
		c.catMu.Lock()
		c.catNames = out
		c.catFetchedAt = now
		c.catMu.Unlock()
	}
	return out
}

func mapSoopBroadcasts(broadcasts []soopBroadcast, cats map[string]string, at time.Time, dst *[]model.Stream) int {
	excluded := 0
	for _, b := range broadcasts {
		broadNo, userID := strings.TrimSpace(b.BroadcastNumber), strings.TrimSpace(b.UserId)
		broadNum, bErr := strconv.ParseInt(broadNo, 10, 64)
		viewers, vErr := strconv.Atoi(strings.TrimSpace(b.TotalViewCount))
		if bErr != nil || broadNum <= 0 || vErr != nil || userID == "" {
			excluded++
			continue
		}
		var tags []string
		if cat := cats[strings.TrimSpace(b.CategoryNumber)]; cat != "" {
			tags = []string{cat}
		}
		thumb := strings.TrimSpace(b.Thumbnail)
		if strings.HasPrefix(thumb, "//") {
			thumb = "https:" + thumb
		}
		if st, err := model.NewStream(model.PlatformSoop, broadNo, userID, b.UserNickname, b.Title, viewers, thumb, "https://play.sooplive.com/"+url.PathEscape(userID)+"/"+url.PathEscape(broadNo), tags, at); err == nil {
			*dst = append(*dst, st)
		} else {
			excluded++
		}
	}
	return excluded
}
