package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseDuration(t *testing.T) {
	cases := []struct {
		in   string
		want time.Duration
	}{
		{"00:10:00", 10 * time.Minute},
		{"00:00:01", 1 * time.Second},
		{"00:03:00", 3 * time.Minute},
		{"1.02:03:04", 26*time.Hour + 3*time.Minute + 4*time.Second},
		{"-1.02:03:04", -(26*time.Hour + 3*time.Minute + 4*time.Second)},
		{"5m30s", 5*time.Minute + 30*time.Second},
	}
	for _, tc := range cases {
		got, err := ParseDuration(tc.in)
		if err != nil {
			t.Fatalf("ParseDuration(%q) error = %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ParseDuration(%q) = %v, want %v", tc.in, got, tc.want)
		}
	}
	for _, bad := range []string{"", "01:-02:03", "1.-2:00:00"} {
		if _, err := ParseDuration(bad); err == nil {
			t.Fatalf("ParseDuration(%q) succeeded, want error", bad)
		}
	}
}

func TestApplyEnvAndMissingCreds(t *testing.T) {
	cfg := Default()
	applyEnv(&cfg, []string{
		"raider__chzzk__clientid=cid",
		"RAIDER__CHZZK__CLIENTSECRET=sec",
		"RAIDER__SOOP__CLIENTID=soopid",
		"RAIDER__FAVORITES__DATABASEPATH=/data/raider.db",
		"ASPNETCORE_HTTP_PORTS=9090;8080",
		"RAIDER__COLLECTION__CHZZK__POLLINTERVAL=00:05:00",
		"RAIDER__CHAT__RETENTIONDAYS=30",
		"RAIDER__CHAT__ALLOWEDSENDERIDS=u1, u2, u1",
	})

	if !cfg.Chzzk.IsConfigured() {
		t.Fatal("expected Chzzk.IsConfigured() to be true")
	}
	if cfg.Chzzk.CanLogin() {
		t.Fatal("expected Chzzk.CanLogin() to be false without RedirectURI")
	}
	if !cfg.Soop.IsConfigured() {
		t.Fatal("expected Soop.IsConfigured() to be true")
	}
	if cfg.Database.Path != "/data/raider.db" {
		t.Fatalf("Database.Path = %q", cfg.Database.Path)
	}
	if cfg.HTTPPort != "9090" {
		t.Fatalf("HTTPPort = %q", cfg.HTTPPort)
	}
	if cfg.Collection.Chzzk.PollInterval != 5*time.Minute {
		t.Fatalf("PollInterval = %v", cfg.Collection.Chzzk.PollInterval)
	}
	if cfg.Chat.RetentionDays != 30 {
		t.Fatalf("RetentionDays = %d", cfg.Chat.RetentionDays)
	}
	if len(cfg.Chat.AllowedSenderIDs) != 2 {
		t.Fatalf("AllowedSenderIDs = %v", cfg.Chat.AllowedSenderIDs)
	}
	applyEnv(&cfg, []string{"RAIDER__CHAT__RETENTIONDAYS=0"})
	if cfg.Chat.RetentionDays != 0 {
		t.Fatalf("RetentionDays after 0 override = %d, want 0", cfg.Chat.RetentionDays)
	}
}

func TestLoadFromAppSettings(t *testing.T) {
	dir := t.TempDir()
	err := os.WriteFile(filepath.Join(dir, "appsettings.json"), []byte(`{
		"Raider": {
			"Favorites": { "DatabasePath": "custom/db.sqlite" },
			"Collection": { "Soop": { "Enabled": false, "PollInterval": "00:02:00" } }
		}
	}`), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Database.Path != "custom/db.sqlite" && os.Getenv("RAIDER__FAVORITES__DATABASEPATH") == "" {
		t.Fatalf("Database.Path = %q", cfg.Database.Path)
	}
	if cfg.Collection.Soop.Enabled {
		t.Fatal("expected Soop.Enabled = false")
	}
	if cfg.Collection.Soop.PollInterval != 2*time.Minute {
		t.Fatalf("PollInterval = %v", cfg.Collection.Soop.PollInterval)
	}
}
