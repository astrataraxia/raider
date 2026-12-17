package handler

import (
	"cmp"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"maps"
	"math"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/astrataraxia/raider/internal/config"
	"github.com/astrataraxia/raider/internal/model"
	"github.com/astrataraxia/raider/internal/repository"
	"github.com/astrataraxia/raider/internal/service"
	"github.com/astrataraxia/raider/pkg/apperr"
	"github.com/astrataraxia/raider/pkg/util"
)

//go:embed templates/*.html
var templateFS embed.FS

const (
	pageSize             = 120
	recapCookieName      = "raider-recap"
	csrfCookieName       = "raider-csrf"
	oauthStateCookieName = "raider-oauth-state"
	recapMaxAge          = 30 * 24 * time.Hour
)

type Dependencies struct {
	Config     config.Config
	DB         *repository.DB
	Snapshots  *service.SnapshotStore
	Registry   *service.Registry
	StatusLog  *service.StatusLog
	ChatWorker *service.ChatWorker
	AuthClient *service.ChzzkClient
	StaticDir  string
	StartedAt  time.Time
	Now        func() time.Time
}

type Server struct {
	Dependencies
	key         []byte
	aead        cipher.AEAD
	oauthState  *service.OAuthStateStore
	tmpl        *template.Template
	assetHashes sync.Map
	mux         *http.ServeMux
}

func NewServer(deps Dependencies) (*Server, error) {
	if deps.Now == nil {
		deps.Now = func() time.Time { return time.Now().UTC() }
	}
	if deps.StartedAt.IsZero() {
		deps.StartedAt = deps.Now()
	}
	if strings.TrimSpace(deps.StaticDir) == "" {
		for _, c := range []string{"wwwroot", "/wwwroot", "../wwwroot", "../../wwwroot"} {
			if info, err := os.Stat(c); err == nil && info.IsDir() {
				deps.StaticDir = c
				break
			}
		}
	}
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	if dir := strings.TrimSpace(deps.Config.DataDir()); dir != "" {
		kp := filepath.Join(dir, "dp-keys", "raider-go.key")
		if raw, err := os.ReadFile(kp); err == nil && len(raw) == 32 {
			key = raw
		} else if os.MkdirAll(filepath.Dir(kp), 0o700) == nil {
			_ = os.WriteFile(kp, key, 0o600)
		}
	}
	block, _ := aes.NewCipher(key)
	aead, _ := cipher.NewGCM(block)
	s := &Server{Dependencies: deps, key: key, aead: aead, oauthState: service.NewOAuthStateStore(deps.Now)}
	tmpl, err := template.New("root").Funcs(template.FuncMap{
		"formatInt": func(n int) string { return formatInt64(int64(n)) }, "formatInt64": formatInt64,
		"formatPct": func(v float64) string { return strconv.Itoa(int(math.Round(v * 100))) },
		"joinTags":  func(tags []string) string { return strings.Join(tags, "\x1f") }, "eqFold": strings.EqualFold,
		"add": func(a, b int) int { return a + b }, "sub": func(a, b int) int { return a - b },
		"indexURL": buildIndexURL, "assetURL": s.assetURL,
	}).ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("parse templates: %w", err)
	}
	s.tmpl, s.mux = tmpl, http.NewServeMux()
	for pat, h := range map[string]http.HandlerFunc{
		"/": s.handleRoot, "GET /recap": s.handleRecap, "GET /status": s.handleStatus,
		"GET /favicon.ico":        func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/favicon.svg", 302) },
		"GET /health/live":        func(w http.ResponseWriter, r *http.Request) { s.writeHealth(w, r, false) },
		"GET /health/ready":       func(w http.ResponseWriter, r *http.Request) { s.writeHealth(w, r, true) },
		"GET /api/refresh/status": s.handleRefreshStatus, "GET /api/favorites": s.handleGetFavorites,
		"PUT /api/favorites/{platform}/{channelId}": s.handlePutFavorite, "DELETE /api/favorites/{platform}/{channelId}": s.handleDeleteFavorite,
		"PUT /api/favorites/{platform}/{channelId}/category": s.handlePutFavoriteCategory,
		"GET /auth/chzzk": s.handleChzzkLogin, "GET /auth/chzzk/callback": s.handleChzzkCallback, "POST /auth/logout": s.handleLogout,
	} {
		s.mux.HandleFunc(pat, h)
	}
	if s.StaticDir != "" {
		fs := http.FileServer(noDirFS{http.Dir(s.StaticDir)})
		for _, p := range []string{"GET /css/", "GET /js/", "GET /favicon.svg"} {
			s.mux.Handle(p, fs)
		}
	}
	return s, nil
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("X-Frame-Options", "DENY")
		s.mux.ServeHTTP(w, r)
	})
}

type noDirFS struct{ fs http.FileSystem }

func (n noDirFS) Open(name string) (http.File, error) {
	f, err := n.fs.Open(name)
	if err != nil {
		return nil, err
	}
	if info, err := f.Stat(); err != nil || info.IsDir() {
		_ = f.Close()
		return nil, cmp.Or(err, os.ErrNotExist)
	}
	return f, nil
}

func setCookie(w http.ResponseWriter, r *http.Request, name, val string, maxAge int) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: val, Path: "/", MaxAge: maxAge, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: isHTTPS(r)})
}

func isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("RAIDER_TRUST_PROXY")), "true") {
		return true
	}
	remote := strings.TrimSpace(r.RemoteAddr)
	if ap, err := netip.ParseAddrPort(remote); err == nil {
		return ap.Addr().IsLoopback() || ap.Addr().IsPrivate()
	}
	a, err := netip.ParseAddr(remote)
	return err == nil && (a.IsLoopback() || a.IsPrivate())
}

func (s *Server) sign(p string) string {
	mac := hmac.New(sha256.New, s.key)
	mac.Write([]byte(p))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (s *Server) verifyCSRF(tok string) bool {
	p, sig, ok := strings.Cut(tok, ".")
	return ok && p != "" && sig != "" && hmac.Equal([]byte(sig), []byte(s.sign(p)))
}

func (s *Server) ensureCSRF(w http.ResponseWriter, r *http.Request) string {
	if c, err := r.Cookie(csrfCookieName); err == nil && s.verifyCSRF(c.Value) {
		return c.Value
	}
	raw := make([]byte, 24)
	_, _ = rand.Read(raw)
	p := base64.RawURLEncoding.EncodeToString(raw)
	tok := p + "." + s.sign(p)
	setCookie(w, r, csrfCookieName, tok, 0)
	return tok
}

func parseRequestForm(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(r.Header.Get("Content-Type"))), "multipart/form-data") {
		return r.ParseMultipartForm(64 << 10)
	}
	return r.ParseForm()
}

func (s *Server) validCSRF(r *http.Request) bool {
	c, err := r.Cookie(csrfCookieName)
	prov := cmp.Or(strings.TrimSpace(r.Header.Get("RequestVerificationToken")), strings.TrimSpace(r.FormValue("__RequestVerificationToken")))
	return err == nil && s.verifyCSRF(c.Value) && prov != "" && subtle.ConstantTimeCompare([]byte(c.Value), []byte(prov)) == 1
}

func (s *Server) setSession(w http.ResponseWriter, r *http.Request, cid, name string) {
	plain, err := json.Marshal(model.RecapSession{ChannelID: cid, ChannelName: name, ExpiresAt: s.Now().Add(recapMaxAge).Unix()})
	nonce := make([]byte, s.aead.NonceSize())
	if err == nil {
		if _, err := rand.Read(nonce); err == nil {
			setCookie(w, r, recapCookieName, base64.RawURLEncoding.EncodeToString(s.aead.Seal(nonce, nonce, plain, nil)), int(recapMaxAge.Seconds()))
		}
	}
}

func (s *Server) readSession(w http.ResponseWriter, r *http.Request) (*model.RecapSession, bool) {
	c, err := r.Cookie(recapCookieName)
	if err != nil || c.Value == "" {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(c.Value)
	ns := s.aead.NonceSize()
	if err != nil || len(raw) < ns {
		return nil, false
	}
	plain, err := s.aead.Open(nil, raw[:ns], raw[ns:], nil)
	var sess model.RecapSession
	if err != nil || json.Unmarshal(plain, &sess) != nil || sess.ChannelID == "" || s.Now().Unix() > sess.ExpiresAt {
		return nil, false
	}
	if time.Unix(sess.ExpiresAt, 0).Sub(s.Now()) < recapMaxAge/2 && w != nil {
		s.setSession(w, r, sess.ChannelID, sess.ChannelName)
	}
	return &sess, true
}

func (s *Server) assetURL(rel string) string {
	if s.StaticDir == "" {
		return rel
	}
	if v, ok := s.assetHashes.Load(rel); ok {
		return v.(string)
	}
	out := rel
	if data, err := os.ReadFile(filepath.Join(s.StaticDir, filepath.FromSlash(strings.TrimPrefix(rel, "/")))); err == nil {
		sum := sha256.Sum256(data)
		out = rel + "?v=" + hex.EncodeToString(sum[:6])
	}
	s.assetHashes.Store(rel, out)
	return out
}

func (s *Server) render(w http.ResponseWriter, name string, data any) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = s.tmpl.ExecuteTemplate(w, name, data)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodPost && strings.EqualFold(r.URL.Query().Get("handler"), "Refresh") {
		if parseRequestForm(w, r) != nil || !s.validCSRF(r) {
			http.Error(w, "Bad Request", 400)
			return
		}
		s.Registry.TriggerCollectAll()
		http.Redirect(w, r, buildIndexURL(r.FormValue("platform"), r.FormValue("tag"), r.FormValue("q"), strings.EqualFold(r.FormValue("fav"), "true"), r.FormValue("cat"), 0), 302)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method Not Allowed", 405)
		return
	}
	q := r.URL.Query()
	var selPlat *model.Platform
	platParam := ""
	if p, err := model.ParsePlatform(q.Get("platform")); err == nil {
		selPlat, platParam = &p, string(p)
	}
	tagParam, queryParam := strings.TrimSpace(q.Get("tag")), strings.TrimSpace(q.Get("q"))
	favOnly, catParam := strings.EqualFold(strings.TrimSpace(q.Get("fav")), "true"), ""
	if favOnly {
		catParam = strings.TrimSpace(q.Get("cat"))
	}
	snap := s.Snapshots.Current()
	favList, _ := s.DB.ListFavorites(r.Context())
	favRefs := make([]model.FavoriteRef, 0, len(favList))
	catSet, allowedFavs := map[string]struct{}{}, map[string]struct{}{}
	for _, f := range favList {
		favRefs = append(favRefs, model.FavoriteRef{Platform: f.Platform, ChannelID: f.ChannelID, Category: f.Category})
		if f.Category != "" {
			catSet[f.Category] = struct{}{}
		}
		if favOnly && (catParam == "" || strings.EqualFold(f.Category, catParam)) {
			allowedFavs[string(f.Platform)+":"+f.ChannelID] = struct{}{}
		}
	}
	favCats := slices.Sorted(maps.Keys(catSet))
	featured := service.BuildFeaturedPicks(snap.Streams, favRefs, nil)
	matched := snap.Search(selPlat, tagParam, queryParam)
	if favOnly {
		matched = slices.DeleteFunc(matched, func(st model.Stream) bool { _, ok := allowedFavs[string(st.Platform)+":"+st.ChannelID]; return !ok })
	}
	totalViewers := 0
	for _, st := range matched {
		totalViewers += st.ViewerCount
	}
	totalPages := max(1, (len(matched)+pageSize-1)/pageSize)
	pageNum, _ := strconv.Atoi(q.Get("p"))
	pageNum = min(max(pageNum, 1), totalPages)
	pageStreams := matched[(pageNum-1)*pageSize : min(len(matched), pageNum*pageSize)]
	hero := len(featured) == 0
	tiles := make([]map[string]any, len(pageStreams))
	for i, st := range pageStreams {
		tiles[i] = map[string]any{
			"Stream": st, "PlatformClass": string(st.Platform), "PlatformUpper": st.Platform.Label(),
			"Alt": st.StreamerName + "의 방송 썸네일", "Priority": hero && i == 0, "Eager": hero && i < 8, "TopTags": st.Tags[:min(len(st.Tags), 3)],
		}
	}
	allPop, ss := computePopularTags(snap.Streams, 30), s.syncState(snap)
	s.render(w, "index.html", map[string]any{
		"Header": map[string]any{
			"CurrentPage": "live", "StreamCount": len(matched), "HasStreamCount": true, "ShowRefresh": true,
			"IsRefreshing": ss.refreshing, "SyncWarning": ss.warning, "SyncTitle": ss.title, "SyncDetail": ss.detail,
			"Platform": platParam, "Tag": tagParam, "Query": queryParam, "FavoritesOnly": favOnly, "Category": catParam, "CSRFToken": s.ensureCSRF(w, r),
		},
		"FeaturedPicks": featured, "Platform": platParam, "Tag": tagParam, "Query": queryParam,
		"FavoritesOnly": favOnly, "SelectedCategory": catParam, "FavoriteCategories": favCats,
		"PopularTags": allPop[:min(len(allPop), 8)], "AllPopularTags": allPop,
		"TotalResultCount": len(matched), "TotalViewers": totalViewers, "PageNumber": pageNum, "TotalPages": totalPages,
		"Tiles": tiles, "IsRefreshing": ss.refreshing, "IsInitialCollection": !snap.IsReady() && !ss.initialFail,
		"HasInitialFailure": ss.initialFail, "HasPartialFailure": ss.partialFail,
		"HasConfigurationFailure": ss.configFail, "ConfigFailureText": ss.configFailText, "IsStale": ss.stale, "SnapshotVersion": snap.Version,
	})
}

func (s *Server) handleRecap(w http.ResponseWriter, r *http.Request) {
	sess, signedIn := s.readSession(w, r)
	vm := map[string]any{
		"Header":     map[string]any{"CurrentPage": "recap", "ShowLogout": signedIn, "CSRFToken": s.ensureCSRF(w, r)},
		"IsSignedIn": signedIn, "LoginFailed": !signedIn && strings.EqualFold(r.URL.Query().Get("login"), "failed"), "Recap": model.ViewerRecap{},
	}
	if !signedIn {
		s.render(w, "recap.html", vm)
		return
	}
	vm["ViewerName"] = sess.ChannelName
	_ = s.DB.RegisterTrackedViewer(r.Context(), sess.ChannelID, s.Now())
	days, err := s.DB.QueryViewerCounts(r.Context(), sess.ChannelID)
	if err != nil || len(days) == 0 {
		s.render(w, "recap.html", vm)
		return
	}
	names := map[string]string{}
	favs, _ := s.DB.ListFavorites(r.Context())
	for _, f := range favs {
		if f.Platform == model.PlatformChzzk {
			names[f.ChannelID] = f.StreamerName
		}
	}
	for _, st := range s.Snapshots.Current().Streams {
		if st.Platform == model.PlatformChzzk {
			names[st.ChannelID] = st.StreamerName
		}
	}
	homeID := service.BuildViewerRecap(sess.ChannelID, days, nil, nil, names).HomeChannelID
	bDays, _ := s.DB.QueryBroadcastDays(r.Context(), homeID)
	firstSeen, _ := s.DB.QueryChannelFirstSeen(r.Context(), homeID)
	full := service.BuildViewerRecap(sess.ChannelID, days, bDays, firstSeen, names)
	vm["Recap"], vm["CollectionStartedOn"] = full, full.HomeFirstSeen
	if len(full.Channels) > 0 {
		vm["HomeChannelCount"] = full.Channels[0].Count
	}
	var chRows, mBars []map[string]any
	for _, ch := range full.Channels {
		chRows = append(chRows, map[string]any{"Name": ch.Name, "Count": ch.Count, "SharePct": int(math.Round(float64(ch.Count) * 100 / float64(max(full.TotalChats, 1))))})
	}
	bars := full.Months[max(0, len(full.Months)-6):]
	maxCnt := int64(1)
	for _, m := range bars {
		maxCnt = max(maxCnt, m.Count)
	}
	for _, m := range bars {
		mBars = append(mBars, map[string]any{"Month": m.Month, "Count": m.Count, "HeightPct": max(8, int(math.Round(float64(m.Count)*100/float64(maxCnt))))})
	}
	vm["ChannelRows"], vm["MonthBars"] = chRows, mBars
	if len(bars) >= 2 {
		if d := bars[len(bars)-1].Count - bars[len(bars)-2].Count; d >= 0 {
			vm["MonthDeltaText"] = fmt.Sprintf("지난달보다 %s건 늘었습니다.", formatInt64(d))
		} else {
			vm["MonthDeltaText"] = fmt.Sprintf("지난달보다 %s건 줄었습니다.", formatInt64(-d))
		}
	}
	s.render(w, "recap.html", vm)
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	type row struct{ Label, Value string }
	snap := s.Snapshots.Current()
	ss, limitText := s.syncState(snap), ""
	if lim := util.MemoryLimitBytes(); lim != nil {
		limitText = formatBytes(*lim)
	}
	var platforms []map[string]any
	for _, p := range model.AllPlatforms {
		st := snap.Platforms[p]
		pill, cls, lead, last, dur := "대기", "is-warn", "첫 수집을 기다리고 있습니다.", "-", "-"
		if st.AttemptCompleted() {
			pill, cls, lead = "정상", "is-ok", "수집 완료"
			if st.Error != nil {
				pill, cls, lead = "오류", "is-bad", "마지막 수집 실패 ("+string(*st.Error)+")"
			}
		}
		if st.LastAttemptAt != nil {
			last = formatKoreanTime(*st.LastAttemptAt)
		}
		if st.LastDuration != nil {
			dur = fmt.Sprintf("%dms", st.LastDuration.Milliseconds())
		}
		platforms = append(platforms, map[string]any{
			"Name": p.Label(), "DotClass": string(p) + "-dot", "Pill": pill, "PillClass": cls, "Lead": lead,
			"Rows": []row{{"방송 수", formatInt64(int64(len(st.Streams)))}, {"마지막 시도", last}, {"소요 시간", dur}},
		})
	}
	chatCard := map[string]any{"Title": "CHZZK 채팅", "Pill": "비활성", "PillClass": "is-warn", "Lead": "채팅 수집이 꺼져 있습니다."}
	if s.ChatWorker != nil && s.ChatWorker.Enabled() {
		n := s.ChatWorker.ActiveSocketCount()
		rows := []row{{"연결 소켓", strconv.Itoa(n)}}
		if le := s.ChatWorker.LastError(); le != "" {
			rows = append(rows, row{"최근 오류", le})
		}
		chatCard = map[string]any{"Title": "CHZZK 채팅", "Pill": "정상", "PillClass": "is-ok", "Lead": fmt.Sprintf("활성 소켓 %d개", n), "Rows": rows}
	}
	storageCard := map[string]any{"Title": "SQLite 저장소", "Pill": "정상", "PillClass": "is-ok", "Lead": "읽기/쓰기 가능", "Rows": []row{{"경로", s.DB.Path()}}}
	if s.DB.CheckWritable(r.Context()) != nil {
		storageCard["Pill"], storageCard["PillClass"], storageCard["Lead"] = "오류", "is-bad", "저장소 접근 실패"
	}
	var warnings []map[string]any
	if s.StatusLog != nil {
		for _, ev := range s.StatusLog.Recent() {
			warnings = append(warnings, map[string]any{"ISOTime": ev.At.UTC().Format(time.RFC3339), "DisplayTime": formatKoreanTime(ev.At), "Platform": ev.Platform, "Operation": ev.Operation, "ErrorKind": ev.ErrorKind})
		}
	}
	s.render(w, "status.html", map[string]any{
		"Header":     map[string]any{"CurrentPage": "status", "IsRefreshing": ss.refreshing, "SyncWarning": ss.partialFail || ss.initialFail || ss.configFail, "SyncTitle": ss.title, "SyncDetail": ss.detail},
		"UptimeText": formatUptime(max(0, s.Now().Sub(s.StartedAt))), "MemoryText": formatBytes(util.MemoryBytes()),
		"MemoryLimitText": limitText, "Platforms": platforms, "Chat": chatCard, "Storage": storageCard, "Warnings": warnings,
	})
}

func (s *Server) writeHealth(w http.ResponseWriter, r *http.Request, includeSnapshots bool) {
	checks, overall := map[string]any{"process": map[string]any{"status": "Healthy", "durationMs": 0.1}}, "Healthy"
	check := func(name string, ok bool, dur time.Duration) {
		st := "Healthy"
		if !ok {
			st, overall = "Unhealthy", "Unhealthy"
		}
		checks[name] = map[string]any{"status": st, "durationMs": math.Round(float64(dur.Microseconds())/100) / 10}
	}
	t0 := time.Now()
	check("store", s.DB.CheckWritable(r.Context()) == nil, time.Since(t0))
	if includeSnapshots {
		t1 := time.Now()
		check("snapshots", s.Snapshots.Current().IsReady(), time.Since(t1))
	}
	w.Header().Set("Cache-Control", "no-store")
	code := 200
	if overall == "Unhealthy" {
		code = 503
	}
	writeJSON(w, code, map[string]any{"status": overall, "checks": checks})
}

func (s *Server) handleRefreshStatus(w http.ResponseWriter, r *http.Request) {
	snap := s.Snapshots.Current()
	var platforms []map[string]any
	for _, p := range model.AllPlatforms {
		st, res := snap.Platforms[p], "Pending"
		if st.AttemptCompleted() {
			res = "Success"
			if st.Error != nil {
				res = "Failure"
			}
		}
		var durMs, errKind any
		if st.LastDuration != nil {
			durMs = float64(st.LastDuration.Microseconds()) / 1000
		}
		if st.Error != nil {
			errKind = string(*st.Error)
		}
		platforms = append(platforms, map[string]any{"platform": p.DisplayName(), "result": res, "durationMs": durMs, "errorKind": errKind})
	}
	writeJSON(w, 200, map[string]any{"isRefreshing": s.Registry.IsAnyCollecting(), "snapshotVersion": strconv.FormatInt(snap.Version, 10), "platforms": platforms})
}

func (s *Server) handleGetFavorites(w http.ResponseWriter, r *http.Request) {
	if views, err := s.DB.ListFavoriteViews(r.Context(), s.Snapshots.Current(), s.Now()); err != nil {
		http.Error(w, "Service Unavailable", 503)
	} else {
		writeJSON(w, 200, views)
	}
}

func (s *Server) parseFavCSRF(w http.ResponseWriter, r *http.Request) (model.Platform, string, bool) {
	plat, err := model.ParsePlatform(r.PathValue("platform"))
	cid := strings.TrimSpace(r.PathValue("channelId"))
	if !s.validCSRF(r) || err != nil || cid == "" || len(cid) > 256 {
		http.Error(w, "Bad Request", 400)
		return "", "", false
	}
	return plat, cid, true
}

func (s *Server) handlePutFavorite(w http.ResponseWriter, r *http.Request) {
	plat, cid, ok := s.parseFavCSRF(w, r)
	if !ok {
		return
	}
	streams := s.Snapshots.Current().Streams
	if idx := slices.IndexFunc(streams, func(st model.Stream) bool { return st.Platform == plat && st.ChannelID == cid }); idx < 0 {
		http.Error(w, "Not Found", 404)
	} else if s.DB.UpsertFavorite(r.Context(), model.Favorite{Platform: plat, ChannelID: cid, StreamerName: streams[idx].StreamerName}) != nil {
		http.Error(w, "Service Unavailable", 503)
	} else {
		w.WriteHeader(204)
	}
}

func (s *Server) handleDeleteFavorite(w http.ResponseWriter, r *http.Request) {
	if plat, cid, ok := s.parseFavCSRF(w, r); ok {
		if s.DB.DeleteFavorite(r.Context(), plat, cid) != nil {
			http.Error(w, "Service Unavailable", 503)
		} else {
			w.WriteHeader(204)
		}
	}
}

func (s *Server) handlePutFavoriteCategory(w http.ResponseWriter, r *http.Request) {
	plat, cid, ok := s.parseFavCSRF(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var body struct{ Category string }
	var maxErr *http.MaxBytesError
	if err := json.NewDecoder(r.Body).Decode(&body); errors.As(err, &maxErr) {
		http.Error(w, "Request Entity Too Large", 413)
	} else if err != nil || strings.TrimSpace(body.Category) == "" {
		http.Error(w, "Bad Request", 400)
	} else if s.DB.UpdateFavoriteCategory(r.Context(), plat, cid, body.Category) != nil {
		http.Error(w, "Service Unavailable", 503)
	} else {
		w.WriteHeader(204)
	}
}

func (s *Server) handleChzzkLogin(w http.ResponseWriter, r *http.Request) {
	if _, signedIn := s.readSession(w, r); signedIn {
		http.Redirect(w, r, "/recap", 302)
	} else if !s.Config.Chzzk.CanLogin() || s.AuthClient == nil {
		http.Error(w, "Service Unavailable", 503)
	} else if state, err := s.oauthState.Issue(); err != nil {
		http.Error(w, "Internal Server Error", 500)
	} else if authURL, err := s.AuthClient.CreateAuthorizationURL(state); err != nil {
		http.Error(w, "Service Unavailable", 503)
	} else {
		setCookie(w, r, oauthStateCookieName, state, 600)
		http.Redirect(w, r, authURL, 302)
	}
}

func (s *Server) handleChzzkCallback(w http.ResponseWriter, r *http.Request) {
	setCookie(w, r, oauthStateCookieName, "", -1)
	code, state := strings.TrimSpace(r.URL.Query().Get("code")), strings.TrimSpace(r.URL.Query().Get("state"))
	if code == "" || !s.oauthState.Consume(state) || s.AuthClient == nil {
		http.Redirect(w, r, "/recap?login=failed", 302)
		return
	}
	if user, err := s.AuthClient.Exchange(r.Context(), code, state); err != nil || user == nil {
		http.Redirect(w, r, "/recap?login=failed", 302)
	} else {
		_ = s.DB.RegisterTrackedViewer(r.Context(), user.ChannelID, s.Now())
		s.setSession(w, r, user.ChannelID, user.ChannelName)
		http.Redirect(w, r, "/recap", 302)
	}
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if parseRequestForm(w, r) != nil || !s.validCSRF(r) {
		http.Error(w, "Bad Request", 400)
		return
	}
	setCookie(w, r, recapCookieName, "", -1)
	http.Redirect(w, r, "/", 302)
}

type syncInfo struct {
	refreshing, configFail, partialFail, initialFail, stale, warning bool
	configFailText, title, detail                                    string
}

func (s *Server) syncState(snap *model.Snapshot) syncInfo {
	var cfgNames []string
	anyErr, nonCfgErr := false, false
	for _, p := range model.AllPlatforms {
		if st := snap.Platforms[p]; st.Error != nil {
			anyErr = true
			if *st.Error == apperr.ErrConfiguration {
				cfgNames = append(cfgNames, p.Label())
			} else {
				nonCfgErr = true
			}
		}
	}
	info := syncInfo{
		refreshing: s.Registry.IsAnyCollecting(), configFail: len(cfgNames) > 0, configFailText: strings.Join(cfgNames, ", "),
		partialFail: snap.IsReady() && nonCfgErr, initialFail: !snap.IsReady() && anyErr,
		stale: snap.IsReady() && !snap.ObservedAt.IsZero() && s.Now().Sub(snap.ObservedAt) > model.StaleAfter,
		title: "현재 스냅샷", detail: "수집 대기 중",
	}
	if info.configFail {
		info.title = "일부 플랫폼 오류"
	} else if info.partialFail || info.initialFail {
		info.title = "일부 수집 지연"
	}
	if !snap.ObservedAt.IsZero() {
		info.detail = formatKoreanTime(snap.ObservedAt) + " 갱신"
	}
	info.warning = info.partialFail || info.initialFail || info.configFail || info.stale
	return info
}

func computePopularTags(streams []model.Stream, limit int) []string {
	type pair struct {
		count int
		label string
	}
	byKey := map[string]*pair{}
	for _, st := range streams {
		for _, tag := range st.Tags {
			if k := strings.ToUpper(tag); byKey[k] != nil {
				byKey[k].count++
			} else {
				byKey[k] = &pair{1, tag}
			}
		}
	}
	items := slices.Collect(maps.Values(byKey))
	slices.SortFunc(items, func(a, b *pair) int { return cmp.Or(cmp.Compare(b.count, a.count), cmp.Compare(a.label, b.label)) })
	out := make([]string, min(len(items), limit))
	for i := range out {
		out[i] = items[i].label
	}
	return out
}

func buildIndexURL(platform, tag, q string, fav bool, cat string, page int) string {
	vals := url.Values{}
	for k, v := range map[string]string{"platform": platform, "tag": tag, "q": q, "cat": cat} {
		if s := strings.TrimSpace(v); s != "" {
			vals.Set(k, s)
		}
	}
	if fav {
		vals.Set("fav", "true")
	}
	if page > 1 {
		vals.Set("p", strconv.Itoa(page))
	}
	if enc := vals.Encode(); enc != "" {
		return "/?" + enc
	}
	return "/"
}

func formatInt64(n int64) string {
	if n < 0 {
		return "-" + formatInt64(-n)
	}
	s := strconv.FormatInt(n, 10)
	var b strings.Builder
	for i := range len(s) {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func formatKoreanTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.In(util.SeoulLocation()).Format("15:04:05")
}

func formatUptime(d time.Duration) string {
	if s := int64(d.Seconds()); s < 60 {
		return fmt.Sprintf("%ds", s)
	} else if m := s / 60; m < 60 {
		return fmt.Sprintf("%dm", m)
	} else if h := m / 60; h < 24 {
		return fmt.Sprintf("%dh %dm", h, m%60)
	} else {
		return fmt.Sprintf("%dd %dh", h/24, h%24)
	}
}

func formatBytes(b int64) string {
	const mib = 1024 * 1024
	if b >= 1024*mib {
		return fmt.Sprintf("%.1f GiB", float64(b)/(1024*mib))
	}
	return fmt.Sprintf("%.1f MiB", float64(b)/mib)
}
