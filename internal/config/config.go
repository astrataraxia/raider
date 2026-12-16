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

type ChzzkOptions struct {
	ClientID     string
	ClientSecret string
	RedirectURI  string
}

func (o ChzzkOptions) IsConfigured() bool {
	return strings.TrimSpace(o.ClientID) != "" && strings.TrimSpace(o.ClientSecret) != ""
}

func (o ChzzkOptions) CanLogin() bool {
	return o.IsConfigured() && strings.TrimSpace(o.RedirectURI) != ""
}

type SoopOptions struct {
	ClientID string
}

func (o SoopOptions) IsConfigured() bool {
	return strings.TrimSpace(o.ClientID) != ""
}

type DatabaseOptions struct {
	Path string
}

type CollectionOptions struct {
	Enabled           bool
	PollInterval      time.Duration
	CollectionTimeout time.Duration
	RetryMinimumDelay time.Duration
	RetryMaximumDelay time.Duration
}

type CollectionMap struct {
	Chzzk CollectionOptions
	Soop  CollectionOptions
}

type ChatOptions struct {
	Enabled          bool
	RetentionDays    int
	AllowedSenderIDs []string
}

func Default() Config {
	return Config{
		Database: DatabaseOptions{
			Path: "data/raider.db",
		},
		Collection: CollectionMap{
			Chzzk: CollectionOptions{
				Enabled:           true,
				PollInterval:      10 * time.Minute,
				CollectionTimeout: 3 * time.Minute,
				RetryMinimumDelay: 1 * time.Second,
				RetryMaximumDelay: 3 * time.Second,
			},
			Soop: CollectionOptions{
				Enabled:           true,
				PollInterval:      10 * time.Minute,
				CollectionTimeout: 3 * time.Minute,
				RetryMinimumDelay: 1 * time.Second,
				RetryMaximumDelay: 3 * time.Second,
			},
		},
		Chat: ChatOptions{
			Enabled:       true,
			RetentionDays: 0,
		},
		HTTPPort:    "8080",
		Environment: "Production",
		AppUID:      1654,
	}
}

func Load(appSettingsDir string) (Config, error) {
	cfg := Default()

	if env := strings.TrimSpace(os.Getenv("ASPNETCORE_ENVIRONMENT")); env != "" {
		cfg.Environment = env
	}

	if appSettingsDir != "" {
		if err := applyJSONFile(&cfg, filepath.Join(appSettingsDir, "appsettings.json")); err != nil && !os.IsNotExist(err) {
			return cfg, err
		}
		if cfg.Environment != "" {
			envFile := filepath.Join(appSettingsDir, fmt.Sprintf("appsettings.%s.json", cfg.Environment))
			if err := applyJSONFile(&cfg, envFile); err != nil && !os.IsNotExist(err) {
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
	dir := filepath.Dir(c.Database.Path)
	if dir == "" || dir == "." {
		return "data"
	}
	return dir
}

type rawAppSettings struct {
	Raider *rawRaiderSection `json:"Raider"`
}

type rawRaiderSection struct {
	Chzzk      *rawChzzkSection      `json:"Chzzk"`
	Soop       *rawSoopSection       `json:"Soop"`
	Favorites  *rawFavoritesSection  `json:"Favorites"`
	Collection *rawCollectionSection `json:"Collection"`
	Chat       *rawChatSection       `json:"Chat"`
}

type rawChzzkSection struct {
	ClientID     *string `json:"ClientId"`
	ClientSecret *string `json:"ClientSecret"`
	RedirectURI  *string `json:"RedirectUri"`
}

type rawSoopSection struct {
	ClientID *string `json:"ClientId"`
}

type rawFavoritesSection struct {
	DatabasePath *string `json:"DatabasePath"`
}

type rawCollectionSection struct {
	Chzzk *rawCollectionItem `json:"Chzzk"`
	Soop  *rawCollectionItem `json:"Soop"`
}

type rawCollectionItem struct {
	Enabled           *bool   `json:"Enabled"`
	PollInterval      *string `json:"PollInterval"`
	CollectionTimeout *string `json:"CollectionTimeout"`
	RetryMinimumDelay *string `json:"RetryMinimumDelay"`
	RetryMaximumDelay *string `json:"RetryMaximumDelay"`
}

type rawChatSection struct {
	Enabled          *bool   `json:"Enabled"`
	RetentionDays    *int    `json:"RetentionDays"`
	AllowedSenderIDs *string `json:"AllowedSenderIds"`
}

func applyJSONFile(cfg *Config, path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// Strip UTF-8 BOM if present.
	data = []byte(strings.TrimPrefix(string(data), "\xef\xbb\xbf"))

	var raw rawAppSettings
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	if raw.Raider == nil {
		return nil
	}
	r := raw.Raider
	if r.Chzzk != nil {
		if r.Chzzk.ClientID != nil {
			cfg.Chzzk.ClientID = *r.Chzzk.ClientID
		}
		if r.Chzzk.ClientSecret != nil {
			cfg.Chzzk.ClientSecret = *r.Chzzk.ClientSecret
		}
		if r.Chzzk.RedirectURI != nil {
			cfg.Chzzk.RedirectURI = *r.Chzzk.RedirectURI
		}
	}
	if r.Soop != nil && r.Soop.ClientID != nil {
		cfg.Soop.ClientID = *r.Soop.ClientID
	}
	if r.Favorites != nil && r.Favorites.DatabasePath != nil {
		cfg.Database.Path = *r.Favorites.DatabasePath
	}
	if r.Collection != nil {
		if r.Collection.Chzzk != nil {
			applyRawCollection(&cfg.Collection.Chzzk, r.Collection.Chzzk)
		}
		if r.Collection.Soop != nil {
			applyRawCollection(&cfg.Collection.Soop, r.Collection.Soop)
		}
	}
	if r.Chat != nil {
		if r.Chat.Enabled != nil {
			cfg.Chat.Enabled = *r.Chat.Enabled
		}
		if r.Chat.RetentionDays != nil && *r.Chat.RetentionDays > 0 {
			cfg.Chat.RetentionDays = *r.Chat.RetentionDays
		}
		if r.Chat.AllowedSenderIDs != nil {
			cfg.Chat.AllowedSenderIDs = splitCSV(*r.Chat.AllowedSenderIDs)
		}
	}
	return nil
}

func applyRawCollection(dst *CollectionOptions, src *rawCollectionItem) {
	if src.Enabled != nil {
		dst.Enabled = *src.Enabled
	}
	if src.PollInterval != nil {
		if d, err := ParseDuration(*src.PollInterval); err == nil {
			dst.PollInterval = d
		}
	}
	if src.CollectionTimeout != nil {
		if d, err := ParseDuration(*src.CollectionTimeout); err == nil {
			dst.CollectionTimeout = d
		}
	}
	if src.RetryMinimumDelay != nil {
		if d, err := ParseDuration(*src.RetryMinimumDelay); err == nil {
			dst.RetryMinimumDelay = d
		}
	}
	if src.RetryMaximumDelay != nil {
		if d, err := ParseDuration(*src.RetryMaximumDelay); err == nil {
			dst.RetryMaximumDelay = d
		}
	}
}

func applyEnv(cfg *Config, environ []string) {
	envMap := make(map[string]string, len(environ))
	for _, entry := range environ {
		k, v, ok := strings.Cut(entry, "=")
		if !ok {
			continue
		}
		envMap[strings.ToUpper(k)] = v
	}

	if v, ok := envMap["ASPNETCORE_HTTP_PORTS"]; ok && strings.TrimSpace(v) != "" {
		first := strings.TrimSpace(strings.Split(v, ";")[0])
		first = strings.TrimPrefix(first, ":")
		if first != "" {
			cfg.HTTPPort = first
		}
	}
	if v, ok := envMap["ASPNETCORE_ENVIRONMENT"]; ok && strings.TrimSpace(v) != "" {
		cfg.Environment = strings.TrimSpace(v)
	}
	if v, ok := envMap["APP_UID"]; ok && strings.TrimSpace(v) != "" {
		if uid, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && uid >= 0 {
			cfg.AppUID = uid
		}
	}
	if v, ok := envMap["RAIDER_STATIC_DIR"]; ok && strings.TrimSpace(v) != "" {
		cfg.StaticDir = strings.TrimSpace(v)
	}

	if v, ok := envMap["RAIDER__CHZZK__CLIENTID"]; ok {
		cfg.Chzzk.ClientID = v
	}
	if v, ok := envMap["RAIDER__CHZZK__CLIENTSECRET"]; ok {
		cfg.Chzzk.ClientSecret = v
	}
	if v, ok := envMap["RAIDER__CHZZK__REDIRECTURI"]; ok {
		cfg.Chzzk.RedirectURI = v
	}
	if v, ok := envMap["RAIDER__SOOP__CLIENTID"]; ok {
		cfg.Soop.ClientID = v
	}
	if v, ok := envMap["RAIDER__FAVORITES__DATABASEPATH"]; ok && strings.TrimSpace(v) != "" {
		cfg.Database.Path = strings.TrimSpace(v)
	}

	applyCollectionEnv(&cfg.Collection.Chzzk, "RAIDER__COLLECTION__CHZZK__", envMap)
	applyCollectionEnv(&cfg.Collection.Soop, "RAIDER__COLLECTION__SOOP__", envMap)

	if v, ok := envMap["RAIDER__CHAT__ENABLED"]; ok {
		if b, err := strconv.ParseBool(strings.TrimSpace(v)); err == nil {
			cfg.Chat.Enabled = b
		}
	}
	if v, ok := envMap["RAIDER__CHAT__RETENTIONDAYS"]; ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
			cfg.Chat.RetentionDays = n
		}
	}
	if v, ok := envMap["RAIDER__CHAT__ALLOWEDSENDERIDS"]; ok {
		cfg.Chat.AllowedSenderIDs = splitCSV(v)
	}
}

func applyCollectionEnv(dst *CollectionOptions, prefix string, envMap map[string]string) {
	if v, ok := envMap[prefix+"ENABLED"]; ok {
		if b, err := strconv.ParseBool(strings.TrimSpace(v)); err == nil {
			dst.Enabled = b
		}
	}
	if v, ok := envMap[prefix+"POLLINTERVAL"]; ok {
		if d, err := ParseDuration(v); err == nil {
			dst.PollInterval = d
		}
	}
	if v, ok := envMap[prefix+"COLLECTIONTIMEOUT"]; ok {
		if d, err := ParseDuration(v); err == nil {
			dst.CollectionTimeout = d
		}
	}
	if v, ok := envMap[prefix+"RETRYMINIMUMDELAY"]; ok {
		if d, err := ParseDuration(v); err == nil {
			dst.RetryMinimumDelay = d
		}
	}
	if v, ok := envMap[prefix+"RETRYMAXIMUMDELAY"]; ok {
		if d, err := ParseDuration(v); err == nil {
			dst.RetryMaximumDelay = d
		}
	}
}

// ParseDuration parses Go durations ("10m") and .NET TimeSpan strings ("00:10:00", "1.02:03:04").
func ParseDuration(raw string) (time.Duration, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("empty duration")
	}
	if d, err := time.ParseDuration(s); err == nil {
		return d, nil
	}

	var days int
	if dotIdx := strings.Index(s, "."); dotIdx != -1 {
		colonIdx := strings.Index(s, ":")
		if colonIdx != -1 && dotIdx < colonIdx {
			d, err := strconv.Atoi(s[:dotIdx])
			if err != nil {
				return 0, fmt.Errorf("invalid timespan days: %w", err)
			}
			days = d
			s = s[dotIdx+1:]
		}
	}

	parts := strings.Split(s, ":")
	if len(parts) != 3 {
		return 0, fmt.Errorf("invalid duration %q", raw)
	}
	hours, err := strconv.Atoi(parts[0])
	if err != nil {
		return 0, err
	}
	mins, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, err
	}
	secs, err := strconv.ParseFloat(parts[2], 64)
	if err != nil {
		return 0, err
	}

	total := time.Duration(days)*24*time.Hour +
		time.Duration(hours)*time.Hour +
		time.Duration(mins)*time.Minute +
		time.Duration(secs*float64(time.Second))
	return total, nil
}

func splitCSV(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]struct{})
	for _, p := range parts {
		v := strings.TrimSpace(p)
		if v == "" {
			continue
		}
		if _, ok := seen[v]; ok {
			continue
		}
		seen[v] = struct{}{}
		out = append(out, v)
	}
	return out
}
