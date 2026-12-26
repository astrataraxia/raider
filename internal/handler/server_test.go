package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/astrataraxia/raider/internal/config"
	"github.com/astrataraxia/raider/internal/model"
	"github.com/astrataraxia/raider/internal/repository"
	"github.com/astrataraxia/raider/internal/service"
)

func newTestServer(t *testing.T, cfg config.Config) (*Server, *httptest.Server) {
	t.Helper()
	ctx := context.Background()
	dataDir := t.TempDir()
	cfg.Database.Path = filepath.Join(dataDir, "raider.db")
	db, err := repository.NewDB(cfg.Database.Path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Initialize(ctx); err != nil {
		t.Fatal(err)
	}
	srv, err := NewServer(Dependencies{
		Config:     cfg,
		DB:         db,
		Snapshots:  service.NewSnapshotStore(model.AllPlatforms),
		Registry:   service.NewRegistry(),
		StatusLog:  service.NewStatusLog(),
		AuthClient: service.NewChzzkClient(nil, "", cfg.Chzzk, nil),
		StaticDir:  filepath.Join("..", "..", "wwwroot"),
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return srv, ts
}

func extractCSRF(t *testing.T, html string) string {
	t.Helper()
	re := regexp.MustCompile(`name="__RequestVerificationToken" value="([^"]+)"`)
	m := re.FindStringSubmatch(html)
	if len(m) < 2 {
		t.Fatalf("CSRF token not found in HTML")
	}
	return m[1]
}

func TestHealthAndRefreshStatusAndPages(t *testing.T) {
	srv, ts := newTestServer(t, config.Default())

	res, err := http.Get(ts.URL + "/health/live")
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK || res.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("/health/live = %d cc=%q", res.StatusCode, res.Header.Get("Cache-Control"))
	}
	res.Body.Close()

	res, err = http.Get(ts.URL + "/health/ready")
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("/health/ready before ready = %d, want 503", res.StatusCode)
	}
	res.Body.Close()

	now := time.Now().UTC()
	st, _ := model.NewStream(model.PlatformChzzk, "123", "ch1", "Tester", "Playing Go", 1200, "https://img/1.jpg", "https://chzzk.naver.com/live/ch1", []string{"Go", "Dev"}, now)
	srv.Snapshots.ApplySuccess(model.PlatformChzzk, []model.Stream{st}, now, nil)
	srv.Snapshots.ApplySuccess(model.PlatformSoop, nil, now, nil)

	res, err = http.Get(ts.URL + "/health/ready")
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("/health/ready after ready = %d, want 200", res.StatusCode)
	}
	res.Body.Close()

	res, err = http.Get(ts.URL + "/api/refresh/status")
	if err != nil {
		t.Fatal(err)
	}
	var rs struct {
		IsRefreshing    bool   `json:"isRefreshing"`
		SnapshotVersion string `json:"snapshotVersion"`
		Platforms       []struct {
			Platform string `json:"platform"`
			Result   string `json:"result"`
		} `json:"platforms"`
	}
	if err := json.NewDecoder(res.Body).Decode(&rs); err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if rs.SnapshotVersion != "2" || len(rs.Platforms) != 2 || rs.Platforms[0].Platform != "Chzzk" || rs.Platforms[0].Result != "Success" {
		t.Fatalf("unexpected refresh status: %+v", rs)
	}

	for _, p := range []string{"/", "/status", "/recap", "/css/site.css"} {
		r, err := http.Get(ts.URL + p)
		if err != nil {
			t.Fatal(err)
		}
		if r.StatusCode != http.StatusOK {
			t.Fatalf("GET %s = %d", p, r.StatusCode)
		}
		r.Body.Close()
	}
}

func TestFavoritesCRUDAndCSRF(t *testing.T) {
	srv, ts := newTestServer(t, config.Default())
	now := time.Now().UTC()
	st, _ := model.NewStream(model.PlatformChzzk, "123", "ch1", "Tester", "Live", 500, "", "https://chzzk.naver.com/live/ch1", nil, now)
	srv.Snapshots.ApplySuccess(model.PlatformChzzk, []model.Stream{st}, now, nil)
	srv.Snapshots.ApplySuccess(model.PlatformSoop, nil, now, nil)

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	res, err := client.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	bodyBytes, _ := io.ReadAll(res.Body)
	res.Body.Close()
	csrf := extractCSRF(t, string(bodyBytes))

	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/favorites/chzzk/ch1", nil)
	rNoCSRF, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	rNoCSRF.Body.Close()
	if rNoCSRF.StatusCode != http.StatusBadRequest {
		t.Fatalf("PUT without CSRF = %d, want 400", rNoCSRF.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodPut, ts.URL+"/api/favorites/chzzk/ch1", nil)
	req.Header.Set("RequestVerificationToken", csrf)
	rPut, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	rPut.Body.Close()
	if rPut.StatusCode != http.StatusNoContent {
		t.Fatalf("PUT with CSRF = %d, want 204", rPut.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodPut, ts.URL+"/api/favorites/chzzk/ch1/category", bytes.NewBufferString(`{"category":"게임"}`))
	req.Header.Set("RequestVerificationToken", csrf)
	req.Header.Set("Content-Type", "application/json")
	rCat, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	rCat.Body.Close()
	if rCat.StatusCode != http.StatusNoContent {
		t.Fatalf("PUT category = %d, want 204", rCat.StatusCode)
	}

	rFavs, err := client.Get(ts.URL + "/api/favorites")
	if err != nil {
		t.Fatal(err)
	}
	var favs []model.FavoriteView
	if err := json.NewDecoder(rFavs.Body).Decode(&favs); err != nil {
		t.Fatal(err)
	}
	rFavs.Body.Close()
	if len(favs) != 1 || favs[0].Status != "live" || favs[0].Category != "게임" {
		t.Fatalf("unexpected favorites: %+v", favs)
	}

	req, _ = http.NewRequest(http.MethodDelete, ts.URL+"/api/favorites/chzzk/ch1", nil)
	req.Header.Set("RequestVerificationToken", csrf)
	rDel, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	rDel.Body.Close()
	if rDel.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE = %d, want 204", rDel.StatusCode)
	}
}

func TestOAuthLoginRedirectAndMissingCreds(t *testing.T) {
	cfg := config.Default()
	_, ts := newTestServer(t, cfg)
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	res, err := client.Get(ts.URL + "/auth/chzzk")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("/auth/chzzk unconfigured = %d, want 503", res.StatusCode)
	}

	cfg.Chzzk = config.ChzzkOptions{ClientID: "cid", ClientSecret: "sec", RedirectURI: "http://localhost/auth/chzzk/callback"}
	_, ts2 := newTestServer(t, cfg)
	res2, err := client.Get(ts2.URL + "/auth/chzzk")
	if err != nil {
		t.Fatal(err)
	}
	res2.Body.Close()
	if res2.StatusCode != http.StatusFound || !strings.HasPrefix(res2.Header.Get("Location"), "https://chzzk.naver.com/account-interlock") {
		t.Fatalf("unexpected OAuth redirect: %d %q", res2.StatusCode, res2.Header.Get("Location"))
	}
}

func TestSecurityHeadersDirListingBodyLimitAndForms(t *testing.T) {
	srv, ts := newTestServer(t, config.Default())
	now := time.Now().UTC()
	st, _ := model.NewStream(model.PlatformChzzk, "123", "ch1", "Tester", "Live", 500, "", "https://chzzk.naver.com/live/ch1", nil, now)
	srv.Snapshots.ApplySuccess(model.PlatformChzzk, []model.Stream{st}, now, nil)
	srv.Snapshots.ApplySuccess(model.PlatformSoop, nil, now, nil)

	jar, _ := cookiejar.New(nil)
	client := &http.Client{
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	for _, ep := range []string{"/", "/api/favorites"} {
		res, err := client.Get(ts.URL + ep)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.Header.Get("X-Content-Type-Options") != "nosniff" ||
			res.Header.Get("Referrer-Policy") != "strict-origin-when-cross-origin" ||
			res.Header.Get("X-Frame-Options") != "DENY" {
			t.Fatalf("%s missing security headers", ep)
		}
	}

	for _, dirPath := range []string{"/js/", "/css/"} {
		res, err := client.Get(ts.URL + dirPath)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusNotFound {
			t.Fatalf("GET %s = %d, want 404", dirPath, res.StatusCode)
		}
	}

	res, err := client.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	bodyBytes, _ := io.ReadAll(res.Body)
	res.Body.Close()
	csrf := extractCSRF(t, string(bodyBytes))

	bigJSON := `{"category":"` + strings.Repeat("a", 5000) + `"}`
	req, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/favorites/chzzk/ch1/category", bytes.NewBufferString(bigJSON))
	req.Header.Set("RequestVerificationToken", csrf)
	req.Header.Set("Content-Type", "application/json")
	rBig, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	rBig.Body.Close()
	if rBig.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized body = %d, want 413", rBig.StatusCode)
	}

	rRefBad, err := client.PostForm(ts.URL+"/?handler=Refresh", url.Values{"platform": {"chzzk"}})
	if err != nil {
		t.Fatal(err)
	}
	rRefBad.Body.Close()
	if rRefBad.StatusCode != http.StatusBadRequest {
		t.Fatalf("Refresh without CSRF = %d, want 400", rRefBad.StatusCode)
	}

	rRefOK, err := client.PostForm(ts.URL+"/?handler=Refresh", url.Values{"__RequestVerificationToken": {csrf}, "platform": {"chzzk"}, "q": {"test"}})
	if err != nil {
		t.Fatal(err)
	}
	rRefOK.Body.Close()
	if rRefOK.StatusCode != http.StatusFound || rRefOK.Header.Get("Location") != "/?platform=chzzk&q=test" {
		t.Fatalf("Refresh with CSRF = %d %q", rRefOK.StatusCode, rRefOK.Header.Get("Location"))
	}

	rLogBad, err := client.PostForm(ts.URL+"/auth/logout", url.Values{})
	if err != nil {
		t.Fatal(err)
	}
	rLogBad.Body.Close()
	if rLogBad.StatusCode != http.StatusBadRequest {
		t.Fatalf("Logout without CSRF = %d, want 400", rLogBad.StatusCode)
	}

	rLogOK, err := client.PostForm(ts.URL+"/auth/logout", url.Values{"__RequestVerificationToken": {csrf}})
	if err != nil {
		t.Fatal(err)
	}
	rLogOK.Body.Close()
	if rLogOK.StatusCode != http.StatusFound || rLogOK.Header.Get("Location") != "/" {
		t.Fatalf("Logout with CSRF = %d %q", rLogOK.StatusCode, rLogOK.Header.Get("Location"))
	}
}

func TestIsHTTPSTrustedProxyCheck(t *testing.T) {
	reqLoopback := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
	reqLoopback.RemoteAddr = "127.0.0.1:12345"
	reqLoopback.Header.Set("X-Forwarded-Proto", "https")
	if !isHTTPS(reqLoopback) {
		t.Fatal("expected loopback X-Forwarded-Proto=https to be trusted")
	}

	reqPublic := httptest.NewRequest(http.MethodGet, "http://example.com/", nil)
	reqPublic.RemoteAddr = "203.0.113.10:12345"
	reqPublic.Header.Set("X-Forwarded-Proto", "https")
	if isHTTPS(reqPublic) {
		t.Fatal("expected untrusted public IP X-Forwarded-Proto=https to be ignored")
	}
}

type blockingSource struct {
	platform model.Platform
	release  <-chan struct{}
}

func (s *blockingSource) Platform() model.Platform { return s.platform }
func (s *blockingSource) Collect(ctx context.Context, _ service.PartialPublisher) ([]model.Stream, error) {
	select {
	case <-s.release:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	st, err := model.NewStream(s.platform, "b-refresh", "c-refresh", "스트리머", "갱신 테스트", 42, "", "https://chzzk.naver.com/live/c-refresh", nil, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	return []model.Stream{st}, nil
}

func TestRefreshMultipartFormDataAndPollingState(t *testing.T) {
	srv, ts := newTestServer(t, config.Default())
	release := make(chan struct{})
	service.NewWorker(&blockingSource{platform: model.PlatformChzzk, release: release}, srv.Snapshots, config.CollectionOptions{
		Enabled:           true,
		CollectionTimeout: 5 * time.Second,
	}, srv.Registry, srv.StatusLog, nil)

	jar, _ := cookiejar.New(nil)
	client := &http.Client{
		Jar: jar,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	resp, err := client.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	homeHTML, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	csrf := extractCSRF(t, string(homeHTML))

	postMultipart := func(fields map[string]string) *http.Response {
		t.Helper()
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for k, v := range fields {
			if err := mw.WriteField(k, v); err != nil {
				t.Fatal(err)
			}
		}
		if err := mw.Close(); err != nil {
			t.Fatal(err)
		}
		req, err := http.NewRequest(http.MethodPost, ts.URL+"/?handler=Refresh", &buf)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Accept", "text/html")
		req.Header.Set("X-Requested-With", "fetch")
		r, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	rBad := postMultipart(map[string]string{"platform": "chzzk"})
	rBad.Body.Close()
	if rBad.StatusCode != http.StatusBadRequest {
		close(release)
		t.Fatalf("multipart Refresh without CSRF = %d, want 400", rBad.StatusCode)
	}

	rOK := postMultipart(map[string]string{
		"__RequestVerificationToken": csrf,
		"platform":                   "chzzk",
		"q":                          "test",
	})
	rOK.Body.Close()
	if rOK.StatusCode != http.StatusFound || rOK.Header.Get("Location") != "/?platform=chzzk&q=test" {
		close(release)
		t.Fatalf("multipart Refresh with CSRF = %d %q, want 302 /?platform=chzzk&q=test", rOK.StatusCode, rOK.Header.Get("Location"))
	}

	rFollow, err := client.Get(ts.URL + rOK.Header.Get("Location"))
	if err != nil {
		close(release)
		t.Fatal(err)
	}
	followHTML, _ := io.ReadAll(rFollow.Body)
	rFollow.Body.Close()
	if !strings.Contains(string(followHTML), `data-refreshing="true"`) {
		close(release)
		t.Fatalf("expected redirected page to render data-refreshing=\"true\"")
	}

	close(release)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		rStat, err := client.Get(ts.URL + "/api/refresh/status")
		if err != nil {
			t.Fatal(err)
		}
		var status struct {
			IsRefreshing    bool   `json:"isRefreshing"`
			SnapshotVersion string `json:"snapshotVersion"`
		}
		if err := json.NewDecoder(rStat.Body).Decode(&status); err != nil {
			rStat.Body.Close()
			t.Fatal(err)
		}
		rStat.Body.Close()
		if !status.IsRefreshing && status.SnapshotVersion != "0" {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("refresh status did not settle with updated snapshotVersion")
}

// TestFrontendRefreshAndFormContracts verifies the real contract between
// wwwroot/js/refresh.js, wwwroot/js/favorites-api.js, the rendered HTML
// templates, and the Go HTTP handlers without any external browser dependency.
func TestFrontendRefreshAndFormContracts(t *testing.T) {
	refreshJSBytes, err := os.ReadFile(filepath.Join("..", "..", "wwwroot", "js", "refresh.js"))
	if err != nil {
		t.Fatalf("read refresh.js: %v", err)
	}
	refreshJS := string(refreshJSBytes)

	srv, ts := newTestServer(t, config.Default())
	now := time.Now().UTC()
	st, _ := model.NewStream(model.PlatformChzzk, "b1", "ch1", "스트리머", "방송", 100, "", "https://chzzk.naver.com/live/ch1", []string{"RPG"}, now)
	srv.Snapshots.ApplySuccess(model.PlatformChzzk, []model.Stream{st}, now, nil)
	srv.Snapshots.ApplySuccess(model.PlatformSoop, nil, now, nil)

	release := make(chan struct{})
	service.NewWorker(&blockingSource{platform: model.PlatformChzzk, release: release}, srv.Snapshots, config.CollectionOptions{
		Enabled:           true,
		CollectionTimeout: 5 * time.Second,
	}, srv.Registry, srv.StatusLog, nil)
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}

	initialURL := ts.URL + "/?platform=chzzk&tag=RPG&q=test&fav=true&cat=" + url.QueryEscape("기본")
	resp, err := client.Get(initialURL)
	if err != nil {
		t.Fatal(err)
	}
	htmlBytes, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	html := string(htmlBytes)

	// 1. Every selector replaced by refresh.js must exist in the rendered HTML.
	selRe := regexp.MustCompile(`replaceSelector\(nextDocument,\s*"([^"]+)"\)`)
	selMatches := selRe.FindAllStringSubmatch(refreshJS, -1)
	if len(selMatches) == 0 {
		t.Fatal("expected replaceSelector calls in refresh.js")
	}
	assertHasSelector := func(doc, sel string) {
		t.Helper()
		var needle string
		switch {
		case strings.HasPrefix(sel, "."):
			needle = strings.TrimPrefix(sel, ".")
		case strings.HasPrefix(sel, "[") && strings.HasSuffix(sel, "]"):
			needle = strings.TrimSuffix(strings.TrimPrefix(sel, "["), "]")
		default:
			t.Fatalf("unsupported selector in refresh.js: %q", sel)
		}
		if !strings.Contains(doc, needle) {
			t.Fatalf("rendered HTML missing refresh.js selector %q (needle %q)", sel, needle)
		}
	}
	for _, m := range selMatches {
		assertHasSelector(html, m[1])
	}

	// 2. Parse the actual <form ... data-refresh-form> action and hidden inputs.
	formRe := regexp.MustCompile(`(?s)<form\b[^>]*action="([^"]+)"[^>]*data-refresh-form[^>]*>(.*?)</form>`)
	fm := formRe.FindStringSubmatch(html)
	if len(fm) < 3 {
		t.Fatalf("refresh form with data-refresh-form not found in rendered HTML")
	}
	formAction, formBody := fm[1], fm[2]

	inputRe := regexp.MustCompile(`<input\b[^>]*type="hidden"[^>]*name="([^"]+)"[^>]*value="([^"]*)"`)
	inputs := inputRe.FindAllStringSubmatch(formBody, -1)
	if len(inputs) == 0 {
		t.Fatal("expected hidden inputs inside refresh form")
	}

	// 3. Submit using the exact encoding refresh.js uses (FormData => multipart/form-data).
	var req *http.Request
	if strings.Contains(refreshJS, "new FormData(form)") {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		for _, in := range inputs {
			if err := mw.WriteField(in[1], in[2]); err != nil {
				t.Fatal(err)
			}
		}
		if err := mw.Close(); err != nil {
			t.Fatal(err)
		}
		req, err = http.NewRequest(http.MethodPost, ts.URL+formAction, &buf)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", mw.FormDataContentType())
	} else {
		vals := url.Values{}
		for _, in := range inputs {
			vals.Set(in[1], in[2])
		}
		req, err = http.NewRequest(http.MethodPost, ts.URL+formAction, strings.NewReader(vals.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req.Header.Set("Accept", "text/html")
	req.Header.Set("X-Requested-With", "fetch")

	refResp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	refHTMLBytes, _ := io.ReadAll(refResp.Body)
	refResp.Body.Close()
	if refResp.StatusCode != http.StatusOK {
		t.Fatalf("refresh form POST (following redirect like fetch) = %d, want 200", refResp.StatusCode)
	}
	finalQ := refResp.Request.URL.Query()
	for k, want := range map[string]string{"platform": "chzzk", "tag": "RPG", "q": "test", "fav": "true", "cat": "기본"} {
		if got := finalQ.Get(k); got != want {
			t.Fatalf("redirected query %q = %q, want %q", k, got, want)
		}
	}
	refHTML := string(refHTMLBytes)
	if !strings.Contains(refHTML, `data-refreshing="true"`) {
		t.Fatal("refreshed HTML did not render data-refreshing=\"true\" for polling")
	}
	for _, m := range selMatches {
		assertHasSelector(refHTML, m[1])
	}

	// 4. Verify the status endpoint URL referenced by refresh.js returns the fields it expects.
	statusRe := regexp.MustCompile(`fetch\("(/api/[^"]+)"`)
	sm := statusRe.FindStringSubmatch(refreshJS)
	if len(sm) < 2 {
		t.Fatal("expected /api/... fetch URL in refresh.js")
	}
	statResp, err := client.Get(ts.URL + sm[1])
	if err != nil {
		t.Fatal(err)
	}
	var rawStatus map[string]any
	if err := json.NewDecoder(statResp.Body).Decode(&rawStatus); err != nil {
		statResp.Body.Close()
		t.Fatal(err)
	}
	statResp.Body.Close()
	for _, key := range []string{"isRefreshing", "snapshotVersion", "platforms"} {
		if _, ok := rawStatus[key]; !ok {
			t.Fatalf("%s response missing key %q: %+v", sm[1], key, rawStatus)
		}
	}
	if rawStatus["isRefreshing"] != true {
		t.Fatalf("expected isRefreshing=true while worker is blocked, got %v", rawStatus["isRefreshing"])
	}

	// 5. Verify [data-antiforgery-token] contract used by favorites-api.js readToken().
	antiRe := regexp.MustCompile(`data-antiforgery-token[^>]*>\s*<input[^>]*value="([^"]+)"`)
	am := antiRe.FindStringSubmatch(html)
	if len(am) < 2 || am[1] == "" {
		t.Fatal("rendered HTML missing [data-antiforgery-token] input value for favorites-api.js")
	}
	favReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/favorites/chzzk/ch1", nil)
	favReq.Header.Set("RequestVerificationToken", am[1])
	favResp, err := client.Do(favReq)
	if err != nil {
		t.Fatal(err)
	}
	favResp.Body.Close()
	if favResp.StatusCode != http.StatusNoContent {
		t.Fatalf("PUT favorite using data-antiforgery-token = %d, want 204", favResp.StatusCode)
	}
}

func TestFormatInt64MinInt(t *testing.T) {
	if got := formatInt64(math.MinInt64); got != "-9,223,372,036,854,775,808" {
		t.Fatalf("formatInt64(MinInt64) = %q", got)
	}
	if got := formatInt64(-1234567); got != "-1,234,567" {
		t.Fatalf("formatInt64(-1234567) = %q", got)
	}
}

func TestOAuthCallbackCSRF(t *testing.T) {
	oauthStub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/v1/token":
			_, _ = w.Write([]byte(`{"accessToken":"tok"}`))
		case "/open/v1/users/me":
			_, _ = w.Write([]byte(`{"channelId":"viewer1","channelName":"ViewerOne"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer oauthStub.Close()

	cfg := config.Default()
	cfg.Chzzk = config.ChzzkOptions{ClientID: "cid", ClientSecret: "sec", RedirectURI: "http://localhost/auth/chzzk/callback"}
	srv, ts := newTestServer(t, cfg)
	srv.AuthClient = service.NewChzzkClient(oauthStub.Client(), oauthStub.URL, cfg.Chzzk, nil)

	state, err := srv.oauthState.Issue()
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	// Missing cookie must be rejected without consuming state.
	resNoCookie, err := client.Get(ts.URL + "/auth/chzzk/callback?code=abc&state=" + state)
	if err != nil {
		t.Fatal(err)
	}
	resNoCookie.Body.Close()
	if resNoCookie.StatusCode != http.StatusFound || resNoCookie.Header.Get("Location") != "/recap?login=failed" {
		t.Fatalf("callback without cookie = %d %q", resNoCookie.StatusCode, resNoCookie.Header.Get("Location"))
	}

	// Matching cookie must succeed.
	reqOK, _ := http.NewRequest(http.MethodGet, ts.URL+"/auth/chzzk/callback?code=abc&state="+state, nil)
	reqOK.AddCookie(&http.Cookie{Name: oauthStateCookieName, Value: state})
	resOK, err := client.Do(reqOK)
	if err != nil {
		t.Fatal(err)
	}
	resOK.Body.Close()
	if resOK.StatusCode != http.StatusFound || resOK.Header.Get("Location") != "/recap" {
		t.Fatalf("callback with matching cookie = %d %q", resOK.StatusCode, resOK.Header.Get("Location"))
	}
}

func TestStaticCacheAndCSP(t *testing.T) {
	_, ts := newTestServer(t, config.Default())

	resVer, err := http.Get(ts.URL + "/css/site.css?v=abc123")
	if err != nil {
		t.Fatal(err)
	}
	resVer.Body.Close()
	if cc := resVer.Header.Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Fatalf("versioned asset Cache-Control = %q, want immutable", cc)
	}

	resPlain, err := http.Get(ts.URL + "/css/site.css")
	if err != nil {
		t.Fatal(err)
	}
	resPlain.Body.Close()
	if cc := resPlain.Header.Get("Cache-Control"); cc != "no-cache" {
		t.Fatalf("unversioned asset Cache-Control = %q, want no-cache", cc)
	}

	resHome, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resHome.Body)
	resHome.Body.Close()
	csp := resHome.Header.Get("Content-Security-Policy")
	m := regexp.MustCompile(`'nonce-([^']+)'`).FindStringSubmatch(csp)
	if len(m) < 2 || !strings.Contains(string(body), `nonce="`+m[1]+`"`) {
		t.Fatalf("CSP nonce mismatch: header=%q", csp)
	}
}

func TestSortCategoryAndRecapRange(t *testing.T) {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	srv, ts := newTestServer(t, config.Default())
	srv.Now = func() time.Time { return now }

	s1, _ := model.NewStream(model.PlatformSoop, "b1", "s1", "Alpha", "T1", 500, "", "https://play.sooplive.com/s1/b1", nil, now)
	s2, _ := model.NewStream(model.PlatformChzzk, "b2", "c1", "Zeta", "T2", 100, "", "https://chzzk.naver.com/live/c1", nil, now)
	srv.Snapshots.ApplySuccess(model.PlatformSoop, []model.Stream{s1}, now, nil)
	srv.Snapshots.ApplySuccess(model.PlatformChzzk, []model.Stream{s2}, now, nil)

	// Sort by platform puts CHZZK before SOOP despite lower viewers.
	resSort, err := http.Get(ts.URL + "/?sort=platform")
	if err != nil {
		t.Fatal(err)
	}
	sortHTML, _ := io.ReadAll(resSort.Body)
	resSort.Body.Close()
	if strings.Index(string(sortHTML), "Zeta") > strings.Index(string(sortHTML), "Alpha") {
		t.Fatal("expected ?sort=platform to order CHZZK (Zeta) before SOOP (Alpha)")
	}

	// Category rename & delete API.
	_ = srv.DB.UpsertFavorite(context.Background(), model.Favorite{Platform: model.PlatformChzzk, ChannelID: "c1", StreamerName: "Zeta", Category: "게임"})
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	rHome, _ := client.Get(ts.URL + "/")
	homeBytes, _ := io.ReadAll(rHome.Body)
	rHome.Body.Close()
	csrf := extractCSRF(t, string(homeBytes))

	reqRen, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/favorites/categories/"+url.PathEscape("게임"), bytes.NewBufferString(`{"name":"RPG"}`))
	reqRen.Header.Set("RequestVerificationToken", csrf)
	rRen, err := client.Do(reqRen)
	if err != nil || rRen.StatusCode != http.StatusNoContent {
		t.Fatalf("rename category = %v, %v", rRen, err)
	}
	rRen.Body.Close()

	reqDel, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/favorites/categories/RPG", nil)
	reqDel.Header.Set("RequestVerificationToken", csrf)
	rDel, err := client.Do(reqDel)
	if err != nil || rDel.StatusCode != http.StatusNoContent {
		t.Fatalf("delete category = %v, %v", rDel, err)
	}
	rDel.Body.Close()

	// Hybrid recap range filter: veteran badge uses all-time first-seen, totals use 30d window.
	_ = srv.DB.IncrementChatCounts(context.Background(), []model.ChatDelta{
		{ChannelID: "c1", SenderChannelID: "me", DateYMD: 20260101, Delta: 100},
		{ChannelID: "c1", SenderChannelID: "me", DateYMD: 20261225, Delta: 7},
		{ChannelID: "c1", SenderChannelID: "latecomer", DateYMD: 20261220, Delta: 50},
	})
	rec := httptest.NewRecorder()
	srv.setSession(rec, httptest.NewRequest(http.MethodGet, "/", nil), "me", "MeUser")
	reqRecap, _ := http.NewRequest(http.MethodGet, ts.URL+"/recap?range=30d", nil)
	for _, c := range rec.Result().Cookies() {
		reqRecap.AddCookie(c)
	}
	rRecap, err := client.Do(reqRecap)
	if err != nil {
		t.Fatal(err)
	}
	recapBody, _ := io.ReadAll(rRecap.Body)
	rRecap.Body.Close()
	html := string(recapBody)
	if !strings.Contains(html, "2026-01-01") || !strings.Contains(html, "고인물") || !strings.Contains(html, "채팅 7건 중 7건") {
		t.Fatalf("unexpected 30d hybrid recap HTML: %s", html)
	}
}
