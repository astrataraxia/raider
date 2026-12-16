package chzzk

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/astrataraxia/raider/internal/config"
)

type User struct {
	ChannelID   string
	ChannelName string
}

type AuthClient struct {
	httpClient *http.Client
	baseURL    string
	options    config.ChzzkOptions
}

func NewAuthClient(httpClient *http.Client, baseURL string, options config.ChzzkOptions) *AuthClient {
	if httpClient == nil {
		httpClient = &http.Client{}
	}
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultBaseURL
	}
	return &AuthClient{
		httpClient: httpClient,
		baseURL:    strings.TrimRight(baseURL, "/"),
		options:    options,
	}
}

func (a *AuthClient) CreateAuthorizationURL(state string) (string, error) {
	if strings.TrimSpace(state) == "" {
		return "", fmt.Errorf("state is required")
	}
	if !a.options.CanLogin() {
		return "", fmt.Errorf("CHZZK login redirect is not configured")
	}
	return "https://chzzk.naver.com/account-interlock" +
		"?clientId=" + url.QueryEscape(a.options.ClientID) +
		"&redirectUri=" + url.QueryEscape(a.options.RedirectURI) +
		"&state=" + url.QueryEscape(state), nil
}

func (a *AuthClient) Exchange(ctx context.Context, code, state string) (*User, error) {
	if strings.TrimSpace(code) == "" || strings.TrimSpace(state) == "" {
		return nil, nil
	}

	body, err := json.Marshal(map[string]string{
		"grantType":    "authorization_code",
		"clientId":     a.options.ClientID,
		"clientSecret": a.options.ClientSecret,
		"code":         code,
		"state":        state,
		"redirectUri":  a.options.RedirectURI,
	})
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.baseURL+"/auth/v1/token", bytes.NewReader(body))
	if err != nil {
		return nil, nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Client-Id", a.options.ClientID)
	req.Header.Set("Client-Secret", a.options.ClientSecret)

	resp, err := a.httpClient.Do(req)
	if err != nil {
		return nil, nil
	}
	tokenBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, nil
	}

	var tokenMap map[string]any
	if err := json.Unmarshal(tokenBytes, &tokenMap); err != nil {
		return nil, nil
	}
	accessToken := readStringCI(tokenMap, "accessToken")
	if strings.TrimSpace(accessToken) == "" {
		return nil, nil
	}

	meReq, err := http.NewRequestWithContext(ctx, http.MethodGet, a.baseURL+"/open/v1/users/me", nil)
	if err != nil {
		return nil, nil
	}
	meReq.Header.Set("Authorization", "Bearer "+accessToken)
	meResp, err := a.httpClient.Do(meReq)
	if err != nil {
		return nil, nil
	}
	meBytes, _ := io.ReadAll(meResp.Body)
	meResp.Body.Close()
	if meResp.StatusCode < 200 || meResp.StatusCode >= 300 {
		return nil, nil
	}

	var meMap map[string]any
	if err := json.Unmarshal(meBytes, &meMap); err != nil {
		return nil, nil
	}
	channelID := readStringCI(meMap, "channelId")
	channelName := readStringCI(meMap, "channelName")
	if channelName == "" {
		channelName = readStringCI(meMap, "nickname")
	}
	if channelName == "" {
		channelName = readStringCI(meMap, "name")
	}
	if strings.TrimSpace(channelID) == "" || strings.TrimSpace(channelName) == "" {
		return nil, nil
	}
	return &User{ChannelID: channelID, ChannelName: channelName}, nil
}

func readStringCI(root map[string]any, name string) string {
	if s, ok := lookupStringCI(root, name); ok {
		return s
	}
	for k, v := range root {
		if strings.EqualFold(k, "content") {
			if contentMap, ok := v.(map[string]any); ok {
				if s, ok := lookupStringCI(contentMap, name); ok {
					return s
				}
			}
		}
	}
	return ""
}

func lookupStringCI(m map[string]any, name string) (string, bool) {
	for k, v := range m {
		if strings.EqualFold(k, name) {
			if s, ok := v.(string); ok {
				return s, true
			}
		}
	}
	return "", false
}
