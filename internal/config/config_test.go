package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// minimal is a valid file: the four required keys and nothing else.
const minimal = `
jellyfin:
  url: https://media.example.com
mail:
  host: smtp.example.com
  from: shirase@example.com
  to:
    - admin@example.com
`

func write(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yml")
	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	return path
}

func load(t *testing.T, body string) (*Config, error) {
	t.Helper()
	t.Setenv("SHIRASE_JELLYFIN_API_KEY", "test-key")
	return Load(write(t, body))
}

func TestLoadAppliesDefaults(t *testing.T) {
	cfg, err := load(t, minimal)
	require.NoError(t, err)

	assert.Equal(t, "https://graphql.anilist.co", cfg.AniList.URL)
	assert.Equal(t, 24*time.Hour, cfg.AniList.CacheTTL.Std())
	assert.Equal(t, 750*time.Millisecond, cfg.AniList.MinInterval.Std())
	assert.Equal(t, "/state/shirase.db", cfg.Database.Path)
	assert.Equal(t, 465, cfg.Mail.Port)
	assert.Equal(t, TLSImplicit, cfg.Mail.TLS)
	assert.Equal(t, "0 21 * * *", cfg.Schedule.Sync)
	assert.Equal(t, "10 21 * * *", cfg.Schedule.Check)
	assert.Equal(t, "0 9 * * *", cfg.Schedule.Digest)
	assert.Equal(t, "ru", cfg.Digest.Locale)
	assert.Equal(t, 40, cfg.Digest.MaxTitles)
	assert.True(t, cfg.Digest.IncludeAnnouncements)
	assert.Equal(t, 0.85, cfg.Match.MinConfidence)
	assert.Equal(t, "info", cfg.Log.Level)
	assert.Empty(t, cfg.Jellyfin.Genre, "no genre filter by default")
	assert.Equal(t, 30*time.Second, cfg.Jellyfin.Timeout.Std())
}

func TestLoadReadsSecretsFromNamedVariables(t *testing.T) {
	t.Setenv("SHIRASE_JELLYFIN_API_KEY", "from-env")
	cfg, err := Load(write(t, minimal))
	require.NoError(t, err)
	assert.Equal(t, "from-env", cfg.Jellyfin.APIKey)
}

func TestFileValueIsIgnoredWhenVariableResolves(t *testing.T) {
	body := strings.Replace(minimal, "url: https://media.example.com",
		"url: https://media.example.com\n  api_key: from-file", 1)
	t.Setenv("SHIRASE_JELLYFIN_API_KEY", "from-env")

	cfg, err := Load(write(t, body))
	require.NoError(t, err)
	assert.Equal(t, "from-env", cfg.Jellyfin.APIKey, "environment must win over the file")
}

func TestEnvironmentOverridesFile(t *testing.T) {
	t.Setenv("SHIRASE_JELLYFIN_API_KEY", "k")
	t.Setenv("SHIRASE_SCHEDULE_SYNC", "0 20 * * *")
	t.Setenv("SHIRASE_SCHEDULE_CHECK", "*/15 * * * *")
	t.Setenv("SHIRASE_SMTP_PORT", "587")
	t.Setenv("SHIRASE_SMTP_TLS", "starttls")
	t.Setenv("SHIRASE_MAIL_TO", "a@example.com, b@example.com")
	t.Setenv("SHIRASE_DIGEST_LOCALE", "en")

	cfg, err := Load(write(t, minimal))
	require.NoError(t, err)

	assert.Equal(t, "0 20 * * *", cfg.Schedule.Sync)
	assert.Equal(t, "*/15 * * * *", cfg.Schedule.Check)
	assert.Equal(t, 587, cfg.Mail.Port)
	assert.Equal(t, TLSStartTLS, cfg.Mail.TLS)
	assert.Equal(t, []string{"a@example.com", "b@example.com"}, cfg.Mail.To)
	assert.Equal(t, "en", cfg.Digest.Locale)
}

func TestSecretsFromFiles(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "api_key")
	pwFile := filepath.Join(dir, "smtp_password")
	require.NoError(t, os.WriteFile(keyFile, []byte("file-key\n"), 0o600))
	require.NoError(t, os.WriteFile(pwFile, []byte("p@ss$word"), 0o600))

	body := `
jellyfin:
  url: https://media.example.com
  api_key_file: ` + keyFile + `
mail:
  host: smtp.example.com
  username: someone
  password_file: ` + pwFile + `
  from: shirase@example.com
  to: [admin@example.com]
`
	t.Setenv("SHIRASE_JELLYFIN_API_KEY", "")

	cfg, err := Load(write(t, body))
	require.NoError(t, err)
	assert.Equal(t, "file-key", cfg.Jellyfin.APIKey, "trailing newline must be trimmed")
	assert.Equal(t, "p@ss$word", cfg.Mail.Password, "a dollar sign must survive untouched")
}

func TestEnvironmentWinsOverFile(t *testing.T) {
	dir := t.TempDir()
	keyFile := filepath.Join(dir, "api_key")
	require.NoError(t, os.WriteFile(keyFile, []byte("file-key"), 0o600))

	body := `
jellyfin:
  url: https://media.example.com
  api_key_file: ` + keyFile + `
mail:
  host: smtp.example.com
  from: shirase@example.com
  to: [admin@example.com]
`
	t.Setenv("SHIRASE_JELLYFIN_API_KEY", "env-key")

	cfg, err := Load(write(t, body))
	require.NoError(t, err)
	assert.Equal(t, "env-key", cfg.Jellyfin.APIKey)
}

func TestMissingSecretFileIsReported(t *testing.T) {
	body := `
jellyfin:
  url: https://media.example.com
  api_key_file: /nonexistent/api_key
mail:
  host: smtp.example.com
  from: shirase@example.com
  to: [admin@example.com]
`
	t.Setenv("SHIRASE_JELLYFIN_API_KEY", "")

	_, err := Load(write(t, body))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "jellyfin.api_key_file")
}

func TestBadEnvironmentValuesFail(t *testing.T) {
	t.Setenv("SHIRASE_JELLYFIN_API_KEY", "k")
	t.Setenv("SHIRASE_SMTP_PORT", "not-a-port")

	_, err := Load(write(t, minimal))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "SHIRASE_SMTP_PORT")
}

func TestValidationReportsEveryProblem(t *testing.T) {
	t.Setenv("SHIRASE_JELLYFIN_API_KEY", "")
	path := write(t, "digest:\n  locale: de\n  max_titles: 0\nmail:\n  port: 70000\n  tls: weird\n")

	_, err := Load(path)
	require.Error(t, err)

	msg := err.Error()
	for _, want := range []string{
		"jellyfin.url is required",
		"jellyfin API key is empty",
		"mail.host is required",
		"mail.port 70000 is out of range",
		"must be one of implicit, starttls, none",
		"mail.to needs at least one recipient",
		"digest.locale \"de\" is not supported",
		"digest.max_titles must be at least 1",
	} {
		assert.Contains(t, msg, want)
	}
}

func TestValidationRejectsBadCron(t *testing.T) {
	t.Setenv("SHIRASE_JELLYFIN_API_KEY", "k")
	body := minimal + "\nschedule:\n  check: \"every day\"\n"

	_, err := Load(write(t, body))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "schedule.check")
}

func TestValidationRequiresPasswordWhenUsernameSet(t *testing.T) {
	t.Setenv("SHIRASE_JELLYFIN_API_KEY", "k")
	body := strings.Replace(minimal, "host: smtp.example.com", "host: smtp.example.com\n  username: someone", 1)

	_, err := Load(write(t, body))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "mail.password is empty")
}

func TestMissingFileIsAnError(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "nope.yml"))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "read config")
}

func TestDurationParsingRejectsGarbage(t *testing.T) {
	t.Setenv("SHIRASE_JELLYFIN_API_KEY", "k")
	body := `
jellyfin:
  url: https://media.example.com
  timeout: soon
mail:
  host: smtp.example.com
  from: shirase@example.com
  to: [admin@example.com]
`
	_, err := Load(write(t, body))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid duration")
}
