package config_test

import (
	"encoding/base64"
	"os"
	"testing"
	"time"

	appconfig "github.com/aristorinjuang/lesstruct/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad_DatabaseDriver(t *testing.T) {
	t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")

	tests := []struct {
		name     string
		setupEnv func(*testing.T)
		wantErr  bool
		errMsg   string
		checkCfg func(*testing.T, *appconfig.Config)
	}{
		{
			name: "default sqlite driver",
			setupEnv: func(t *testing.T) {
				_ = os.Unsetenv("DB_DRIVER")
				_ = os.Unsetenv("DB_DSN")
				_ = os.Unsetenv("DB_POOL_MAX_CONNS")
			},
			wantErr: false,
			checkCfg: func(t *testing.T, cfg *appconfig.Config) {
				assert.Equal(t, "sqlite", cfg.DBDriver)
				assert.Equal(t, "", cfg.DBDSN)
				assert.Equal(t, 20, cfg.DBPoolMaxConns)
			},
		},
		{
			name: "postgres driver with valid DSN",
			setupEnv: func(t *testing.T) {
				t.Setenv("DB_DRIVER", "postgres")
				t.Setenv("DB_DSN", "postgres://user:pass@localhost:5432/db?sslmode=disable")
				t.Setenv("DB_POOL_MAX_CONNS", "20")
			},
			wantErr: false,
			checkCfg: func(t *testing.T, cfg *appconfig.Config) {
				assert.Equal(t, "postgres", cfg.DBDriver)
				assert.Equal(t, "postgres://user:pass@localhost:5432/db?sslmode=disable", cfg.DBDSN)
				assert.Equal(t, 20, cfg.DBPoolMaxConns)
			},
		},
		{
			name: "postgres driver without DB_DSN",
			setupEnv: func(t *testing.T) {
				t.Setenv("DB_DRIVER", "postgres")
				_ = os.Unsetenv("DB_DSN")
				_ = os.Unsetenv("DB_POOL_MAX_CONNS")
			},
			wantErr: true,
			errMsg:  "DB_DSN is required when DB_DRIVER=postgres",
		},
		{
			name: "postgres driver with invalid pool size",
			setupEnv: func(t *testing.T) {
				t.Setenv("DB_DRIVER", "postgres")
				t.Setenv("DB_DSN", "postgres://user:pass@localhost:5432/db?sslmode=disable")
				t.Setenv("DB_POOL_MAX_CONNS", "0")
			},
			wantErr: true,
			errMsg:  "DB_POOL_MAX_CONNS must be at least 1",
		},
		{
			name: "mysql driver with valid DSN",
			setupEnv: func(t *testing.T) {
				t.Setenv("DB_DRIVER", "mysql")
				t.Setenv("DB_DSN", "user:password@tcp(localhost:3306)/lesstruct?parseTime=true&multiStatements=true")
				t.Setenv("DB_POOL_MAX_CONNS", "20")
			},
			wantErr: false,
			checkCfg: func(t *testing.T, cfg *appconfig.Config) {
				assert.Equal(t, "mysql", cfg.DBDriver)
				assert.Equal(t, "user:password@tcp(localhost:3306)/lesstruct?parseTime=true&multiStatements=true", cfg.DBDSN)
				assert.Equal(t, 20, cfg.DBPoolMaxConns)
			},
		},
		{
			name: "mysql driver without DB_DSN",
			setupEnv: func(t *testing.T) {
				t.Setenv("DB_DRIVER", "mysql")
				_ = os.Unsetenv("DB_DSN")
				_ = os.Unsetenv("DB_POOL_MAX_CONNS")
			},
			wantErr: true,
			errMsg:  "DB_DSN is required when DB_DRIVER=mysql",
		},
		{
			name: "mysql driver without parseTime=true",
			setupEnv: func(t *testing.T) {
				t.Setenv("DB_DRIVER", "mysql")
				t.Setenv("DB_DSN", "user:password@tcp(localhost:3306)/lesstruct?multiStatements=true")
				t.Setenv("DB_POOL_MAX_CONNS", "20")
			},
			wantErr: true,
			errMsg:  "DB_DSN must contain parseTime=true for MySQL driver",
		},
		{
			name: "mysql driver without multiStatements=true",
			setupEnv: func(t *testing.T) {
				t.Setenv("DB_DRIVER", "mysql")
				t.Setenv("DB_DSN", "user:password@tcp(localhost:3306)/lesstruct?parseTime=true")
				t.Setenv("DB_POOL_MAX_CONNS", "20")
			},
			wantErr: true,
			errMsg:  "DB_DSN must contain multiStatements=true for MySQL driver",
		},
		{
			name: "mysql driver with invalid pool size",
			setupEnv: func(t *testing.T) {
				t.Setenv("DB_DRIVER", "mysql")
				t.Setenv("DB_DSN", "user:password@tcp(localhost:3306)/lesstruct?parseTime=true&multiStatements=true")
				t.Setenv("DB_POOL_MAX_CONNS", "0")
			},
			wantErr: true,
			errMsg:  "DB_POOL_MAX_CONNS must be at least 1",
		},
		{
			name: "unsupported database driver",
			setupEnv: func(t *testing.T) {
				t.Setenv("DB_DRIVER", "mongodb")
				_ = os.Unsetenv("DB_DSN")
				_ = os.Unsetenv("DB_POOL_MAX_CONNS")
			},
			wantErr: true,
			errMsg:  `unsupported DB_DRIVER "mongodb": must be 'sqlite', 'postgres', or 'mysql'`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setupEnv(t)
			cfg, err := appconfig.Load()

			if tt.wantErr {
				require.Error(t, err)
				if tt.errMsg != "" {
					assert.Contains(t, err.Error(), tt.errMsg)
				}
				return
			}
			require.NoError(t, err)
			if tt.checkCfg != nil {
				tt.checkCfg(t, cfg)
			}
		})
	}
}

func TestLoad_DevMode(t *testing.T) {
	t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")

	tests := []struct {
		name     string
		envVal   string
		expected bool
	}{
		{name: "true lowercase", envVal: "true", expected: true},
		{name: "TRUE uppercase", envVal: "TRUE", expected: true},
		{name: "1", envVal: "1", expected: true},
		{name: "false lowercase", envVal: "false", expected: false},
		{name: "FALSE uppercase", envVal: "FALSE", expected: false},
		{name: "0", envVal: "0", expected: false},
		{name: "empty string", envVal: "", expected: false},
		{name: "random string", envVal: "yes", expected: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("DEV_MODE", tt.envVal)

			cfg, err := appconfig.Load()
			require.NoError(t, err)
			assert.Equal(t, tt.expected, cfg.DevMode)
		})
	}
}

func TestLoad_SamRedaction(t *testing.T) {
	t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")

	tests := []struct {
		name     string
		setupEnv func(*testing.T)
		wantErr  bool
		checkCfg func(*testing.T, *appconfig.Config)
	}{
		{
			name: "disabled by default",
			setupEnv: func(t *testing.T) {
				_ = os.Unsetenv("AI_SAM_API_KEY")
				_ = os.Unsetenv("AI_SAM_MODEL")
				_ = os.Unsetenv("AI_SAM_CONCEPTS")
			},
			wantErr: false,
			checkCfg: func(t *testing.T, cfg *appconfig.Config) {
				assert.False(t, cfg.IsSamEnabled())
				assert.Equal(t, "", cfg.AISamAPIKey)
				assert.Equal(t, "sam-3.1", cfg.AISamModel)
				assert.Equal(t, "face,license plate,nudity", cfg.AISamConcepts)
			},
		},
		{
			name: "whitespace-only key counts as disabled",
			setupEnv: func(t *testing.T) {
				t.Setenv("AI_SAM_API_KEY", "   ")
				_ = os.Unsetenv("AI_SAM_MODEL")
				_ = os.Unsetenv("AI_SAM_CONCEPTS")
			},
			wantErr: false,
			checkCfg: func(t *testing.T, cfg *appconfig.Config) {
				assert.False(t, cfg.IsSamEnabled())
			},
		},
		{
			name: "enabled with key only",
			setupEnv: func(t *testing.T) {
				t.Setenv("AI_SAM_API_KEY", "meta-key")
				_ = os.Unsetenv("AI_SAM_MODEL")
				_ = os.Unsetenv("AI_SAM_CONCEPTS")
			},
			wantErr: false,
			checkCfg: func(t *testing.T, cfg *appconfig.Config) {
				assert.True(t, cfg.IsSamEnabled())
				assert.Equal(t, "meta-key", cfg.AISamAPIKey)
				assert.Equal(t, "sam-3.1", cfg.AISamModel)
				assert.Equal(t, "face,license plate,nudity", cfg.AISamConcepts)
			},
		},
		{
			name: "enabled with custom model and concepts",
			setupEnv: func(t *testing.T) {
				t.Setenv("AI_SAM_API_KEY", "meta-key")
				t.Setenv("AI_SAM_MODEL", "sam-3.1")
				t.Setenv("AI_SAM_CONCEPTS", "face,nudity")
			},
			wantErr: false,
			checkCfg: func(t *testing.T, cfg *appconfig.Config) {
				assert.True(t, cfg.IsSamEnabled())
				assert.Equal(t, "sam-3.1", cfg.AISamModel)
				assert.Equal(t, "face,nudity", cfg.AISamConcepts)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setupEnv(t)
			cfg, err := appconfig.Load()
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			if tt.checkCfg != nil {
				tt.checkCfg(t, cfg)
			}
		})
	}
}

func TestParsePIIMasterKey(t *testing.T) {
	valid := base64.StdEncoding.EncodeToString(make([]byte, 32))
	short := base64.StdEncoding.EncodeToString(make([]byte, 16))

	tests := []struct {
		name    string
		raw     string
		wantLen int
		wantErr bool
		errMsg  string
	}{
		{
			name:    "success - 32 random bytes",
			raw:     valid,
			wantLen: 32,
			wantErr: false,
		},
		{
			name:    "success - surrounding whitespace is tolerated",
			raw:     "  " + valid + "\n",
			wantLen: 32,
			wantErr: false,
		},
		{
			name:    "error - missing key fails closed",
			raw:     "",
			wantErr: true,
			errMsg:  "PII_MASTER_KEY is required",
		},
		{
			name:    "error - blank key fails closed",
			raw:     "   ",
			wantErr: true,
			errMsg:  "PII_MASTER_KEY is required",
		},
		{
			name:    "error - non-base64 value",
			raw:     "!!!not-base64!!!",
			wantErr: true,
			errMsg:  "must be base64-encoded",
		},
		{
			name:    "error - short key",
			raw:     short,
			wantErr: true,
			errMsg:  "must decode to 32 bytes",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key, err := appconfig.ParsePIIMasterKey(tt.raw)
			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.errMsg)
				return
			}
			require.NoError(t, err)
			assert.Len(t, key, tt.wantLen)
		})
	}
}

func TestLoad(t *testing.T) {
	tests := []struct {
		name        string
		setupEnv    func(*testing.T)
		wantErr     bool
		checkConfig func(*testing.T, *appconfig.Config)
	}{
		{
			name: "Default values",
			setupEnv: func(t *testing.T) {
				_ = os.Unsetenv("HOST")
				_ = os.Unsetenv("PORT")
				_ = os.Unsetenv("DB_PATH")
				_ = os.Unsetenv("LOG_LEVEL")
				_ = os.Unsetenv("DEV_MODE")
				_ = os.Unsetenv("THEME_DIR")
				// Set JWT_SECRET to empty to prevent .env loading (godotenv does not override existing vars).
				// Empty JWT_SECRET triggers "JWT_SECRET is required" validation error.
				t.Setenv("JWT_SECRET", "")
			},
			wantErr: true, // Missing JWT_SECRET
		},
		{
			name: "All environment variables set",
			setupEnv: func(t *testing.T) {
				t.Setenv("HOST", "127.0.0.1")
				t.Setenv("PORT", "9000")
				t.Setenv("DB_PATH", "custom/path/db.sqlite")
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				t.Setenv("LOG_LEVEL", "debug")
				_ = os.Unsetenv("DEV_MODE")
				t.Setenv("THEME_DIR", "themes/mytheme")
			},
			wantErr: false,
			checkConfig: func(t *testing.T, cfg *appconfig.Config) {
				assert.Equal(t, "127.0.0.1", cfg.Host, "Host")
				assert.Equal(t, 9000, cfg.Port, "Port")
				assert.Equal(t, "custom/path/db.sqlite", cfg.DBPath, "DBPath")
				assert.Equal(t, "test-secret-key-that-is-at-least-32-characters-long", cfg.JWTSecret, "JWTSecret")
				assert.Equal(t, "debug", cfg.LogLevel, "LogLevel")
				assert.Equal(t, "http://localhost:8080", cfg.SiteURL, "SiteURL default")
				assert.False(t, cfg.DevMode, "DevMode default")
				assert.Equal(t, "themes/mytheme", cfg.ThemeDir, "ThemeDir")
			},
		},
		{
			name: "THEME_DIR defaults to empty",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				_ = os.Unsetenv("THEME_DIR")
			},
			wantErr: false,
			checkConfig: func(t *testing.T, cfg *appconfig.Config) {
				assert.Equal(t, "", cfg.ThemeDir, "ThemeDir default")
			},
		},
		{
			name: "Missing JWT_SECRET",
			setupEnv: func(t *testing.T) {
				_ = os.Unsetenv("JWT_SECRET")
			},
			wantErr: true,
		},
		{
			name: "Agent failures budget defaults to fifteen",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				_ = os.Unsetenv("RATE_LIMIT_AGENT_FAILURES_PER_MINUTE")
			},
			wantErr: false,
			checkConfig: func(t *testing.T, cfg *appconfig.Config) {
				assert.Equal(t, 15, cfg.AgentFailuresPerMinute, "AgentFailuresPerMinute default")
			},
		},
		{
			name: "Agent failures budget reads the environment",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				t.Setenv("RATE_LIMIT_AGENT_FAILURES_PER_MINUTE", "7")
			},
			wantErr: false,
			checkConfig: func(t *testing.T, cfg *appconfig.Config) {
				assert.Equal(t, 7, cfg.AgentFailuresPerMinute, "AgentFailuresPerMinute")
			},
		},
		{
			name: "Agent failures budget below one falls back to fifteen",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				t.Setenv("RATE_LIMIT_AGENT_FAILURES_PER_MINUTE", "0")
			},
			wantErr: false,
			checkConfig: func(t *testing.T, cfg *appconfig.Config) {
				assert.Equal(t, 15, cfg.AgentFailuresPerMinute, "AgentFailuresPerMinute floor")
			},
		},
		{
			name: "Agent failures budget rejects negatives",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				t.Setenv("RATE_LIMIT_AGENT_FAILURES_PER_MINUTE", "-3")
			},
			wantErr: false,
			checkConfig: func(t *testing.T, cfg *appconfig.Config) {
				assert.Equal(t, 15, cfg.AgentFailuresPerMinute, "AgentFailuresPerMinute floor")
			},
		},
		{
			name: "Agent failures budget ignores non-numeric input",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				t.Setenv("RATE_LIMIT_AGENT_FAILURES_PER_MINUTE", "bogus")
			},
			wantErr: false,
			checkConfig: func(t *testing.T, cfg *appconfig.Config) {
				assert.Equal(t, 15, cfg.AgentFailuresPerMinute, "AgentFailuresPerMinute default")
			},
		},
		{
			name: "Module apply defaults to disabled",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				_ = os.Unsetenv("MODULE_APPLY_ENABLED")
				_ = os.Unsetenv("MODULE_APPLY_ROOT")
				_ = os.Unsetenv("GO_PATH")
				_ = os.Unsetenv("MODULE_APPLY_TIMEOUT")
			},
			wantErr: false,
			checkConfig: func(t *testing.T, cfg *appconfig.Config) {
				assert.False(t, cfg.IsModuleApplyEnabled(), "ModuleApplyEnabled default")
				assert.Equal(t, "", cfg.ModuleApplyRoot, "ModuleApplyRoot default")
				assert.Equal(t, "go", cfg.GoPath, "GoPath default")
				assert.Equal(t, 10*time.Minute, cfg.ModuleApplyTimeout, "ModuleApplyTimeout default")
			},
		},
		{
			name: "Module apply reads the environment",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				t.Setenv("MODULE_APPLY_ENABLED", "true")
				t.Setenv("MODULE_APPLY_ROOT", "/srv/lesstruct")
				t.Setenv("GO_PATH", "/usr/local/go/bin/go")
				t.Setenv("MODULE_APPLY_TIMEOUT", "20m")
			},
			wantErr: false,
			checkConfig: func(t *testing.T, cfg *appconfig.Config) {
				assert.True(t, cfg.IsModuleApplyEnabled(), "ModuleApplyEnabled")
				assert.Equal(t, "/srv/lesstruct", cfg.ModuleApplyRoot, "ModuleApplyRoot")
				assert.Equal(t, "/usr/local/go/bin/go", cfg.GoPath, "GoPath")
				assert.Equal(t, 20*time.Minute, cfg.ModuleApplyTimeout, "ModuleApplyTimeout")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setupEnv(t)
			cfg, err := appconfig.Load()

			if tt.wantErr {
				assert.Error(t, err, "Load() expected error")
				return
			}

			require.NoError(t, err, "Load() unexpected error")

			if tt.checkConfig != nil {
				tt.checkConfig(t, cfg)
			}
		})
	}
}

func TestLoad_SpeechToText(t *testing.T) {
	tests := []struct {
		name        string
		setupEnv    func(*testing.T)
		wantErr     bool
		errMsg      string
		checkConfig func(*testing.T, *appconfig.Config)
	}{
		{
			name: "success - defaults keep dictation disabled",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				_ = os.Unsetenv("AI_SPEECH_TO_TEXT_API_KEY")
				_ = os.Unsetenv("AI_SPEECH_TO_TEXT_BASE_URL")
				_ = os.Unsetenv("AI_SPEECH_TO_TEXT_MODEL")
				_ = os.Unsetenv("AI_SPEECH_TO_TEXT_PROVIDER")
			},
			wantErr: false,
			checkConfig: func(t *testing.T, cfg *appconfig.Config) {
				assert.Equal(t, "", cfg.AISpeechToTextAPIKey)
				assert.Equal(t, "https://api.meta.ai", cfg.AISpeechToTextBaseURL)
				assert.Equal(t, "muse-voice-transcribe-1.0", cfg.AISpeechToTextModel)
				assert.Equal(t, appconfig.SpeechToTextProviderMeta, cfg.AISpeechToTextProvider)
				assert.False(t, cfg.IsSpeechToTextEnabled())
			},
		},
		{
			name: "success - api key enables dictation",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				t.Setenv("AI_SPEECH_TO_TEXT_API_KEY", "meta-key")
				t.Setenv("AI_SPEECH_TO_TEXT_MODEL", "muse-voice-transcribe-1.0")
			},
			wantErr: false,
			checkConfig: func(t *testing.T, cfg *appconfig.Config) {
				assert.Equal(t, "meta-key", cfg.AISpeechToTextAPIKey)
				assert.True(t, cfg.IsSpeechToTextEnabled())
			},
		},
		{
			name: "success - openai provider with custom base url",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				t.Setenv("AI_SPEECH_TO_TEXT_API_KEY", "sk-key")
				t.Setenv("AI_SPEECH_TO_TEXT_PROVIDER", "openai")
				t.Setenv("AI_SPEECH_TO_TEXT_BASE_URL", "http://localhost:11434/v1")
			},
			wantErr: false,
			checkConfig: func(t *testing.T, cfg *appconfig.Config) {
				assert.Equal(t, appconfig.SpeechToTextProviderOpenAI, cfg.AISpeechToTextProvider)
				assert.Equal(t, "http://localhost:11434/v1", cfg.AISpeechToTextBaseURL)
				assert.True(t, cfg.IsSpeechToTextEnabled())
			},
		},
		{
			name: "success - provider value is normalized to lowercase",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				t.Setenv("AI_SPEECH_TO_TEXT_PROVIDER", "Meta")
			},
			wantErr: false,
			checkConfig: func(t *testing.T, cfg *appconfig.Config) {
				assert.Equal(t, appconfig.SpeechToTextProviderMeta, cfg.AISpeechToTextProvider)
			},
		},
		{
			name: "error - unknown provider fails closed",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				t.Setenv("AI_SPEECH_TO_TEXT_PROVIDER", "whisper-local")
			},
			wantErr: true,
			errMsg:  "AI_SPEECH_TO_TEXT_PROVIDER must be",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setupEnv(t)
			cfg, err := appconfig.Load()

			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.errMsg)
				return
			}
			require.NoError(t, err)

			if tt.checkConfig != nil {
				tt.checkConfig(t, cfg)
			}
		})
	}
}

func TestLoad_GeneratorReasoningBudgets(t *testing.T) {
	tests := []struct {
		name        string
		setupEnv    func(*testing.T)
		wantErr     bool
		errMsg      string
		checkConfig func(*testing.T, *appconfig.Config)
	}{
		{
			name: "success - defaults are low effort with a 65536 budget",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				_ = os.Unsetenv("AI_THEMGEN_REASONING_EFFORT")
				_ = os.Unsetenv("AI_THEMGEN_MAX_COMPLETION_TOKENS")
				_ = os.Unsetenv("AI_PLUGGEN_REASONING_EFFORT")
				_ = os.Unsetenv("AI_PLUGGEN_MAX_COMPLETION_TOKENS")
				_ = os.Unsetenv("AI_MODGEN_REASONING_EFFORT")
				_ = os.Unsetenv("AI_MODGEN_MAX_COMPLETION_TOKENS")
			},
			wantErr: false,
			checkConfig: func(t *testing.T, cfg *appconfig.Config) {
				assert.Equal(t, appconfig.ReasoningEffortLow, cfg.EffectiveThemGenReasoningEffort())
				assert.Equal(t, 65536, cfg.EffectiveThemGenMaxCompletionTokens())
				assert.Equal(t, appconfig.ReasoningEffortLow, cfg.EffectivePlugGenReasoningEffort())
				assert.Equal(t, 65536, cfg.EffectivePlugGenMaxCompletionTokens())
				assert.Equal(t, appconfig.ReasoningEffortLow, cfg.EffectiveModGenReasoningEffort())
				assert.Equal(t, 65536, cfg.EffectiveModGenMaxCompletionTokens())
			},
		},
		{
			name: "success - per-generator values load and normalize",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				t.Setenv("AI_THEMGEN_REASONING_EFFORT", "XHigh")
				t.Setenv("AI_THEMGEN_MAX_COMPLETION_TOKENS", "32768")
				t.Setenv("AI_PLUGGEN_REASONING_EFFORT", "off")
				t.Setenv("AI_PLUGGEN_MAX_COMPLETION_TOKENS", "2048")
				t.Setenv("AI_MODGEN_REASONING_EFFORT", "minimal")
				t.Setenv("AI_MODGEN_MAX_COMPLETION_TOKENS", "1024")
			},
			wantErr: false,
			checkConfig: func(t *testing.T, cfg *appconfig.Config) {
				assert.Equal(t, appconfig.ReasoningEffortXHigh, cfg.AIThemGenReasoningEffort)
				assert.Equal(t, 32768, cfg.AIThemGenMaxCompletionTokens)
				assert.Equal(t, appconfig.ReasoningEffortOff, cfg.AIPlugGenReasoningEffort)
				assert.Equal(t, 2048, cfg.AIPlugGenMaxCompletionTokens)
				assert.Equal(t, appconfig.ReasoningEffortMinimal, cfg.AIModGenReasoningEffort)
				assert.Equal(t, 1024, cfg.AIModGenMaxCompletionTokens)
			},
		},
		{
			name: "error - unknown theme reasoning effort fails closed",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				t.Setenv("AI_THEMGEN_REASONING_EFFORT", "turbo")
			},
			wantErr: true,
			errMsg:  "AI_THEMGEN_REASONING_EFFORT must be",
		},
		{
			name: "error - zero plugin output budget fails closed",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				t.Setenv("AI_PLUGGEN_MAX_COMPLETION_TOKENS", "0")
			},
			wantErr: true,
			errMsg:  "AI_PLUGGEN_MAX_COMPLETION_TOKENS must be positive",
		},
		{
			name: "error - negative module output budget fails closed",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				t.Setenv("AI_MODGEN_MAX_COMPLETION_TOKENS", "-5")
			},
			wantErr: true,
			errMsg:  "AI_MODGEN_MAX_COMPLETION_TOKENS must be positive",
		},
		{
			name: "success - none effort is preserved for the adapter to omit",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				t.Setenv("AI_THEMGEN_REASONING_EFFORT", "none")
			},
			wantErr: false,
			checkConfig: func(t *testing.T, cfg *appconfig.Config) {
				assert.Equal(t, appconfig.ReasoningEffortNone, cfg.EffectiveThemGenReasoningEffort())
			},
		},
		{
			name: "error - non-numeric theme output budget fails closed",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				t.Setenv("AI_THEMGEN_MAX_COMPLETION_TOKENS", "32k")
			},
			wantErr: true,
			errMsg:  "AI_THEMGEN_MAX_COMPLETION_TOKENS must be an integer",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setupEnv(t)
			cfg, err := appconfig.Load()

			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.errMsg)
				return
			}
			require.NoError(t, err)

			if tt.checkConfig != nil {
				tt.checkConfig(t, cfg)
			}
		})
	}
}

func clearAssistantEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"AI_ASSISTANT_API_KEY",
		"AI_ASSISTANT_BASE_URL",
		"AI_ASSISTANT_MODEL",
		"AI_ASSISTANT_REASONING_EFFORT",
		"AI_ASSISTANT_MAX_COMPLETION_TOKENS",
		"AI_TEXT_GENERATION_API_KEY",
		"AI_TEXT_GENERATION_BASE_URL",
		"AI_TEXT_GENERATION_MODEL",
		"ASSISTANT_ENABLED",
		"ASSISTANT_MAX_READ_ROUNDS",
		"ASSISTANT_MAX_CONTEXT_MESSAGES",
		"ASSISTANT_DAILY_TOKENS",
		"ASSISTANT_MAX_CONVERSATIONS_PER_USER",
		"ASSISTANT_SENDS_PER_MINUTE",
	} {
		_ = os.Unsetenv(key)
	}
}

func TestLoad_AssistantSettings(t *testing.T) {
	tests := []struct {
		name        string
		setupEnv    func(*testing.T)
		wantErr     bool
		errMsg      string
		checkConfig func(*testing.T, *appconfig.Config)
	}{
		{
			name: "success - defaults when nothing is configured",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				clearAssistantEnv(t)
			},
			wantErr: false,
			checkConfig: func(t *testing.T, cfg *appconfig.Config) {
				assert.Equal(t, 3, cfg.AssistantMaxReadRounds)
				assert.Equal(t, 30, cfg.AssistantMaxContextMessages)
				assert.Equal(t, 0, cfg.AssistantDailyTokens)
				assert.Equal(t, 20, cfg.AssistantMaxConversationsPerUser)
				assert.Equal(t, 10, cfg.AssistantSendsPerMinute)
				assert.Equal(t, 4096, cfg.EffectiveAssistantMaxCompletionTokens())
				assert.Equal(t, appconfig.ReasoningEffortLow, cfg.EffectiveAssistantReasoningEffort())
				assert.False(t, cfg.IsAssistantEnabled())
			},
		},
		{
			name: "success - configured limits and budget load",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				clearAssistantEnv(t)
				t.Setenv("ASSISTANT_MAX_READ_ROUNDS", "5")
				t.Setenv("ASSISTANT_MAX_CONTEXT_MESSAGES", "12")
				t.Setenv("ASSISTANT_DAILY_TOKENS", "100000")
				t.Setenv("ASSISTANT_MAX_CONVERSATIONS_PER_USER", "7")
				t.Setenv("ASSISTANT_SENDS_PER_MINUTE", "3")
				t.Setenv("AI_ASSISTANT_MAX_COMPLETION_TOKENS", "2048")
				t.Setenv("AI_ASSISTANT_REASONING_EFFORT", "HIGH")
			},
			wantErr: false,
			checkConfig: func(t *testing.T, cfg *appconfig.Config) {
				assert.Equal(t, 5, cfg.AssistantMaxReadRounds)
				assert.Equal(t, 12, cfg.AssistantMaxContextMessages)
				assert.Equal(t, 100000, cfg.AssistantDailyTokens)
				assert.Equal(t, 7, cfg.AssistantMaxConversationsPerUser)
				assert.Equal(t, 3, cfg.AssistantSendsPerMinute)
				assert.Equal(t, 2048, cfg.EffectiveAssistantMaxCompletionTokens())
				assert.Equal(t, appconfig.ReasoningEffortHigh, cfg.EffectiveAssistantReasoningEffort())
			},
		},
		{
			name: "success - assistant key enables with dedicated settings winning",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				clearAssistantEnv(t)
				t.Setenv("AI_ASSISTANT_API_KEY", "assistant-key")
				t.Setenv("AI_TEXT_GENERATION_API_KEY", "shared-key")
				t.Setenv("AI_ASSISTANT_BASE_URL", "https://assistant.example")
				t.Setenv("AI_TEXT_GENERATION_BASE_URL", "https://shared.example")
				t.Setenv("AI_ASSISTANT_MODEL", "assistant-model")
				t.Setenv("AI_TEXT_GENERATION_MODEL", "shared-model")
			},
			wantErr: false,
			checkConfig: func(t *testing.T, cfg *appconfig.Config) {
				assert.True(t, cfg.IsAssistantEnabled())
				assert.Equal(t, "https://assistant.example", cfg.EffectiveAssistantBaseURL())
				assert.Equal(t, "assistant-model", cfg.EffectiveAssistantModel())
			},
		},
		{
			name: "success - text generation key enables with shared fallback values",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				clearAssistantEnv(t)
				t.Setenv("AI_TEXT_GENERATION_API_KEY", "shared-key")
				t.Setenv("AI_TEXT_GENERATION_BASE_URL", "https://shared.example")
				t.Setenv("AI_TEXT_GENERATION_MODEL", "shared-model")
			},
			wantErr: false,
			checkConfig: func(t *testing.T, cfg *appconfig.Config) {
				assert.True(t, cfg.IsAssistantEnabled())
				assert.Equal(t, "https://shared.example", cfg.EffectiveAssistantBaseURL())
				assert.Equal(t, "shared-model", cfg.EffectiveAssistantModel())
			},
		},
		{
			name: "success - disabled gate hides the assistant despite a key",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				clearAssistantEnv(t)
				t.Setenv("AI_ASSISTANT_API_KEY", "assistant-key")
				t.Setenv("ASSISTANT_ENABLED", "false")
			},
			wantErr: false,
			checkConfig: func(t *testing.T, cfg *appconfig.Config) {
				assert.False(t, cfg.IsAssistantEnabled())
			},
		},
		{
			name: "error - zero max read rounds refused",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				clearAssistantEnv(t)
				t.Setenv("ASSISTANT_MAX_READ_ROUNDS", "0")
			},
			wantErr: true,
			errMsg:  "ASSISTANT_MAX_READ_ROUNDS must be at least 1",
		},
		{
			name: "error - zero max context messages refused",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				clearAssistantEnv(t)
				t.Setenv("ASSISTANT_MAX_CONTEXT_MESSAGES", "0")
			},
			wantErr: true,
			errMsg:  "ASSISTANT_MAX_CONTEXT_MESSAGES must be at least 1",
		},
		{
			name: "error - negative daily tokens refused",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				clearAssistantEnv(t)
				t.Setenv("ASSISTANT_DAILY_TOKENS", "-1")
			},
			wantErr: true,
			errMsg:  "ASSISTANT_DAILY_TOKENS must not be negative",
		},
		{
			name: "error - zero max conversations per user refused",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				clearAssistantEnv(t)
				t.Setenv("ASSISTANT_MAX_CONVERSATIONS_PER_USER", "0")
			},
			wantErr: true,
			errMsg:  "ASSISTANT_MAX_CONVERSATIONS_PER_USER must be at least 1",
		},
		{
			name: "error - zero sends per minute refused",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				clearAssistantEnv(t)
				t.Setenv("ASSISTANT_SENDS_PER_MINUTE", "0")
			},
			wantErr: true,
			errMsg:  "ASSISTANT_SENDS_PER_MINUTE must be at least 1",
		},
		{
			name: "error - non-numeric assistant output budget fails closed",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				clearAssistantEnv(t)
				t.Setenv("AI_ASSISTANT_MAX_COMPLETION_TOKENS", "32k")
			},
			wantErr: true,
			errMsg:  "AI_ASSISTANT_MAX_COMPLETION_TOKENS must be an integer",
		},
		{
			name: "error - zero assistant output budget fails closed",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				clearAssistantEnv(t)
				t.Setenv("AI_ASSISTANT_MAX_COMPLETION_TOKENS", "0")
			},
			wantErr: true,
			errMsg:  "AI_ASSISTANT_MAX_COMPLETION_TOKENS must be positive",
		},
		{
			name: "error - unknown assistant reasoning effort fails closed",
			setupEnv: func(t *testing.T) {
				t.Setenv("JWT_SECRET", "test-secret-key-that-is-at-least-32-characters-long")
				clearAssistantEnv(t)
				t.Setenv("AI_ASSISTANT_REASONING_EFFORT", "turbo")
			},
			wantErr: true,
			errMsg:  "AI_ASSISTANT_REASONING_EFFORT must be",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.setupEnv(t)
			cfg, err := appconfig.Load()

			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.errMsg)
				return
			}
			require.NoError(t, err)

			if tt.checkConfig != nil {
				tt.checkConfig(t, cfg)
			}
		})
	}
}

func TestAssistantEffectiveHelpers(t *testing.T) {
	tests := []struct {
		name        string
		cfg         appconfig.Config
		wantEnabled bool
		wantBaseURL string
		wantModel   string
		wantEffort  string
		wantTokens  int
	}{
		{
			name:        "success - nothing set falls back to defaults",
			cfg:         appconfig.Config{},
			wantEnabled: false,
			wantBaseURL: "",
			wantModel:   "gpt-5-mini",
			wantEffort:  appconfig.ReasoningEffortLow,
			wantTokens:  4096,
		},
		{
			name: "success - gate on with assistant key only enables",
			cfg: appconfig.Config{
				AssistantEnabled:  true,
				AIAssistantAPIKey: "assistant-key",
			},
			wantEnabled: true,
			wantBaseURL: "",
			wantModel:   "gpt-5-mini",
			wantEffort:  appconfig.ReasoningEffortLow,
			wantTokens:  4096,
		},
		{
			name: "success - gate on with text generation key only enables",
			cfg: appconfig.Config{
				AssistantEnabled:       true,
				AITextGenerationAPIKey: "shared-key",
			},
			wantEnabled: true,
			wantBaseURL: "",
			wantModel:   "gpt-5-mini",
			wantEffort:  appconfig.ReasoningEffortLow,
			wantTokens:  4096,
		},
		{
			name: "success - disabled gate wins over both keys",
			cfg: appconfig.Config{
				AssistantEnabled:       false,
				AIAssistantAPIKey:      "assistant-key",
				AITextGenerationAPIKey: "shared-key",
			},
			wantEnabled: false,
			wantBaseURL: "",
			wantModel:   "gpt-5-mini",
			wantEffort:  appconfig.ReasoningEffortLow,
			wantTokens:  4096,
		},
		{
			name: "success - dedicated values win and effort normalizes",
			cfg: appconfig.Config{
				AssistantEnabled:               true,
				AIAssistantAPIKey:              "assistant-key",
				AIAssistantBaseURL:             "https://assistant.example",
				AITextGenerationBaseURL:        "https://shared.example",
				AIAssistantModel:               "assistant-model",
				AITextGenerationModel:          "shared-model",
				AIAssistantReasoningEffort:     "HIGH",
				AIAssistantMaxCompletionTokens: 1234,
			},
			wantEnabled: true,
			wantBaseURL: "https://assistant.example",
			wantModel:   "assistant-model",
			wantEffort:  appconfig.ReasoningEffortHigh,
			wantTokens:  1234,
		},
		{
			name: "success - shared text generation values are the fallback",
			cfg: appconfig.Config{
				AssistantEnabled:        true,
				AITextGenerationAPIKey:  "shared-key",
				AITextGenerationBaseURL: "https://shared.example",
				AITextGenerationModel:   "shared-model",
			},
			wantEnabled: true,
			wantBaseURL: "https://shared.example",
			wantModel:   "shared-model",
			wantEffort:  appconfig.ReasoningEffortLow,
			wantTokens:  4096,
		},
		{
			name: "success - non-positive token budget falls back to the default",
			cfg: appconfig.Config{
				AssistantEnabled:               true,
				AIAssistantAPIKey:              "assistant-key",
				AIAssistantMaxCompletionTokens: -5,
			},
			wantEnabled: true,
			wantBaseURL: "",
			wantModel:   "gpt-5-mini",
			wantEffort:  appconfig.ReasoningEffortLow,
			wantTokens:  4096,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.wantEnabled, tt.cfg.IsAssistantEnabled())
			assert.Equal(t, tt.wantBaseURL, tt.cfg.EffectiveAssistantBaseURL())
			assert.Equal(t, tt.wantModel, tt.cfg.EffectiveAssistantModel())
			assert.Equal(t, tt.wantEffort, tt.cfg.EffectiveAssistantReasoningEffort())
			assert.Equal(t, tt.wantTokens, tt.cfg.EffectiveAssistantMaxCompletionTokens())
		})
	}
}
