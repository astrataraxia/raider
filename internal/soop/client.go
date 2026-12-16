package soop

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/astrataraxia/raider/internal/collection"
	"github.com/astrataraxia/raider/internal/config"
	"github.com/astrataraxia/raider/internal/live"
)

const (
	DefaultBaseURL         = "https://openapi.sooplive.com"
	pageSize               = 60
	maximumPages           = 100
	maximumRequestAttempts = 3
	retryDelay             = time.Second
)

type Client struct {
	httpClient *http.Client
	baseURL    string
	options    config.SoopOptions
	now        func() time.Time
	retryDelay time.Duration
}

func NewClient(httpClient *http.Client, baseURL string, options config.SoopOptions, now func() time.Time) *Client {
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultBaseURL
	}
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	return &Client{
		httpClient: httpClient,
		baseURL:    strings.TrimRight(baseURL, "/"),
		options:    options,
		now:        now,
		retryDelay: retryDelay,
	}
}

func (c *Client) Platform() live.Platform {
	return live.PlatformSoop
}

func (c *Client) Collect(ctx context.Context, publishPartial collection.PartialPublisher) ([]live.Stream, error) {
	if !c.options.IsConfigured() {
		return nil, collection.NewError(collection.ErrConfiguration, "SOOP ClientId is required.", nil)
	}

	firstPage, err := c.getPageWithRetry(ctx, 1)
	if err != nil {
		return nil, err
	}
	pageCount := int(math.Ceil(float64(firstPage.TotalCount) / float64(pageSize)))
	if pageCount > maximumPages {
		return nil, contractError()
	}

	categories := c.getCategoryNames(ctx)
	var streams []live.Stream
	excluded := mapBroadcasts(firstPage.Broadcasts, categories, c.now(), &streams)

	if publishPartial != nil && len(streams) > 0 && pageCount > 1 {
		publishPartial(live.OrderAndDeduplicate(streams))
	}

	for pageNo := 2; pageNo <= pageCount; pageNo++ {
		page, err := c.getPageWithRetry(ctx, pageNo)
		if err != nil {
			return nil, err
		}
		excluded += mapBroadcasts(page.Broadcasts, categories, c.now(), &streams)
	}

	if excluded > 0 {
		slog.Warn("Excluded invalid live streams",
			"platform", live.PlatformSoop.DisplayName(),
			"operation", "collect",
			"errorKind", collection.ErrDomain,
			"excludedCount", excluded)
	}

	return live.OrderAndDeduplicate(streams), nil
}

func (c *Client) getPageWithRetry(ctx context.Context, pageNo int) (*soopPage, error) {
	for attempt := 1; ; attempt++ {
		page, err := c.getPage(ctx, pageNo)
		if err == nil {
			return page, nil
		}
		ce := collection.ClassifyRequestError("SOOP", err, ctx)
		if attempt < maximumRequestAttempts && ce.Kind.CanRetryImmediately() && ctx.Err() == nil {
			slog.Warn("Retrying SOOP page collection",
				"platform", live.PlatformSoop.DisplayName(),
				"pageNumber", pageNo,
				"errorKind", ce.Kind,
				"retryAttempt", attempt)
			timer := time.NewTimer(c.retryDelay)
			select {
			case <-ctx.Done():
				timer.Stop()
				return nil, collection.ClassifyRequestError("SOOP", ctx.Err(), ctx)
			case <-timer.C:
			}
			continue
		}
		return nil, ce
	}
}

func (c *Client) getPage(ctx context.Context, pageNo int) (*soopPage, error) {
	u := c.baseURL + "/broad/list?client_id=" + url.QueryEscape(c.options.ClientID) +
		"&select_key=cate&order_type=broad_start&page_no=" + strconv.Itoa(pageNo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, collection.ClassifyRequestError("SOOP", err, ctx)
	}
	req.Header.Set("User-Agent", "Raider/0.1")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, collection.ClassifyRequestError("SOOP", err, ctx)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, collection.HTTPError("SOOP", resp.StatusCode)
	}

	var payload soopResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, collection.NewError(collection.ErrContract, "SOOP response contract was invalid.", err)
	}
	if payload.Result != nil && *payload.Result < 0 {
		kind := collection.ErrContract
		if *payload.Result == -1104 {
			kind = collection.ErrAuthentication
		}
		return nil, collection.NewError(kind, "SOOP API returned negative result.", nil)
	}
	if payload.TotalCount == nil || *payload.TotalCount < 0 || payload.Broadcasts == nil {
		return nil, contractError()
	}
	respPageNo, err := strconv.Atoi(strings.TrimSpace(payload.PageNumber))
	if err != nil || respPageNo != pageNo {
		return nil, contractError()
	}
	return &soopPage{TotalCount: *payload.TotalCount, Broadcasts: payload.Broadcasts}, nil
}

func (c *Client) getCategoryNames(ctx context.Context) map[string]string {
	out := make(map[string]string)
	u := c.baseURL + "/broad/category/list?client_id=" + url.QueryEscape(c.options.ClientID) + "&locale=ko_KR"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return out
	}
	req.Header.Set("User-Agent", "Raider/0.1")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return out
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return out
	}
	var payload soopCategoryResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil || payload.Categories == nil {
		return out
	}
	addCategoryNames(payload.Categories, out)
	return out
}

func addCategoryNames(cats []soopCategory, out map[string]string) {
	for _, cat := range cats {
		no := strings.TrimSpace(cat.Number)
		name := strings.TrimSpace(cat.Name)
		if no != "" && name != "" {
			if _, exists := out[no]; !exists {
				out[no] = name
			}
		}
		if len(cat.Children) > 0 {
			addCategoryNames(cat.Children, out)
		}
	}
}

func mapBroadcasts(broadcasts []soopBroadcast, categories map[string]string, observedAt time.Time, dst *[]live.Stream) int {
	excluded := 0
	for _, b := range broadcasts {
		broadNo := strings.TrimSpace(b.BroadcastNumber)
		userID := strings.TrimSpace(b.UserId)
		nick := strings.TrimSpace(b.UserNickname)
		title := strings.TrimSpace(b.Title)
		viewers, err := strconv.Atoi(strings.TrimSpace(b.TotalViewCount))
		if err != nil || broadNo == "" || userID == "" || nick == "" || title == "" {
			excluded++
			continue
		}
		var tags []string
		if catName := categories[strings.TrimSpace(b.CategoryNumber)]; catName != "" {
			tags = []string{catName}
		}
		thumb := normalizeThumbnail(b.Thumbnail)
		watchURL := "https://play.sooplive.com/" + url.PathEscape(userID) + "/" + url.PathEscape(broadNo)
		st, err := live.NewStream(live.PlatformSoop, broadNo, broadNo, nick, title, viewers, thumb, watchURL, tags, observedAt)
		if err != nil {
			excluded++
			continue
		}
		*dst = append(*dst, st)
	}
	return excluded
}

func normalizeThumbnail(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "//") {
		return "https:" + trimmed
	}
	return trimmed
}

func contractError() *collection.CollectionError {
	return collection.NewError(collection.ErrContract, "SOOP response contract was invalid.", nil)
}

type soopPage struct {
	TotalCount int
	Broadcasts []soopBroadcast
}

type soopResponse struct {
	TotalCount *int            `json:"total_cnt"`
	PageNumber string          `json:"page_no"`
	Result     *int            `json:"result"`
	Broadcasts []soopBroadcast `json:"broad"`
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

type soopCategoryResponse struct {
	Categories []soopCategory `json:"broad_category"`
}

type soopCategory struct {
	Name     string         `json:"cate_name"`
	Number   string         `json:"cate_no"`
	Children []soopCategory `json:"child"`
}
