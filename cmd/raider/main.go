package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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

	"github.com/astrataraxia/raider/internal/config"
	"github.com/astrataraxia/raider/internal/handler"
	"github.com/astrataraxia/raider/internal/model"
	"github.com/astrataraxia/raider/internal/repository"
	"github.com/astrataraxia/raider/internal/service"
)

const Version = "3.1.0"

func main() { os.Exit(run(os.Args[1:])) }

func dispatchSubcommand(args []string) (int, bool) {
	if len(args) == 0 {
		return 0, false
	}
	arg := ""
	if len(args) > 1 {
		arg = args[1]
	}
	switch args[0] {
	case "--healthcheck":
		return runHealthcheck(arg), true
	case "--init-data":
		if strings.TrimSpace(arg) == "" {
			arg = "/data"
		}
		return runInitData(arg), true
	default:
		return 0, false
	}
}

func run(args []string) int {
	if code, handled := dispatchSubcommand(args); handled {
		return code
	}
	settingsDir := ""
	if _, err := os.Stat("appsettings.json"); err == nil {
		settingsDir = "."
	}
	cfg, err := config.Load(settingsDir)
	if err != nil {
		slog.Error("failed to load configuration", "err", err)
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	db, err := repository.NewDB(cfg.Database.Path)
	if err != nil {
		slog.Error("failed to open database", "err", err)
		return 1
	}
	defer db.Close()
	if err := db.Initialize(ctx); err != nil {
		slog.Error("failed to initialize database", "err", err)
		return 1
	}
	snaps := service.NewSnapshotStore(model.AllPlatforms)
	reg := service.NewRegistry()
	reg.SetContext(ctx)
	statusLog := service.NewStatusLog()
	hc := &http.Client{Timeout: 30 * time.Second}
	chzzkClient := service.NewChzzkClient(hc, "", cfg.Chzzk, nil)
	syncNames := makeFavoriteNameSyncer(db)
	chzzkW := service.NewWorker(chzzkClient, snaps, cfg.Collection.Chzzk, reg, statusLog, nil)
	soopW := service.NewWorker(service.NewSoopClient(hc, "", cfg.Soop, nil), snaps, cfg.Collection.Soop, reg, statusLog, nil)
	chzzkW.SetOnSuccess(syncNames)
	soopW.SetOnSuccess(syncNames)
	chatW := service.NewChatWorker(cfg.Chat, db, snaps, hc, statusLog, nil)
	srv, err := handler.NewServer(handler.Dependencies{
		Config: cfg, DB: db, Snapshots: snaps, Registry: reg, StatusLog: statusLog,
		ChatWorker: chatW, AuthClient: chzzkClient, StaticDir: cfg.StaticDir, StartedAt: time.Now().UTC(),
	})
	if err != nil {
		slog.Error("failed to create web server", "err", err)
		return 1
	}
	httpServer := &http.Server{Addr: ":" + cfg.HTTPPort, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
	return serve(ctx, stop, httpServer, reg, chzzkW.Run, soopW.Run, chatW.Run)
}

func makeFavoriteNameSyncer(db *repository.DB) func(context.Context, []model.Stream) {
	return func(ctx context.Context, streams []model.Stream) {
		names := make(map[model.ChannelKey]string, len(streams))
		for _, st := range streams {
			k := model.ChannelKey{Platform: st.Platform, ChannelID: st.ChannelID}
			if _, exists := names[k]; !exists {
				names[k] = st.StreamerName
			}
		}
		if updated, err := db.SyncFavoriteNames(ctx, names); err != nil {
			slog.Warn("failed to sync favorite streamer names", "err", err)
		} else if updated > 0 {
			slog.Info("Synced updated favorite streamer names", "count", updated)
		}
	}
}

func serve(ctx context.Context, stop context.CancelFunc, httpServer *http.Server, reg *service.Registry, runners ...func(context.Context)) int {
	var wg sync.WaitGroup
	for _, fn := range runners {
		wg.Go(func() { fn(ctx) })
	}
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutCtx)
	}()
	slog.Info("Raider Go server listening", "version", Version, "addr", httpServer.Addr)
	err := httpServer.ListenAndServe()
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		slog.Error("http server error", "err", err)
		stop()
		wg.Wait()
		reg.Wait()
		return 1
	}
	wg.Wait()
	reg.Wait()
	return 0
}

func runHealthcheck(target string) int {
	if strings.TrimSpace(target) == "" {
		cfg, _ := config.Load("")
		target = "http://127.0.0.1:" + cfg.HTTPPort + "/health/live"
	}
	client := &http.Client{
		Timeout: 3 * time.Second, Transport: &http.Transport{DialContext: (&net.Dialer{Timeout: 2 * time.Second}).DialContext},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Get(target)
	if err != nil {
		return 1
	}
	defer func() {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
	}()
	var p struct{ Status string }
	if resp.StatusCode == 200 && json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&p) == nil && (strings.EqualFold(p.Status, "Healthy") || strings.EqualFold(p.Status, "Degraded")) {
		return 0
	}
	return 1
}

func runInitData(dir string) int {
	cfg, _ := config.Load("")
	dpDir := filepath.Join(dir, "dp-keys")
	if err := os.MkdirAll(dpDir, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "init-data mkdir %s: %v\n", dpDir, err)
		return 1
	}
	if os.Geteuid() != 0 {
		return 0
	}
	paths := []string{dir, dpDir}
	if dbPath := filepath.Join(dir, "raider.db"); func() bool { _, err := os.Stat(dbPath); return err == nil }() {
		paths = append(paths, dbPath)
	}
	for _, p := range paths {
		if err := os.Chown(p, cfg.AppUID, cfg.AppUID); err != nil {
			fmt.Fprintf(os.Stderr, "init-data chown %s: %v\n", p, err)
			return 1
		}
	}
	return 0
}
