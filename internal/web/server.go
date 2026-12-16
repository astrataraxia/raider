package web

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/astrataraxia/raider/internal/chzzk"
	"github.com/astrataraxia/raider/internal/collection"
	"github.com/astrataraxia/raider/internal/config"
	"github.com/astrataraxia/raider/internal/live"
	"github.com/astrataraxia/raider/internal/recap"
	"github.com/astrataraxia/raider/internal/status"
	"github.com/astrataraxia/raider/internal/store"
)

//go:embed templates/*.html
var templateFS embed.FS

const (
	pageSize            = 120
	eagerThumbnailCount = 8
	topPopularTagCount  = 8
	allPopularTagCount  = 30
)

type Server struct {
	cfg        config.Config
	db         *store.DB
	favs       *store.FavoriteStore
	catalog    *store.FavoriteCatalog
	chats      *store.ChatCountStore
	snapshots  *collection.SnapshotStore
	registry   *collection.Registry
	procStatus *status.ProcessStatus
	statusLog  *status.StatusLog
	chatWorker *recap.ChatWorker
	authClient *chzzk.AuthClient
	oauthState *recap.OAuthStateStore
	security   *Security
	staticDir  string
	now        func() time.Time

	tmpl        *template.Template
	assetHashes sync.Map
	mux         *http.ServeMux
}

type Dependencies struct {
	Config     config.Config
	DB         *store.DB
	Favs       *store.FavoriteStore
	Catalog    *store.FavoriteCatalog
	Chats      *store.ChatCountStore
	Snapshots  *collection.SnapshotStore
	Registry   *collection.Registry
	ProcStatus *status.ProcessStatus
	StatusLog  *status.StatusLog
	ChatWorker *recap.ChatWorker
	AuthClient *chzzk.AuthClient
	OAuthState *recap.OAuthStateStore
	Security   *Security
	StaticDir  string
	Now        func() time.Time
}

func NewServer(deps Dependencies) (*Server, error) {
	if deps.Now == nil {
		deps.Now = func() time.Time { return time.Now().UTC() }
	}
	staticDir := resolveStaticDir(deps.StaticDir)
	s := &Server{
		cfg:        deps.Config,
		db:         deps.DB,
		favs:       deps.Favs,
		catalog:    deps.Catalog,
		chats:      deps.Chats,
		snapshots:  deps.Snapshots,
		registry:   deps.Registry,
		procStatus: deps.ProcStatus,
		statusLog:  deps.StatusLog,
		chatWorker: deps.ChatWorker,
		authClient: deps.AuthClient,
		oauthState: deps.OAuthState,
		security:   deps.Security,
		staticDir:  staticDir,
		now:        deps.Now,
	}

	funcMap := template.FuncMap{
		"formatInt":   formatInt,
		"formatInt64": formatInt64,
		"formatPct":   formatPct,
		"joinTags":    func(tags []string) string { return strings.Join(tags, "\x1f") },
		"eqFold":      strings.EqualFold,
		"add":         func(a, b int) int { return a + b },
		"sub":         func(a, b int) int { return a - b },
		"indexURL":    buildIndexURL,
		"assetURL":    s.assetURL,
	}

	tmpl, err := template.New("root").Funcs(funcMap).ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, fmt.Errorf("parse templates: %w", err)
	}
	s.tmpl = tmpl

	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleRoot)
	mux.HandleFunc("GET /recap", s.handleRecap)
	mux.HandleFunc("GET /status", s.handleStatus)
	mux.HandleFunc("GET /favicon.ico", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/favicon.svg", http.StatusFound)
	})
	mux.HandleFunc("GET /health/live", s.handleHealthLive)
	mux.HandleFunc("GET /health/ready", s.handleHealthReady)
	mux.HandleFunc("GET /api/refresh/status", s.handleRefreshStatus)
	mux.HandleFunc("GET /api/favorites", s.handleGetFavorites)
	mux.HandleFunc("PUT /api/favorites/{platform}/{channelId}", s.handlePutFavorite)
	mux.HandleFunc("DELETE /api/favorites/{platform}/{channelId}", s.handleDeleteFavorite)
	mux.HandleFunc("PUT /api/favorites/{platform}/{channelId}/category", s.handlePutFavoriteCategory)
	mux.HandleFunc("GET /auth/chzzk", s.handleChzzkLogin)
	mux.HandleFunc("GET /auth/chzzk/callback", s.handleChzzkCallback)
	mux.HandleFunc("POST /auth/logout", s.handleLogout)

	if staticDir != "" {
		fs := http.FileServer(noDirListingFS{fs: http.Dir(staticDir)})
		mux.Handle("GET /css/", fs)
		mux.Handle("GET /js/", fs)
		mux.Handle("GET /favicon.svg", fs)
	}

	s.mux = mux
	return s, nil
}

func (s *Server) Handler() http.Handler {
	return withSecurityHeaders(s.mux)
}

func withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

type noDirListingFS struct {
	fs http.FileSystem
}

func (n noDirListingFS) Open(name string) (http.File, error) {
	f, err := n.fs.Open(name)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if info.IsDir() {
		_ = f.Close()
		return nil, os.ErrNotExist
	}
	return f, nil
}

func resolveStaticDir(configured string) string {
	if strings.TrimSpace(configured) != "" {
		return configured
	}
	candidates := []string{
		"wwwroot",
		"/wwwroot",
		filepath.Join("..", "wwwroot"),
		filepath.Join("..", "..", "wwwroot"),
	}
	for _, c := range candidates {
		if info, err := os.Stat(c); err == nil && info.IsDir() {
			return c
		}
	}
	return ""
}

func (s *Server) assetURL(relPath string) string {
	if s.staticDir == "" {
		return relPath
	}
	if v, ok := s.assetHashes.Load(relPath); ok {
		return v.(string)
	}
	diskPath := filepath.Join(s.staticDir, filepath.FromSlash(strings.TrimPrefix(relPath, "/")))
	data, err := os.ReadFile(diskPath)
	out := relPath
	if err == nil {
		sum := sha256.Sum256(data)
		out = relPath + "?v=" + hex.EncodeToString(sum[:6])
	}
	s.assetHashes.Store(relPath, out)
	return out
}

func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodPost && strings.EqualFold(r.URL.Query().Get("handler"), "Refresh") {
		s.handleRefreshPost(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	s.handleIndexGet(w, r)
}

func (s *Server) handleRefreshPost(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}
	if !s.security.ValidateCSRF(r) {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}
	s.registry.TriggerCollectAll()
	favOnly := strings.EqualFold(r.FormValue("fav"), "true")
	target := buildIndexURL(r.FormValue("platform"), r.FormValue("tag"), r.FormValue("q"), favOnly, r.FormValue("cat"), 0)
	http.Redirect(w, r, target, http.StatusFound)
}

type siteHeaderVM struct {
	CurrentPage    string
	StreamCount    int
	HasStreamCount bool
	ShowRefresh    bool
	IsRefreshing   bool
	SyncWarning    bool
	SyncTitle      string
	SyncDetail     string
	ShowLogout     bool
	Platform       string
	Tag            string
	Query          string
	FavoritesOnly  bool
	Category       string
	CSRFToken      string
}

type tileVM struct {
	Stream        live.Stream
	PlatformClass string
	PlatformUpper string
	Alt           string
	Priority      bool
	Eager         bool
	TopTags       []string
}

type indexVM struct {
	Header                  siteHeaderVM
	FeaturedPicks           []live.FeaturedPick
	Platform                string
	Tag                     string
	Query                   string
	FavoritesOnly           bool
	SelectedCategory        string
	FavoriteCategories      []string
	PopularTags             []string
	AllPopularTags          []string
	TotalResultCount        int
	TotalViewers            int
	PageNumber              int
	TotalPages              int
	Tiles                   []tileVM
	IsRefreshing            bool
	IsInitialCollection     bool
	HasInitialFailure       bool
	HasPartialFailure       bool
	HasConfigurationFailure bool
	ConfigFailureText       string
	IsStale                 bool
	SnapshotVersion         int64
}

func (s *Server) handleIndexGet(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	platParam := strings.TrimSpace(q.Get("platform"))
	var selectedPlatform *live.Platform
	if p, err := live.ParsePlatform(platParam); err == nil {
		selectedPlatform = &p
		platParam = string(p)
	} else {
		platParam = ""
	}
	tagParam := strings.TrimSpace(q.Get("tag"))
	queryParam := strings.TrimSpace(q.Get("q"))
	favOnly := strings.EqualFold(strings.TrimSpace(q.Get("fav")), "true")
	catParam := ""
	if favOnly {
		catParam = strings.TrimSpace(q.Get("cat"))
	}

	snap := s.snapshots.Current()
	favList, err := s.favs.List(r.Context())
	if err != nil {
		favList = nil
	}

	favRefs := make([]live.FavoriteRef, 0, len(favList))
	catSet := make(map[string]struct{})
	for _, f := range favList {
		favRefs = append(favRefs, live.FavoriteRef{
			Platform:  f.Platform,
			ChannelID: f.ChannelID,
			Category:  f.Category,
		})
		if f.Category != "" {
			catSet[f.Category] = struct{}{}
		}
	}
	var favCategories []string
	for c := range catSet {
		favCategories = append(favCategories, c)
	}
	sort.Strings(favCategories)

	featuredPicks := live.BuildFeaturedPicks(snap.Live.Streams, favRefs, nil)
	matched := snap.Live.Search(selectedPlatform, tagParam, queryParam)

	if favOnly {
		allowed := make(map[string]struct{})
		for _, f := range favList {
			if catParam != "" && !strings.EqualFold(f.Category, catParam) {
				continue
			}
			allowed[string(f.Platform)+":"+f.ChannelID] = struct{}{}
		}
		var filtered []live.Stream
		for _, st := range matched {
			if _, ok := allowed[string(st.Platform)+":"+st.ChannelID]; ok {
				filtered = append(filtered, st)
			}
		}
		matched = filtered
	}

	totalResultCount := len(matched)
	totalViewers := 0
	for _, st := range matched {
		totalViewers += st.ViewerCount
	}

	totalPages := 1
	if totalResultCount > 0 {
		totalPages = int(math.Ceil(float64(totalResultCount) / float64(pageSize)))
	}
	pageNum, _ := strconv.Atoi(q.Get("p"))
	if pageNum < 1 {
		pageNum = 1
	}
	if pageNum > totalPages {
		pageNum = totalPages
	}
	startIdx := (pageNum - 1) * pageSize
	endIdx := min(totalResultCount, startIdx+pageSize)
	var pageStreams []live.Stream
	if startIdx < endIdx {
		pageStreams = matched[startIdx:endIdx]
	}

	gridIsHero := len(featuredPicks) == 0
	tiles := make([]tileVM, 0, len(pageStreams))
	for i, st := range pageStreams {
		topTags := st.Tags
		if len(topTags) > 3 {
			topTags = topTags[:3]
		}
		tiles = append(tiles, tileVM{
			Stream:        st,
			PlatformClass: string(st.Platform),
			PlatformUpper: st.Platform.Label(),
			Alt:           st.StreamerName + "의 방송 썸네일",
			Priority:      gridIsHero && i == 0,
			Eager:         gridIsHero && i < eagerThumbnailCount,
			TopTags:       topTags,
		})
	}

	allPopular := computePopularTags(snap.Live.Streams, allPopularTagCount)
	popular := allPopular
	if len(popular) > topPopularTagCount {
		popular = popular[:topPopularTagCount]
	}

	isRefreshing := s.registry.IsAnyCollecting()
	hasConfigFail, configFailText := configFailureInfo(snap)
	hasPartialFail := hasPartialFailure(snap)
	hasInitialFail := !snap.IsReady() && hasAnyError(snap)
	isInitialCollection := !snap.IsReady() && !hasInitialFail
	isStale := snap.IsReady() && !snap.ObservedAt.IsZero() && s.now().Sub(snap.ObservedAt) > collection.StaleAfter

	syncTitle := "현재 스냅샷"
	if hasConfigFail {
		syncTitle = "일부 플랫폼 오류"
	} else if hasPartialFail || hasInitialFail {
		syncTitle = "일부 수집 지연"
	}
	syncDetail := formatKoreanTime(snap.ObservedAt) + " 갱신"
	if snap.ObservedAt.IsZero() {
		syncDetail = "수집 대기 중"
	}
	syncWarning := hasPartialFail || hasInitialFail || hasConfigFail || isStale

	csrfToken := s.security.EnsureCSRFToken(w, r)
	vm := indexVM{
		Header: siteHeaderVM{
			CurrentPage:    "live",
			StreamCount:    totalResultCount,
			HasStreamCount: true,
			ShowRefresh:    true,
			IsRefreshing:   isRefreshing,
			SyncWarning:    syncWarning,
			SyncTitle:      syncTitle,
			SyncDetail:     syncDetail,
			Platform:       platParam,
			Tag:            tagParam,
			Query:          queryParam,
			FavoritesOnly:  favOnly,
			Category:       catParam,
			CSRFToken:      csrfToken,
		},
		FeaturedPicks:           featuredPicks,
		Platform:                platParam,
		Tag:                     tagParam,
		Query:                   queryParam,
		FavoritesOnly:           favOnly,
		SelectedCategory:        catParam,
		FavoriteCategories:      favCategories,
		PopularTags:             popular,
		AllPopularTags:          allPopular,
		TotalResultCount:        totalResultCount,
		TotalViewers:            totalViewers,
		PageNumber:              pageNum,
		TotalPages:              totalPages,
		Tiles:                   tiles,
		IsRefreshing:            isRefreshing,
		IsInitialCollection:     isInitialCollection,
		HasInitialFailure:       hasInitialFail,
		HasPartialFailure:       hasPartialFail,
		HasConfigurationFailure: hasConfigFail,
		ConfigFailureText:       configFailText,
		IsStale:                 isStale,
		SnapshotVersion:         snap.Version,
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = s.tmpl.ExecuteTemplate(w, "index.html", vm)
}

type recapChannelRow struct {
	Name     string
	Count    int64
	SharePct int
}

type recapBarVM struct {
	Month     string
	Count     int64
	HeightPct int
}

type recapVM struct {
	Header              siteHeaderVM
	IsSignedIn          bool
	LoginFailed         bool
	ViewerName          string
	CollectionStartedOn string
	Recap               recap.ViewerRecap
	HomeChannelCount    int64
	ChannelRows         []recapChannelRow
	MonthBars           []recapBarVM
	MonthDeltaText      string
}

func (s *Server) handleRecap(w http.ResponseWriter, r *http.Request) {
	csrfToken := s.security.EnsureCSRFToken(w, r)
	sess, signedIn := s.security.ReadRecapSession(w, r)

	vm := recapVM{
		Header: siteHeaderVM{
			CurrentPage: "recap",
			ShowLogout:  signedIn,
			CSRFToken:   csrfToken,
		},
		IsSignedIn:  signedIn,
		LoginFailed: !signedIn && strings.EqualFold(r.URL.Query().Get("login"), "failed"),
	}

	if signedIn {
		vm.ViewerName = sess.ChannelName
		_ = s.chats.RegisterTrackedViewer(r.Context(), sess.ChannelID, s.now())
		viewerDays, err := s.chats.QueryViewerCounts(r.Context(), sess.ChannelID)
		if err == nil && len(viewerDays) > 0 {
			channelNames := make(map[string]string)
			if favs, err := s.favs.List(r.Context()); err == nil {
				for _, f := range favs {
					if f.Platform == live.PlatformChzzk {
						channelNames[f.ChannelID] = f.StreamerName
					}
				}
			}
			for _, st := range s.snapshots.Current().Live.Streams {
				if st.Platform == live.PlatformChzzk {
					channelNames[st.ChannelID] = st.StreamerName
				}
			}

			// Determine home channel first to load its broadcast days + first seen
			prelim := recap.BuildViewerRecap(sess.ChannelID, viewerDays, nil, nil, channelNames)
			bDays, _ := s.chats.QueryBroadcastDays(r.Context(), prelim.HomeChannelID)
			firstSeen, _ := s.chats.QueryChannelFirstSeen(r.Context(), prelim.HomeChannelID)
			full := recap.BuildViewerRecap(sess.ChannelID, viewerDays, bDays, firstSeen, channelNames)
			vm.Recap = full
			if len(full.Channels) > 0 {
				vm.HomeChannelCount = full.Channels[0].Count
			}
			vm.CollectionStartedOn = full.HomeFirstSeen

			for _, ch := range full.Channels {
				pct := 0
				if full.TotalChats > 0 {
					pct = int(math.Round(float64(ch.Count) * 100.0 / float64(full.TotalChats)))
				}
				vm.ChannelRows = append(vm.ChannelRows, recapChannelRow{
					Name:     ch.Name,
					Count:    ch.Count,
					SharePct: pct,
				})
			}

			bars := full.Months
			if len(bars) > 6 {
				bars = bars[len(bars)-6:]
			}
			maxCnt := int64(1)
			for _, m := range bars {
				if m.Count > maxCnt {
					maxCnt = m.Count
				}
			}
			for _, m := range bars {
				h := int(math.Round(float64(m.Count) * 100.0 / float64(maxCnt)))
				if h < 8 {
					h = 8
				}
				vm.MonthBars = append(vm.MonthBars, recapBarVM{
					Month:     m.Month,
					Count:     m.Count,
					HeightPct: h,
				})
			}
			if len(bars) >= 2 {
				delta := bars[len(bars)-1].Count - bars[len(bars)-2].Count
				if delta >= 0 {
					vm.MonthDeltaText = fmt.Sprintf("지난달보다 %s건 늘었습니다.", formatInt64(delta))
				} else {
					vm.MonthDeltaText = fmt.Sprintf("지난달보다 %s건 줄었습니다.", formatInt64(-delta))
				}
			}
		}
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = s.tmpl.ExecuteTemplate(w, "recap.html", vm)
}

type statusMetricRow struct {
	Label string
	Value string
}

type statusPlatformCard struct {
	Name      string
	DotClass  string
	Pill      string
	PillClass string
	Lead      string
	Rows      []statusMetricRow
}

type statusBoxCard struct {
	Title     string
	Pill      string
	PillClass string
	Lead      string
	Rows      []statusMetricRow
}

type statusWarningRow struct {
	ISOTime     string
	DisplayTime string
	Platform    string
	Operation   string
	ErrorKind   string
}

type statusVM struct {
	Header          siteHeaderVM
	UptimeText      string
	MemoryText      string
	MemoryLimitText string
	Notice          string
	Platforms       []statusPlatformCard
	Chat            statusBoxCard
	Storage         statusBoxCard
	Warnings        []statusWarningRow
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	now := s.now()
	snap := s.snapshots.Current()
	isRefreshing := s.registry.IsAnyCollecting()

	hasConfigFail, _ := configFailureInfo(snap)
	hasPartialFail := hasPartialFailure(snap)
	hasInitialFail := !snap.IsReady() && hasAnyError(snap)

	syncTitle := "현재 스냅샷"
	if hasConfigFail {
		syncTitle = "일부 플랫폼 오류"
	} else if hasPartialFail || hasInitialFail {
		syncTitle = "일부 수집 지연"
	}
	syncDetail := "수집 대기 중"
	if !snap.ObservedAt.IsZero() {
		syncDetail = formatKoreanTime(snap.ObservedAt) + " 갱신"
	}

	memBytes := s.procStatus.MemoryBytes()
	memLimit := s.procStatus.MemoryLimitBytes()
	limitText := ""
	if memLimit != nil {
		limitText = formatBytes(*memLimit)
	}

	var platforms []statusPlatformCard
	for _, p := range []live.Platform{live.PlatformChzzk, live.PlatformSoop} {
		st := snap.Platforms[p]
		pill, pillClass, lead := "대기", "is-warn", "첫 수집을 기다리고 있습니다."
		if st.AttemptCompleted() {
			if st.Error != nil {
				pill, pillClass, lead = "오류", "is-bad", "마지막 수집 실패 ("+string(*st.Error)+")"
			} else {
				pill, pillClass, lead = "정상", "is-ok", "수집 완료"
			}
		}
		lastAttempt := "-"
		if st.LastAttemptAt != nil {
			lastAttempt = formatKoreanTime(*st.LastAttemptAt)
		}
		durText := "-"
		if st.LastDuration != nil {
			durText = fmt.Sprintf("%dms", st.LastDuration.Milliseconds())
		}
		platforms = append(platforms, statusPlatformCard{
			Name:      p.Label(),
			DotClass:  string(p) + "-dot",
			Pill:      pill,
			PillClass: pillClass,
			Lead:      lead,
			Rows: []statusMetricRow{
				{Label: "방송 수", Value: formatInt(len(st.Streams))},
				{Label: "마지막 시도", Value: lastAttempt},
				{Label: "소요 시간", Value: durText},
			},
		})
	}

	chatCard := statusBoxCard{
		Title:     "CHZZK 채팅",
		Pill:      "비활성",
		PillClass: "is-warn",
		Lead:      "채팅 수집이 꺼져 있습니다.",
	}
	if s.chatWorker != nil && s.chatWorker.Enabled() {
		sockCount := s.chatWorker.ActiveSocketCount()
		chatCard.Pill = "정상"
		chatCard.PillClass = "is-ok"
		chatCard.Lead = fmt.Sprintf("활성 소켓 %d개", sockCount)
		chatCard.Rows = []statusMetricRow{
			{Label: "연결 소켓", Value: strconv.Itoa(sockCount)},
		}
		if le := s.chatWorker.LastError(); le != "" {
			chatCard.Rows = append(chatCard.Rows, statusMetricRow{Label: "최근 오류", Value: le})
		}
	}

	storageCard := statusBoxCard{
		Title:     "SQLite 저장소",
		Pill:      "정상",
		PillClass: "is-ok",
		Lead:      "읽기/쓰기 가능",
		Rows: []statusMetricRow{
			{Label: "경로", Value: s.db.Path()},
		},
	}
	if err := s.db.CheckWritable(r.Context()); err != nil {
		storageCard.Pill = "오류"
		storageCard.PillClass = "is-bad"
		storageCard.Lead = "저장소 접근 실패"
	}

	var warnings []statusWarningRow
	if s.statusLog != nil {
		for _, ev := range s.statusLog.Recent() {
			warnings = append(warnings, statusWarningRow{
				ISOTime:     ev.At.UTC().Format(time.RFC3339),
				DisplayTime: formatKoreanTime(ev.At),
				Platform:    ev.Platform,
				Operation:   ev.Operation,
				ErrorKind:   ev.ErrorKind,
			})
		}
	}

	vm := statusVM{
		Header: siteHeaderVM{
			CurrentPage:  "status",
			IsRefreshing: isRefreshing,
			SyncWarning:  hasPartialFail || hasInitialFail || hasConfigFail,
			SyncTitle:    syncTitle,
			SyncDetail:   syncDetail,
		},
		UptimeText:      formatUptime(s.procStatus.Uptime(now)),
		MemoryText:      formatBytes(memBytes),
		MemoryLimitText: limitText,
		Platforms:       platforms,
		Chat:            chatCard,
		Storage:         storageCard,
		Warnings:        warnings,
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = s.tmpl.ExecuteTemplate(w, "status.html", vm)
}

func (s *Server) handleHealthLive(w http.ResponseWriter, r *http.Request) {
	s.writeHealth(w, r, false)
}

func (s *Server) handleHealthReady(w http.ResponseWriter, r *http.Request) {
	s.writeHealth(w, r, true)
}

type healthCheckEntry struct {
	Status     string  `json:"status"`
	DurationMs float64 `json:"durationMs"`
}

func (s *Server) writeHealth(w http.ResponseWriter, r *http.Request, includeSnapshots bool) {
	checks := make(map[string]healthCheckEntry)
	overall := "Healthy"

	checks["process"] = healthCheckEntry{Status: "Healthy", DurationMs: 0.1}

	storeStart := time.Now()
	storeStatus := "Healthy"
	if err := s.db.CheckWritable(r.Context()); err != nil {
		storeStatus = "Unhealthy"
		overall = "Unhealthy"
	}
	checks["store"] = healthCheckEntry{
		Status:     storeStatus,
		DurationMs: math.Round(float64(time.Since(storeStart).Microseconds())/100.0) / 10.0,
	}

	if includeSnapshots {
		snapStart := time.Now()
		snapStatus := "Healthy"
		if !s.snapshots.Current().IsReady() {
			snapStatus = "Unhealthy"
			overall = "Unhealthy"
		}
		checks["snapshots"] = healthCheckEntry{
			Status:     snapStatus,
			DurationMs: math.Round(float64(time.Since(snapStart).Microseconds())/100.0) / 10.0,
		}
	}

	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	code := http.StatusOK
	if overall == "Unhealthy" {
		code = http.StatusServiceUnavailable
	}
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"status": overall,
		"checks": checks,
	})
}

func (s *Server) handleRefreshStatus(w http.ResponseWriter, r *http.Request) {
	snap := s.snapshots.Current()
	type platformDTO struct {
		Platform   string   `json:"platform"`
		Result     string   `json:"result"`
		DurationMs *float64 `json:"durationMs"`
		ErrorKind  *string  `json:"errorKind"`
	}
	platforms := make([]platformDTO, 0, 2)
	for _, p := range []live.Platform{live.PlatformChzzk, live.PlatformSoop} {
		st := snap.Platforms[p]
		result := "Pending"
		if st.AttemptCompleted() {
			if st.Error == nil {
				result = "Success"
			} else {
				result = "Failure"
			}
		}
		var durMs *float64
		if st.LastDuration != nil {
			v := float64(st.LastDuration.Microseconds()) / 1000.0
			durMs = &v
		}
		var errKind *string
		if st.Error != nil {
			v := string(*st.Error)
			errKind = &v
		}
		platforms = append(platforms, platformDTO{
			Platform:   p.DisplayName(),
			Result:     result,
			DurationMs: durMs,
			ErrorKind:  errKind,
		})
	}

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"isRefreshing":    s.registry.IsAnyCollecting(),
		"snapshotVersion": strconv.FormatInt(snap.Version, 10),
		"platforms":       platforms,
	})
}

func (s *Server) handleGetFavorites(w http.ResponseWriter, r *http.Request) {
	views, err := s.catalog.List(r.Context())
	if err != nil {
		http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_ = json.NewEncoder(w).Encode(views)
}

func (s *Server) handlePutFavorite(w http.ResponseWriter, r *http.Request) {
	if !s.security.ValidateCSRF(r) {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}
	plat, cid, ok := parseFavoriteParams(r)
	if !ok {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}
	stream, found := s.catalog.FindCurrent(plat, cid)
	if !found {
		http.Error(w, "Not Found", http.StatusNotFound)
		return
	}
	err := s.favs.Upsert(r.Context(), store.Favorite{
		Platform:     plat,
		ChannelID:    cid,
		StreamerName: stream.StreamerName,
	})
	if err != nil {
		http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDeleteFavorite(w http.ResponseWriter, r *http.Request) {
	if !s.security.ValidateCSRF(r) {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}
	plat, cid, ok := parseFavoriteParams(r)
	if !ok {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}
	if err := s.favs.Delete(r.Context(), plat, cid); err != nil {
		http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handlePutFavoriteCategory(w http.ResponseWriter, r *http.Request) {
	if !s.security.ValidateCSRF(r) {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}
	plat, cid, ok := parseFavoriteParams(r)
	if !ok {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var body struct {
		Category string `json:"category"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			http.Error(w, "Request Entity Too Large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(body.Category) == "" {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}
	if err := s.favs.UpdateCategory(r.Context(), plat, cid, body.Category); err != nil {
		http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleChzzkLogin(w http.ResponseWriter, r *http.Request) {
	if _, signedIn := s.security.ReadRecapSession(w, r); signedIn {
		http.Redirect(w, r, "/recap", http.StatusFound)
		return
	}
	if !s.cfg.Chzzk.CanLogin() || s.authClient == nil {
		http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
		return
	}
	state, err := s.oauthState.Issue()
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	authURL, err := s.authClient.CreateAuthorizationURL(state)
	if err != nil {
		http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     oauthStateCookieName,
		Value:    state,
		Path:     "/",
		MaxAge:   600,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
	http.Redirect(w, r, authURL, http.StatusFound)
}

func (s *Server) handleChzzkCallback(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     oauthStateCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS(r),
	})
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	if code == "" || !s.oauthState.Consume(state) || s.authClient == nil {
		http.Redirect(w, r, "/recap?login=failed", http.StatusFound)
		return
	}
	user, err := s.authClient.Exchange(r.Context(), code, state)
	if err != nil || user == nil {
		http.Redirect(w, r, "/recap?login=failed", http.StatusFound)
		return
	}
	_ = s.chats.RegisterTrackedViewer(r.Context(), user.ChannelID, s.now())
	_ = s.security.SetRecapSession(w, r, user.ChannelID, user.ChannelName)
	http.Redirect(w, r, "/recap", http.StatusFound)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil || !s.security.ValidateCSRF(r) {
		http.Error(w, "Bad Request", http.StatusBadRequest)
		return
	}
	s.security.ClearRecapSession(w, r)
	http.Redirect(w, r, "/", http.StatusFound)
}

func parseFavoriteParams(r *http.Request) (live.Platform, string, bool) {
	plat, err := live.ParsePlatform(r.PathValue("platform"))
	if err != nil {
		return "", "", false
	}
	cid := strings.TrimSpace(r.PathValue("channelId"))
	if cid == "" || len(cid) > 256 {
		return "", "", false
	}
	return plat, cid, true
}

func computePopularTags(streams []live.Stream, limit int) []string {
	counts := make(map[string]int)
	display := make(map[string]string)
	for _, st := range streams {
		for _, tag := range st.Tags {
			key := strings.ToUpper(tag)
			counts[key]++
			if _, ok := display[key]; !ok {
				display[key] = tag
			}
		}
	}
	type pair struct {
		key   string
		count int
		label string
	}
	items := make([]pair, 0, len(counts))
	for k, c := range counts {
		items = append(items, pair{key: k, count: c, label: display[k]})
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].count != items[j].count {
			return items[i].count > items[j].count
		}
		return items[i].label < items[j].label
	})
	if len(items) > limit {
		items = items[:limit]
	}
	out := make([]string, len(items))
	for i, it := range items {
		out[i] = it.label
	}
	return out
}

func configFailureInfo(snap *collection.CollectionSnapshot) (bool, string) {
	var names []string
	for _, p := range []live.Platform{live.PlatformChzzk, live.PlatformSoop} {
		st := snap.Platforms[p]
		if st.Error != nil && *st.Error == collection.ErrConfiguration {
			names = append(names, p.Label())
		}
	}
	return len(names) > 0, strings.Join(names, ", ")
}

func hasPartialFailure(snap *collection.CollectionSnapshot) bool {
	if !snap.IsReady() {
		return false
	}
	for _, st := range snap.Platforms {
		if st.Error != nil && *st.Error != collection.ErrConfiguration {
			return true
		}
	}
	return false
}

func hasAnyError(snap *collection.CollectionSnapshot) bool {
	for _, st := range snap.Platforms {
		if st.Error != nil {
			return true
		}
	}
	return false
}

func buildIndexURL(platform, tag, q string, fav bool, cat string, page int) string {
	vals := url.Values{}
	if strings.TrimSpace(platform) != "" {
		vals.Set("platform", strings.TrimSpace(platform))
	}
	if strings.TrimSpace(tag) != "" {
		vals.Set("tag", strings.TrimSpace(tag))
	}
	if strings.TrimSpace(q) != "" {
		vals.Set("q", strings.TrimSpace(q))
	}
	if fav {
		vals.Set("fav", "true")
	}
	if strings.TrimSpace(cat) != "" {
		vals.Set("cat", strings.TrimSpace(cat))
	}
	if page > 1 {
		vals.Set("p", strconv.Itoa(page))
	}
	enc := vals.Encode()
	if enc == "" {
		return "/"
	}
	return "/?" + enc
}

func formatInt(n int) string {
	return formatInt64(int64(n))
}

func formatInt64(n int64) string {
	if n < 0 {
		return "-" + formatInt64(-n)
	}
	s := strconv.FormatInt(n, 10)
	if len(s) <= 3 {
		return s
	}
	var out []byte
	rem := len(s) % 3
	if rem > 0 {
		out = append(out, s[:rem]...)
	}
	for i := rem; i < len(s); i += 3 {
		if len(out) > 0 {
			out = append(out, ',')
		}
		out = append(out, s[i:i+3]...)
	}
	return string(out)
}

func formatPct(v float64) string {
	return strconv.Itoa(int(math.Round(v * 100)))
}

func formatKoreanTime(t time.Time) string {
	if t.IsZero() {
		return "-"
	}
	return t.In(recap.SeoulLocation()).Format("15:04:05")
}

func formatUptime(d time.Duration) string {
	secs := int64(d.Seconds())
	if secs < 60 {
		return fmt.Sprintf("%ds", secs)
	}
	mins := secs / 60
	if mins < 60 {
		return fmt.Sprintf("%dm", mins)
	}
	hours := mins / 60
	remMins := mins % 60
	if hours < 24 {
		return fmt.Sprintf("%dh %dm", hours, remMins)
	}
	days := hours / 24
	remHours := hours % 24
	return fmt.Sprintf("%dd %dh", days, remHours)
}

func formatBytes(b int64) string {
	const mib = 1024 * 1024
	if b >= 1024*mib {
		return fmt.Sprintf("%.1f GiB", float64(b)/(1024*mib))
	}
	return fmt.Sprintf("%.1f MiB", float64(b)/mib)
}
