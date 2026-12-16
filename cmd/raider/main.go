package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/astrataraxia/raider/internal/config"
	"github.com/astrataraxia/raider/internal/live"
	"github.com/astrataraxia/raider/internal/platform"
	"github.com/astrataraxia/raider/internal/recap"
	"github.com/astrataraxia/raider/internal/store"
	"github.com/astrataraxia/raider/internal/web"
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
)

const Version = "3.0.1"

func main() { os.Exit(run(os.Args[1:])) }
func run(args []string) int {
	if len(args) > 0 {
		arg := ""
		if len(args) > 1 {
			arg = args[1]
		}
		if args[0] == "--healthcheck" {
			return runHealthcheck(arg)
		}
		if args[0] == "--init-data" {
			if strings.TrimSpace(arg) == "" {
				arg = "/data"
			}
			return runInitData(arg)
		}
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
	db, err := store.NewDB(cfg.Database.Path)
	if err != nil || db.Initialize(ctx) != nil {
		slog.Error("failed to initialize database", "err", err)
		return 1
	}
	defer db.Close()
	snaps, reg, statusLog, hc := live.NewSnapshotStore(live.AllPlatforms), live.NewRegistry(), live.NewStatusLog(), &http.Client{Timeout: 30 * time.Second}
	chzzkClient := platform.NewChzzkClient(hc, "", cfg.Chzzk, nil)
	chzzkW := live.NewWorker(chzzkClient, snaps, cfg.Collection.Chzzk, reg, statusLog, nil)
	soopW := live.NewWorker(platform.NewSoopClient(hc, "", cfg.Soop, nil), snaps, cfg.Collection.Soop, reg, statusLog, nil)
	chatW := recap.NewChatWorker(cfg.Chat, db, snaps, hc, statusLog, nil)
	srv, err := web.NewServer(web.Dependencies{
		Config: cfg, DB: db, Snapshots: snaps, Registry: reg, StatusLog: statusLog,
		ChatWorker: chatW, AuthClient: chzzkClient, StaticDir: cfg.StaticDir, StartedAt: time.Now().UTC(),
	})
	if err != nil {
		slog.Error("failed to create web server", "err", err)
		return 1
	}
	var wg sync.WaitGroup
	for _, fn := range []func(context.Context){chzzkW.Run, soopW.Run, chatW.Run} {
		wg.Go(func() { fn(ctx) })
	}
	httpServer := &http.Server{Addr: ":" + cfg.HTTPPort, Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 60 * time.Second}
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
	defer resp.Body.Close()
	var p struct{ Status string }
	if resp.StatusCode == 200 && json.NewDecoder(resp.Body).Decode(&p) == nil && (strings.EqualFold(p.Status, "Healthy") || strings.EqualFold(p.Status, "Degraded")) {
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
