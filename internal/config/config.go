// Package config loads, defaults, overrides and validates the service
// configuration.
//
// One YAML file is the base, environment variables win over it, and secrets are
// never read from the file itself - the file only names the variable that holds
// them.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/robfig/cron/v3"
	"go.yaml.in/yaml/v3"
)

// Duration is a time.Duration that unmarshals from strings like "30s" or "24h".
type Duration time.Duration

// Std returns the underlying duration.
func (d Duration) Std() time.Duration { return time.Duration(d) }

func (d Duration) String() string { return time.Duration(d).String() }

// UnmarshalYAML parses a duration from a YAML string.
func (d *Duration) UnmarshalYAML(node *yaml.Node) error {
	var s string
	if err := node.Decode(&s); err != nil {
		return fmt.Errorf("duration must be a string like \"30s\": %w", err)
	}
	parsed, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("invalid duration %q", s)
	}
	*d = Duration(parsed)
	return nil
}

// Config is the whole configuration tree.
type Config struct {
	Jellyfin Jellyfin `yaml:"jellyfin"`
	AniList  AniList  `yaml:"anilist"`
	Mapping  Mapping  `yaml:"mapping"`
	Database Database `yaml:"database"`
	Match    Match    `yaml:"match"`
	Schedule Schedule `yaml:"schedule"`
	Digest   Digest   `yaml:"digest"`
	Mail     Mail     `yaml:"mail"`
	Log      Log      `yaml:"log"`
}

// Jellyfin describes the media server this service reads.
type Jellyfin struct {
	URL        string   `yaml:"url"`
	APIKeyEnv  string   `yaml:"api_key_env"`
	APIKeyFile string   `yaml:"api_key_file"`
	APIKey     string   `yaml:"api_key"`
	LibraryIDs []string `yaml:"library_ids"`
	Genre      string   `yaml:"genre"`
	Timeout    Duration `yaml:"timeout"`
}

// AniList describes the metadata source.
type AniList struct {
	URL         string   `yaml:"url"`
	CacheTTL    Duration `yaml:"cache_ttl"`
	MinInterval Duration `yaml:"min_interval"`
}

// Mapping describes the id map that bridges library ids and AniList ids.
type Mapping struct {
	URL     string   `yaml:"url"`
	Refresh Duration `yaml:"refresh"`
	Path    string   `yaml:"path"`
}

// Database is the cache and event log location.
type Database struct {
	Path string `yaml:"path"`
}

// Match controls automatic title resolution.
type Match struct {
	MinConfidence float64 `yaml:"min_confidence"`
}

// Schedule holds cron expressions.
type Schedule struct {
	Sync   string `yaml:"sync"`
	Check  string `yaml:"check"`
	Digest string `yaml:"digest"`
}

// Digest controls the shape of one email.
type Digest struct {
	Locale               string `yaml:"locale"`
	MaxTitles            int    `yaml:"max_titles"`
	BaseURL              string `yaml:"base_url"`
	SubjectPrefix        string `yaml:"subject_prefix"`
	IncludeAnnouncements bool   `yaml:"include_announcements"`
}

// Mail is plain SMTP, deliberately provider-agnostic.
type Mail struct {
	Host         string   `yaml:"host"`
	Port         int      `yaml:"port"`
	TLS          string   `yaml:"tls"`
	Username     string   `yaml:"username"`
	PasswordEnv  string   `yaml:"password_env"`
	PasswordFile string   `yaml:"password_file"`
	Password     string   `yaml:"password"`
	From         string   `yaml:"from"`
	To           []string `yaml:"to"`
}

// Log configures output.
type Log struct {
	Level  string `yaml:"level"`
	Format string `yaml:"format"`
}

// TLS modes accepted by the mailer.
const (
	TLSImplicit = "implicit"
	TLSStartTLS = "starttls"
	TLSNone     = "none"
)

// Supported locales.
var locales = map[string]bool{"ru": true, "en": true}

var logLevels = map[string]bool{"debug": true, "info": true, "warn": true, "error": true}

var logFormats = map[string]bool{"text": true, "json": true}

// Default returns a configuration with every default applied.
func Default() *Config {
	return &Config{
		Jellyfin: Jellyfin{
			APIKeyEnv: "SHIRASE_JELLYFIN_API_KEY",
			Timeout:   Duration(30 * time.Second),
		},
		AniList: AniList{
			URL:         "https://graphql.anilist.co",
			CacheTTL:    Duration(24 * time.Hour),
			MinInterval: Duration(750 * time.Millisecond),
		},
		Mapping: Mapping{
			URL:     "https://raw.githubusercontent.com/Fribb/anime-lists/master/anime-list-full.json",
			Refresh: Duration(720 * time.Hour),
			Path:    "/state/anime-list-full.json",
		},
		Database: Database{Path: "/state/shirase.db"},
		Match:    Match{MinConfidence: 0.85},
		Schedule: Schedule{Sync: "0 21 * * *", Check: "10 21 * * *", Digest: "0 9 * * *"},
		Digest: Digest{
			Locale:               "ru",
			MaxTitles:            40,
			SubjectPrefix:        "[shirase]",
			IncludeAnnouncements: true,
		},
		Mail: Mail{Port: 465, TLS: TLSImplicit, PasswordEnv: "SHIRASE_SMTP_PASSWORD"},
		Log:  Log{Level: "info", Format: "text"},
	}
}

// Load reads the file, applies defaults, environment overrides and secrets, then
// validates the result.
func Load(path string) (*Config, error) {
	if path == "" {
		path = os.Getenv("SHIRASE_CONFIG")
	}
	if path == "" {
		path = "/config/config.yml"
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}

	cfg := Default()
	if err := yaml.Unmarshal(raw, cfg); err != nil {
		return nil, fmt.Errorf("parse config %s: %w", path, err)
	}

	if err := cfg.resolveSecrets(); err != nil {
		return nil, fmt.Errorf("invalid config %s:\n%w", path, err)
	}
	if err := cfg.applyEnv(); err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, fmt.Errorf("invalid config %s:\n%w", path, err)
	}
	return cfg, nil
}

// resolveSecrets reads a secret from the variable the file names, or from the
// file it names, in that order.
//
// Files exist because a password with a dollar sign inside is silently mangled
// on its way through an environment variable in some orchestrators.
func (c *Config) resolveSecrets() error {
	var errs []error

	if v := os.Getenv(c.Jellyfin.APIKeyEnv); v != "" {
		c.Jellyfin.APIKey = v
	} else if c.Jellyfin.APIKeyFile != "" {
		value, err := readSecret(c.Jellyfin.APIKeyFile)
		if err != nil {
			errs = append(errs, fmt.Errorf("jellyfin.api_key_file: %w", err))
		} else if value != "" {
			c.Jellyfin.APIKey = value
		}
	}

	if v := os.Getenv(c.Mail.PasswordEnv); v != "" {
		c.Mail.Password = v
	} else if c.Mail.PasswordFile != "" {
		value, err := readSecret(c.Mail.PasswordFile)
		if err != nil {
			errs = append(errs, fmt.Errorf("mail.password_file: %w", err))
		} else if value != "" {
			c.Mail.Password = value
		}
	}

	return errors.Join(errs...)
}

// readSecret reads a one-line secret file, ignoring the trailing newline editors
// and echo add.
func readSecret(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(raw), "\r\n"), nil
}

// applyEnv lets anything in the config be overridden from the environment, which
// is how a container is tuned without rebuilding its file.
func (c *Config) applyEnv() error {
	stringEnv("SHIRASE_JELLYFIN_URL", &c.Jellyfin.URL)
	stringEnv("SHIRASE_JELLYFIN_API_KEY", &c.Jellyfin.APIKey)
	stringEnv("SHIRASE_JELLYFIN_GENRE", &c.Jellyfin.Genre)
	stringEnv("SHIRASE_ANILIST_URL", &c.AniList.URL)
	stringEnv("SHIRASE_MAPPING_URL", &c.Mapping.URL)
	stringEnv("SHIRASE_DB_PATH", &c.Database.Path)
	stringEnv("SHIRASE_SMTP_HOST", &c.Mail.Host)
	stringEnv("SHIRASE_SMTP_TLS", &c.Mail.TLS)
	stringEnv("SHIRASE_SMTP_USERNAME", &c.Mail.Username)
	stringEnv("SHIRASE_SMTP_PASSWORD", &c.Mail.Password)
	stringEnv("SHIRASE_MAIL_FROM", &c.Mail.From)
	stringEnv("SHIRASE_SCHEDULE_SYNC", &c.Schedule.Sync)
	stringEnv("SHIRASE_SCHEDULE_CHECK", &c.Schedule.Check)
	stringEnv("SHIRASE_SCHEDULE_DIGEST", &c.Schedule.Digest)
	stringEnv("SHIRASE_DIGEST_LOCALE", &c.Digest.Locale)
	stringEnv("SHIRASE_LOG_LEVEL", &c.Log.Level)
	stringEnv("SHIRASE_LOG_FORMAT", &c.Log.Format)

	listEnv("SHIRASE_JELLYFIN_LIBRARY_IDS", &c.Jellyfin.LibraryIDs)
	listEnv("SHIRASE_MAIL_TO", &c.Mail.To)

	if v, ok := os.LookupEnv("SHIRASE_SMTP_PORT"); ok {
		port, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil {
			return fmt.Errorf("SHIRASE_SMTP_PORT: %q is not a number", v)
		}
		c.Mail.Port = port
	}
	return nil
}

func stringEnv(name string, dst *string) {
	if v, ok := os.LookupEnv(name); ok && strings.TrimSpace(v) != "" {
		*dst = strings.TrimSpace(v)
	}
}

func listEnv(name string, dst *[]string) {
	v, ok := os.LookupEnv(name)
	if !ok || strings.TrimSpace(v) == "" {
		return
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	*dst = out
}

// Validate reports every problem at once instead of failing on the first one.
func (c *Config) Validate() error {
	var errs []error

	if c.Jellyfin.URL == "" {
		errs = append(errs, errors.New("jellyfin.url is required"))
	} else if u, err := url.Parse(c.Jellyfin.URL); err != nil || u.Host == "" {
		errs = append(errs, fmt.Errorf("jellyfin.url %q is not a valid URL", c.Jellyfin.URL))
	}

	if c.Jellyfin.APIKey == "" {
		errs = append(errs, fmt.Errorf("jellyfin API key is empty: set %s or jellyfin.api_key_file", c.Jellyfin.APIKeyEnv))
	}

	switch {
	case c.Jellyfin.Timeout <= 0:
		errs = append(errs, errors.New("jellyfin.timeout must be positive"))
	}

	if c.AniList.URL == "" {
		errs = append(errs, errors.New("anilist.url is required"))
	}
	if c.AniList.CacheTTL <= 0 {
		errs = append(errs, errors.New("anilist.cache_ttl must be positive"))
	}
	if c.AniList.MinInterval < 0 {
		errs = append(errs, errors.New("anilist.min_interval cannot be negative"))
	}

	if c.Mapping.URL == "" {
		errs = append(errs, errors.New("mapping.url is required"))
	}
	if c.Mapping.Path == "" {
		errs = append(errs, errors.New("mapping.path is required"))
	}
	if c.Mapping.Refresh <= 0 {
		errs = append(errs, errors.New("mapping.refresh must be positive"))
	}

	if c.Database.Path == "" {
		errs = append(errs, errors.New("database.path is required"))
	}

	if c.Match.MinConfidence < 0 || c.Match.MinConfidence > 1 {
		errs = append(errs, fmt.Errorf("match.min_confidence %v must be between 0 and 1", c.Match.MinConfidence))
	}

	if _, err := cron.ParseStandard(c.Schedule.Sync); err != nil {
		errs = append(errs, fmt.Errorf("schedule.sync %q is not a cron expression", c.Schedule.Sync))
	}
	if _, err := cron.ParseStandard(c.Schedule.Check); err != nil {
		errs = append(errs, fmt.Errorf("schedule.check %q is not a cron expression", c.Schedule.Check))
	}
	if _, err := cron.ParseStandard(c.Schedule.Digest); err != nil {
		errs = append(errs, fmt.Errorf("schedule.digest %q is not a cron expression", c.Schedule.Digest))
	}

	if !locales[c.Digest.Locale] {
		errs = append(errs, fmt.Errorf("digest.locale %q is not supported (ru, en)", c.Digest.Locale))
	}
	if c.Digest.MaxTitles < 1 {
		errs = append(errs, errors.New("digest.max_titles must be at least 1"))
	}

	if c.Mail.Host == "" {
		errs = append(errs, errors.New("mail.host is required"))
	}
	if c.Mail.Port < 1 || c.Mail.Port > 65535 {
		errs = append(errs, fmt.Errorf("mail.port %d is out of range", c.Mail.Port))
	}
	switch c.Mail.TLS {
	case TLSImplicit, TLSStartTLS, TLSNone:
	default:
		errs = append(errs, fmt.Errorf("mail.tls %q must be one of implicit, starttls, none", c.Mail.TLS))
	}
	if c.Mail.From == "" {
		errs = append(errs, errors.New("mail.from is required"))
	}
	if len(c.Mail.To) == 0 {
		errs = append(errs, errors.New("mail.to needs at least one recipient"))
	}
	if c.Mail.Username != "" && c.Mail.Password == "" {
		errs = append(errs, fmt.Errorf("mail.password is empty: set %s, mail.password_file, or leave mail.username empty", c.Mail.PasswordEnv))
	}

	if !logLevels[c.Log.Level] {
		errs = append(errs, fmt.Errorf("log.level %q must be one of debug, info, warn, error", c.Log.Level))
	}
	if !logFormats[c.Log.Format] {
		errs = append(errs, fmt.Errorf("log.format %q must be text or json", c.Log.Format))
	}

	return errors.Join(errs...)
}
