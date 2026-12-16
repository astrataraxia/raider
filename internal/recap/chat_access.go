package recap

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

type ChatAccess struct {
	ChatChannelID string
	AccessToken   string
}

type ChatAccessClient struct {
	httpClient  *http.Client
	chzzkAPIURL string
	commAPIURL  string
}

func NewChatAccessClient(httpClient *http.Client, chzzkAPIURL, commAPIURL string) *ChatAccessClient {
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	if strings.TrimSpace(chzzkAPIURL) == "" {
		chzzkAPIURL = "https://api.chzzk.naver.com"
	}
	if strings.TrimSpace(commAPIURL) == "" {
		commAPIURL = "https://comm-api.game.naver.com"
	}
	return &ChatAccessClient{
		httpClient:  httpClient,
		chzzkAPIURL: strings.TrimRight(chzzkAPIURL, "/"),
		commAPIURL:  strings.TrimRight(commAPIURL, "/"),
	}
}

func (c *ChatAccessClient) TryOpen(ctx context.Context, channelID string) (*ChatAccess, error) {
	statusURL := c.chzzkAPIURL + "/polling/v2/channels/" + url.PathEscape(channelID) + "/live-status"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, statusURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Raider/0.1")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil
	}

	var statusPayload struct {
		Content *struct {
			Status        string `json:"status"`
			ChatChannelID string `json:"chatChannelId"`
		} `json:"content"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&statusPayload); err != nil {
		return nil, nil
	}
	if statusPayload.Content == nil ||
		!strings.EqualFold(statusPayload.Content.Status, "OPEN") ||
		strings.TrimSpace(statusPayload.Content.ChatChannelID) == "" {
		return nil, nil
	}

	chatChannelID := strings.TrimSpace(statusPayload.Content.ChatChannelID)
	tokenURL := c.commAPIURL + "/nng_main/v1/chats/access-token?channelId=" + url.QueryEscape(chatChannelID) + "&chatType=STREAMING"
	tReq, err := http.NewRequestWithContext(ctx, http.MethodGet, tokenURL, nil)
	if err != nil {
		return nil, err
	}
	tReq.Header.Set("User-Agent", "Raider/0.1")

	tResp, err := c.httpClient.Do(tReq)
	if err != nil {
		return nil, err
	}
	defer tResp.Body.Close()
	if tResp.StatusCode < 200 || tResp.StatusCode >= 300 {
		return nil, nil
	}

	var tokenPayload struct {
		Content *struct {
			AccessToken string `json:"accessToken"`
		} `json:"content"`
	}
	if err := json.NewDecoder(tResp.Body).Decode(&tokenPayload); err != nil {
		return nil, nil
	}
	if tokenPayload.Content == nil || strings.TrimSpace(tokenPayload.Content.AccessToken) == "" {
		return nil, nil
	}

	return &ChatAccess{
		ChatChannelID: chatChannelID,
		AccessToken:   strings.TrimSpace(tokenPayload.Content.AccessToken),
	}, nil
}
