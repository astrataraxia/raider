package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/astrataraxia/raider/internal/config"
	"github.com/astrataraxia/raider/internal/live"
	"github.com/astrataraxia/raider/internal/platform"
	"github.com/astrataraxia/raider/internal/store"
)

func newTestServer(t *testing.T, cfg config.Config) (*Server, *httptest.Server) {
	t.Helper()
	ctx := context.Background()
	dataDir := t.TempDir()
	cfg.Database.Path = filepath.Join(dataDir, "raider.db")
	db, err := store.NewDB(cfg.Database.Path)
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
		Snapshots:  live.NewSnapshotStore(live.AllPlatforms),
		Registry:   live.NewRegistry(),
		StatusLog:  live.NewStatusLog(),
		AuthClient: platform.NewChzzkClient(nil, "", cfg.Chzzk, nil),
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
	st, _ := live.NewStream(live.PlatformChzzk, "123", "ch1", "Tester", "Playing Go", 1200, "https://img/1.jpg", "https://chzzk.naver.com/live/ch1", []string{"Go", "Dev"}, now)
	srv.Snapshots.ApplySuccess(live.PlatformChzzk, []live.Stream{st}, now, nil)
	srv.Snapshots.ApplySuccess(live.PlatformSoop, nil, now, nil)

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
	st, _ := live.NewStream(live.PlatformChzzk, "123", "ch1", "Tester", "Live", 500, "", "https://chzzk.naver.com/live/ch1", nil, now)
	srv.Snapshots.ApplySuccess(live.PlatformChzzk, []live.Stream{st}, now, nil)
	srv.Snapshots.ApplySuccess(live.PlatformSoop, nil, now, nil)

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
	var favs []store.FavoriteView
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
	st, _ := live.NewStream(live.PlatformChzzk, "123", "ch1", "Tester", "Live", 500, "", "https://chzzk.naver.com/live/ch1", nil, now)
	srv.Snapshots.ApplySuccess(live.PlatformChzzk, []live.Stream{st}, now, nil)
	srv.Snapshots.ApplySuccess(live.PlatformSoop, nil, now, nil)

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
