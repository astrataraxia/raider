package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Chzzk       ChzzkOptions
	Soop        SoopOptions
	Database    DatabaseOptions
	Collection  CollectionMap
	Chat        ChatOptions
	HTTPPort    string
	Environment string
	AppUID      int
	StaticDir   string
}
type ChzzkOptions struct{ ClientID, ClientSecret, RedirectURI string }

func (o ChzzkOptions) IsConfigured() bool {
	return strings.TrimSpace(o.ClientID) != "" && strings.TrimSpace(o.ClientSecret) != ""
}
func (o ChzzkOptions) CanLogin() bool {
	return o.IsConfigured() && strings.TrimSpace(o.RedirectURI) != ""
}

type SoopOptions struct{ ClientID string }

func (o SoopOptions) IsConfigured() bool { return strings.TrimSpace(o.ClientID) != "" }

type DatabaseOptions struct{ Path string }
type CollectionOptions struct {
	Enabled                                                               bool
	PollInterval, CollectionTimeout, RetryMinimumDelay, RetryMaximumDelay time.Duration
}
type CollectionMap struct{ Chzzk, Soop CollectionOptions }
type ChatOptions struct {
	Enabled          bool
	RetentionDays    int
	AllowedSenderIDs []string
}

func Default() Config {
	col := CollectionOptions{true, 10 * time.Minute, 3 * time.Minute, time.Second, 3 * time.Second}
	return Config{Database: DatabaseOptions{"data/raider.db"}, Collection: CollectionMap{col, col}, Chat: ChatOptions{Enabled: true}, HTTPPort: "8080", Environment: "Production", AppUID: 1654}
}
func Load(appSettingsDir string) (Config, error) {
	cfg := Default()
	if env := strings.TrimSpace(os.Getenv("ASPNETCORE_ENVIRONMENT")); env != "" {
		cfg.Environment = env
	}
	if appSettingsDir != "" {
		for _, name := range []string{"appsettings.json", "appsettings." + cfg.Environment + ".json"} {
			if data, err := os.ReadFile(filepath.Join(appSettingsDir, name)); err == nil {
				var raw map[string]any
				if err := json.Unmarshal([]byte(strings.TrimPrefix(string(data), "\xef\xbb\xbf")), &raw); err != nil {
					return cfg, fmt.Errorf("parse %s: %w", name, err)
				}
				kv := map[string]string{}
				flattenJSON("", raw, kv)
				applyKV(&cfg, kv)
			} else if !os.IsNotExist(err) {
				return cfg, err
			}
		}
	}
	applyEnv(&cfg, os.Environ())
	if cfg.HTTPPort == "" {
		cfg.HTTPPort = "8080"
	}
	if cfg.Database.Path == "" {
		cfg.Database.Path = "data/raider.db"
	}
	return cfg, nil
}
func (c Config) DataDir() string {
	if dir := filepath.Dir(c.Database.Path); dir != "" && dir != "." {
		return dir
	}
	return "data"
}
func flattenJSON(prefix string, m map[string]any, out map[string]string) {
	for k, v := range m {
		key := strings.ToUpper(k)
		if prefix != "" {
			key = prefix + "__" + key
		}
		switch val := v.(type) {
		case map[string]any:
			flattenJSON(key, val, out)
		case string:
			out[key] = val
		case bool:
			out[key] = strconv.FormatBool(val)
		case float64:
			out[key] = strconv.FormatFloat(val, 'f', -1, 64)
		}
	}
}
func applyEnv(cfg *Config, environ []string) {
	kv := make(map[string]string, len(environ))
	for _, e := range environ {
		if k, v, ok := strings.Cut(e, "="); ok {
			kv[strings.ToUpper(k)] = v
		}
	}
	applyKV(cfg, kv)
}
func applyKV(cfg *Config, kv map[string]string) {
	if first, _, ok := strings.Cut(kv["ASPNETCORE_HTTP_PORTS"], ";"); ok || first != "" {
		if first = strings.TrimPrefix(strings.TrimSpace(first), ":"); first != "" {
			cfg.HTTPPort = first
		}
	}
	for k, dst := range map[string]*string{
		"RAIDER__CHZZK__CLIENTID": &cfg.Chzzk.ClientID, "RAIDER__CHZZK__CLIENTSECRET": &cfg.Chzzk.ClientSecret,
		"RAIDER__CHZZK__REDIRECTURI": &cfg.Chzzk.RedirectURI, "RAIDER__SOOP__CLIENTID": &cfg.Soop.ClientID,
	} {
		if v, ok := kv[k]; ok {
			*dst = v
		}
	}
	for k, dst := range map[string]*string{
		"ASPNETCORE_ENVIRONMENT": &cfg.Environment, "RAIDER_STATIC_DIR": &cfg.StaticDir, "RAIDER__FAVORITES__DATABASEPATH": &cfg.Database.Path,
	} {
		if v := strings.TrimSpace(kv[k]); v != "" {
			*dst = v
		}
	}
	if n, err := strconv.Atoi(strings.TrimSpace(kv["APP_UID"])); err == nil && n >= 0 {
		cfg.AppUID = n
	}
	if n, err := strconv.Atoi(strings.TrimSpace(kv["RAIDER__CHAT__RETENTIONDAYS"])); err == nil && n >= 0 {
		cfg.Chat.RetentionDays = n
	}
	if b, err := strconv.ParseBool(strings.TrimSpace(kv["RAIDER__CHAT__ENABLED"])); err == nil {
		cfg.Chat.Enabled = b
	}
	if v, ok := kv["RAIDER__CHAT__ALLOWEDSENDERIDS"]; ok {
		seen := map[string]struct{}{}
		cfg.Chat.AllowedSenderIDs = nil
		for _, p := range strings.Split(v, ",") {
			if s := strings.TrimSpace(p); s != "" {
				if _, dup := seen[s]; !dup {
					seen[s] = struct{}{}
					cfg.Chat.AllowedSenderIDs = append(cfg.Chat.AllowedSenderIDs, s)
				}
			}
		}
	}
	for p, dst := range map[string]*CollectionOptions{"RAIDER__COLLECTION__CHZZK__": &cfg.Collection.Chzzk, "RAIDER__COLLECTION__SOOP__": &cfg.Collection.Soop} {
		if b, err := strconv.ParseBool(strings.TrimSpace(kv[p+"ENABLED"])); err == nil {
			dst.Enabled = b
		}
		for s, f := range map[string]*time.Duration{"POLLINTERVAL": &dst.PollInterval, "COLLECTIONTIMEOUT": &dst.CollectionTimeout, "RETRYMINIMUMDELAY": &dst.RetryMinimumDelay, "RETRYMAXIMUMDELAY": &dst.RetryMaximumDelay} {
			if d, err := ParseDuration(kv[p+s]); err == nil {
				*f = d
			}
		}
	}
}
func ParseDuration(raw string) (time.Duration, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}
	if d, err := time.ParseDuration(s); err == nil {
		return d, nil
	}
	sign := time.Duration(1)
	if strings.HasPrefix(s, "-") {
		sign = -1
		s = strings.TrimPrefix(s, "-")
	} else {
		s = strings.TrimPrefix(s, "+")
	}
	days := 0
	if head, tail, ok := strings.Cut(s, "."); ok && !strings.Contains(head, ":") {
		d, err := strconv.Atoi(head)
		if err != nil || d < 0 {
			return 0, fmt.Errorf("invalid timespan days: %w", err)
		}
		days, s = d, tail
	}
	p := strings.Split(s, ":")
	if len(p) != 3 {
		return 0, fmt.Errorf("invalid duration %q", raw)
	}
	h, e1 := strconv.Atoi(p[0])
	m, e2 := strconv.Atoi(p[1])
	sec, e3 := strconv.ParseFloat(p[2], 64)
	if e1 != nil || e2 != nil || e3 != nil || h < 0 || m < 0 || sec < 0 {
		return 0, fmt.Errorf("invalid duration %q", raw)
	}
	total := time.Duration(days)*24*time.Hour + time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(sec*float64(time.Second))
	return sign * total, nil
}
