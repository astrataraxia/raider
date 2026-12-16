package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/astrataraxia/raider/internal/chzzk"
	"github.com/astrataraxia/raider/internal/collection"
	"github.com/astrataraxia/raider/internal/config"
	"github.com/astrataraxia/raider/internal/live"
	"github.com/astrataraxia/raider/internal/recap"
	"github.com/astrataraxia/raider/internal/soop"
	"github.com/astrataraxia/raider/internal/status"
	"github.com/astrataraxia/raider/internal/store"
	"github.com/astrataraxia/raider/internal/web"
)

const Version = "3.0.0"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "--healthcheck":
			target := ""
			if len(args) > 1 {
				target = args[1]
			}
			return runHealthcheck(target)
		case "--init-data":
			dir := "/data"
			if len(args) > 1 && strings.TrimSpace(args[1]) != "" {
				dir = args[1]
			}
			return runInitData(dir)
		}
	}

	cfg, err := config.Load(resolveAppSettingsDir())
	if err != nil {
		slog.Error("failed to load configuration", "err", err)
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	db, err := store.NewDB(cfg.Database.Path)
	if err != nil {
		slog.Error("failed to configure database", "err", err)
		return 1
	}
	if err := db.Initialize(ctx); err != nil {
		slog.Error("failed to initialize database", "err", err)
		return 1
	}

	favs := store.NewFavoriteStore(db)
	chats := store.NewChatCountStore(db)
	snaps := collection.NewSnapshotStore([]live.Platform{live.PlatformChzzk, live.PlatformSoop})
	reg := collection.NewRegistry()
	procStatus := status.NewProcessStatus(time.Now().UTC())
	statusLog := status.NewStatusLog()
	catalog := store.NewFavoriteCatalog(favs, snaps, nil)
	security := web.NewSecurity(cfg.DataDir(), nil)
	oauthState := recap.NewOAuthStateStore(nil)

	httpClient := &http.Client{
		Timeout: 30 * time.Second,
	}
	chzzkClient := chzzk.NewClient(httpClient, "", cfg.Chzzk, nil)
	soopClient := soop.NewClient(httpClient, "", cfg.Soop, nil)
	authClient := chzzk.NewAuthClient(httpClient, "", cfg.Chzzk)

	chzzkWorker := collection.NewWorker(chzzkClient, snaps, cfg.Collection.Chzzk, reg, statusLog, nil)
	soopWorker := collection.NewWorker(soopClient, snaps, cfg.Collection.Soop, reg, statusLog, nil)

	chatAccess := recap.NewChatAccessClient(httpClient, "", "")
	chatWorker := recap.NewChatWorker(cfg.Chat, favs, chats, snaps, chatAccess, statusLog, nil)

	srv, err := web.NewServer(web.Dependencies{
		Config:     cfg,
		DB:         db,
		Favs:       favs,
		Catalog:    catalog,
		Chats:      chats,
		Snapshots:  snaps,
		Registry:   reg,
		ProcStatus: procStatus,
		StatusLog:  statusLog,
		ChatWorker: chatWorker,
		AuthClient: authClient,
		OAuthState: oauthState,
		Security:   security,
		StaticDir:  cfg.StaticDir,
	})
	if err != nil {
		slog.Error("failed to create web server", "err", err)
		return 1
	}

	var wg sync.WaitGroup
	wg.Add(3)
	go func() {
		defer wg.Done()
		chzzkWorker.Run(ctx)
	}()
	go func() {
		defer wg.Done()
		soopWorker.Run(ctx)
	}()
	go func() {
		defer wg.Done()
		chatWorker.Run(ctx)
	}()

	httpServer := &http.Server{
		Addr:              ":" + cfg.HTTPPort,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutCtx)
	}()

	slog.Info("Raider Go server listening", "version", Version, "addr", httpServer.Addr)
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("http server error", "err", err)
		stop()
		wg.Wait()
		return 1
	}

	wg.Wait()
	return 0
}

func resolveAppSettingsDir() string {
	if _, err := os.Stat("appsettings.json"); err == nil {
		return "."
	}
	return ""
}

func runHealthcheck(target string) int {
	if strings.TrimSpace(target) == "" {
		cfg, _ := config.Load("")
		target = "http://127.0.0.1:" + cfg.HTTPPort + "/health/live"
	}
	client := &http.Client{
		Timeout: 3 * time.Second,
		Transport: &http.Transport{
			DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Get(target)
	if err != nil {
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	var payload struct {
		Status string `json:"status"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return 1
	}
	if strings.EqualFold(payload.Status, "Healthy") || strings.EqualFold(payload.Status, "Degraded") {
		return 0
	}
	return 1
}

func runInitData(dir string) int {
	cfg, _ := config.Load("")
	uid := cfg.AppUID
	dpDir := filepath.Join(dir, "dp-keys")
	if err := os.MkdirAll(dpDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "init-data mkdir %s: %v\n", dpDir, err)
		return 1
	}
	if os.Geteuid() == 0 {
		for _, p := range []string{dir, dpDir} {
			if err := os.Chown(p, uid, uid); err != nil {
				fmt.Fprintf(os.Stderr, "init-data chown %s: %v\n", p, err)
				return 1
			}
		}
		dbPath := filepath.Join(dir, "raider.db")
		if _, err := os.Stat(dbPath); err == nil {
			if err := os.Chown(dbPath, uid, uid); err != nil {
				fmt.Fprintf(os.Stderr, "init-data chown %s: %v\n", dbPath, err)
				return 1
			}
		}
	}
	return 0
}
