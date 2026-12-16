package chzzk

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/astrataraxia/raider/internal/collection"
	"github.com/astrataraxia/raider/internal/config"
	"github.com/astrataraxia/raider/internal/live"
)

const DefaultBaseURL = "https://openapi.chzzk.naver.com"

type Client struct {
	httpClient *http.Client
	baseURL    string
	options    config.ChzzkOptions
	now        func() time.Time
}

func NewClient(httpClient *http.Client, baseURL string, options config.ChzzkOptions, now func() time.Time) *Client {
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
	}
}

func (c *Client) Platform() live.Platform {
	return live.PlatformChzzk
}

func (c *Client) Collect(ctx context.Context, publishPartial collection.PartialPublisher) ([]live.Stream, error) {
	if !c.options.IsConfigured() {
		return nil, collection.NewError(collection.ErrConfiguration, "CHZZK ClientId and ClientSecret are required.", nil)
	}

	var streams []live.Stream
	excluded := 0
	next := ""
	isFirstPage := true

	for {
		page, err := c.getPage(ctx, next)
		if err != nil {
			return nil, err
		}
		for _, item := range page.Data {
			if st, ok := c.tryMap(item); ok {
				streams = append(streams, st)
			} else {
				excluded++
			}
		}

		next = page.Page.Next
		if isFirstPage && publishPartial != nil && len(streams) > 0 && strings.TrimSpace(next) != "" {
			publishPartial(live.OrderAndDeduplicate(streams))
		}
		isFirstPage = false
		if strings.TrimSpace(next) == "" {
			break
		}
	}

	if excluded > 0 {
		slog.Warn("Excluded invalid live streams",
			"platform", live.PlatformChzzk.DisplayName(),
			"operation", "collect",
			"errorKind", collection.ErrDomain,
			"excludedCount", excluded)
	}

	return live.OrderAndDeduplicate(streams), nil
}

func (c *Client) getPage(ctx context.Context, next string) (*chzzkContent, error) {
	u := c.baseURL + "/open/v1/lives?size=20"
	if strings.TrimSpace(next) != "" {
		u += "&next=" + url.QueryEscape(next)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, collection.ClassifyRequestError("CHZZK", err, ctx)
	}
	req.Header.Set("User-Agent", "Raider/0.1")
	req.Header.Set("Client-Id", c.options.ClientID)
	req.Header.Set("Client-Secret", c.options.ClientSecret)

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, collection.ClassifyRequestError("CHZZK", err, ctx)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, collection.HTTPError("CHZZK", resp.StatusCode)
	}

	var payload chzzkResponse
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return nil, collection.NewError(collection.ErrContract, "CHZZK response contract was invalid.", err)
	}
	if payload.Code != 200 || payload.Content == nil || payload.Content.Data == nil || payload.Content.Page == nil {
		return nil, collection.NewError(collection.ErrContract, "CHZZK response contract was invalid.", nil)
	}
	return payload.Content, nil
}

func (c *Client) tryMap(item chzzkLive) (live.Stream, bool) {
	if item.LiveID <= 0 {
		return live.Stream{}, false
	}
	tags := append([]string(nil), item.Tags...)
	if strings.TrimSpace(item.LiveCategoryValue) != "" {
		tags = append(tags, item.LiveCategoryValue)
	}
	thumb := strings.ReplaceAll(item.LiveThumbnailImageURL, "{type}", "480")
	thumb = strings.ReplaceAll(thumb, "{TYPE}", "480")
	watchURL := "https://chzzk.naver.com/live/" + item.ChannelID

	st, err := live.NewStream(
		live.PlatformChzzk,
		strconv.FormatInt(item.LiveID, 10),
		item.ChannelID,
		item.ChannelName,
		item.LiveTitle,
		item.ConcurrentUserCount,
		thumb,
		watchURL,
		tags,
		c.now(),
	)
	if err != nil {
		return live.Stream{}, false
	}
	return st, true
}

type chzzkResponse struct {
	Code    int           `json:"code"`
	Message string        `json:"message"`
	Content *chzzkContent `json:"content"`
}

type chzzkContent struct {
	Data []chzzkLive `json:"data"`
	Page *chzzkPage  `json:"page"`
}

type chzzkPage struct {
	Next string `json:"next"`
}

type chzzkLive struct {
	LiveID                int64    `json:"liveId"`
	LiveTitle             string   `json:"liveTitle"`
	LiveThumbnailImageURL string   `json:"liveThumbnailImageUrl"`
	ConcurrentUserCount   int      `json:"concurrentUserCount"`
	Tags                  []string `json:"tags"`
	CategoryType          string   `json:"categoryType"`
	LiveCategory          string   `json:"liveCategory"`
	LiveCategoryValue     string   `json:"liveCategoryValue"`
	ChannelID             string   `json:"channelId"`
	ChannelName           string   `json:"channelName"`
}
