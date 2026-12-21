package config

import (
	"encoding/base64"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
)

const (
	// SpeechToTextProviderMeta selects Meta Model API (Muse Voice
	// Transcribe) as the speech-to-text provider. Read via
	// AI_SPEECH_TO_TEXT_PROVIDER.
	SpeechToTextProviderMeta = "meta"

	// SpeechToTextProviderOpenAI selects an OpenAI-compatible audio
	// transcription endpoint (POST /v1/audio/transcriptions) as the
	// speech-to-text provider. Read via AI_SPEECH_TO_TEXT_PROVIDER.
	SpeechToTextProviderOpenAI = "openai"

	// ReasoningEffortOff omits the reasoning_effort request field for
	// providers and models that reject it.
	ReasoningEffortOff = "off"
	// ReasoningEffortNone is the OpenAI-authored no-reasoning value; the
	// generator adapters omit the field for it exactly like off.
	ReasoningEffortNone = "none"
	// ReasoningEffortMinimal asks a reasoning model for minimal reasoning.
	ReasoningEffortMinimal = "minimal"
	// ReasoningEffortLow asks a reasoning model for low reasoning; it is the
	// default for every AI generator.
	ReasoningEffortLow = "low"
	// ReasoningEffortMedium asks a reasoning model for medium reasoning.
	ReasoningEffortMedium = "medium"
	// ReasoningEffortHigh asks a reasoning model for high reasoning.
	ReasoningEffortHigh = "high"
	// ReasoningEffortXHigh asks a reasoning model for extra-high reasoning.
	ReasoningEffortXHigh = "xhigh"
	// ReasoningEffortMax asks a reasoning model for maximum reasoning.
	ReasoningEffortMax = "max"
	// DefaultGenerationReasoningEffort is the reasoning effort every AI
	// generator sends when its env var is unset.
	DefaultGenerationReasoningEffort = ReasoningEffortLow
	// DefaultGenerationMaxCompletionTokens is the first-attempt
	// max_completion_tokens every AI generator sends when its env var is
	// unset. A length-truncated empty completion retries once with twice
	// this budget.
	DefaultGenerationMaxCompletionTokens = 65536
)

// getEnv retrieves an environment variable or returns a default value
func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

// getEnvInt retrieves an environment variable as an integer or returns a default value
func getEnvInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		if intValue, err := strconv.Atoi(value); err == nil {
			return intValue
		}
	}
	return defaultValue
}

// getEnvDuration retrieves an environment variable as a duration (e.g. "2h", "30m")
// or returns a default value. Invalid values fall back to the default.
func getEnvDuration(key string, defaultValue time.Duration) time.Duration {
	if value := os.Getenv(key); value != "" {
		if d, err := time.ParseDuration(value); err == nil {
			return d
		}
	}
	return defaultValue
}

// getEnvBool retrieves an environment variable as a boolean or returns a default value
func getEnvBool(key string, defaultValue bool) bool {
	if value := os.Getenv(key); value != "" {
		if b, err := strconv.ParseBool(value); err == nil {
			return b
		}
	}
	return defaultValue
}

// normalizeGenerationReasoningEffort folds a reasoning-effort env value to
// its canonical form: an empty value selects the default.
func normalizeGenerationReasoningEffort(effort string) string {
	normalized := strings.ToLower(strings.TrimSpace(effort))
	if normalized == "" {
		return DefaultGenerationReasoningEffort
	}
	return normalized
}

// validateGenerationBudget checks one generator's reasoning effort and
// first-attempt output budget. effortEnv and tokensEnv name the env vars in
// the failure so operators can find the offending setting.
func validateGenerationBudget(effortEnv, effort, tokensEnv string, tokens int) error {
	switch normalizeGenerationReasoningEffort(effort) {
	case ReasoningEffortOff, ReasoningEffortNone, ReasoningEffortMinimal, ReasoningEffortLow,
		ReasoningEffortMedium, ReasoningEffortHigh, ReasoningEffortXHigh,
		ReasoningEffortMax:
	default:
		return fmt.Errorf(
			"%s must be %q, %q, %q, %q, %q, %q, %q, or %q, got %q",
			effortEnv,
			ReasoningEffortOff,
			ReasoningEffortNone,
			ReasoningEffortMinimal,
			ReasoningEffortLow,
			ReasoningEffortMedium,
			ReasoningEffortHigh,
			ReasoningEffortXHigh,
			ReasoningEffortMax,
			effort,
		)
	}
	if tokens <= 0 {
		return fmt.Errorf("%s must be positive, got %d", tokensEnv, tokens)
	}
	return nil
}

// assistantTokensEnv reads the assistant's per-call output budget,
// failing closed on a non-numeric value like the generators' budgets.
func assistantTokensEnv() (int, error) {
	raw := strings.TrimSpace(os.Getenv("AI_ASSISTANT_MAX_COMPLETION_TOKENS"))
	if raw == "" {
		return 4096, nil
	}
	tokens, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("AI_ASSISTANT_MAX_COMPLETION_TOKENS must be an integer, got %q", raw)
	}
	return tokens, nil
}

// generationTokensEnv reads one generator's first-attempt output budget,
// failing closed on a non-numeric value instead of silently falling back to
// the default the way getEnvInt does for other settings.
func generationTokensEnv(key string) (int, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return DefaultGenerationMaxCompletionTokens, nil
	}
	tokens, err := strconv.Atoi(raw)
	if err != nil {
		return 0, fmt.Errorf("%s must be an integer, got %q", key, raw)
	}
	return tokens, nil
}

// isValidOrigin checks if an origin string has a valid http/https scheme and a non-empty host
func isValidOrigin(origin string) bool {
	if strings.HasPrefix(origin, "https://") {
		return len(origin) > len("https://")
	}
	if strings.HasPrefix(origin, "http://") {
		return len(origin) > len("http://")
	}
	return false
}

// Config holds all application configuration
type Config struct {
	Host           string
	Port           int
	DBPath         string
	DBDriver       string
	DBDSN          string
	DBPoolMaxConns int

	// StorageDriver selects the file storage backend: "local" (default) or "s3".
	// The "s3" driver works against AWS S3 AND MinIO (both speak the S3 API).
	// Read via STORAGE_DRIVER.
	StorageDriver string

	// StorageS3Endpoint is the S3-compatible endpoint URL (e.g. "http://minio:9000").
	// Leave empty to use the default AWS endpoints. Read via STORAGE_S3_ENDPOINT.
	StorageS3Endpoint string

	// StorageS3Region is the AWS region or MinIO region (MinIO uses "us-east-1" by
	// default). Read via STORAGE_S3_REGION.
	StorageS3Region string

	// StorageS3Bucket is the bucket media and profile pictures are stored in.
	// Read via STORAGE_S3_BUCKET.
	StorageS3Bucket string

	// StorageS3AccessKeyID is the access key for the S3-compatible backend.
	// Read via STORAGE_S3_ACCESS_KEY_ID.
	StorageS3AccessKeyID string

	// StorageS3SecretAccessKey is the secret key for the S3-compatible backend.
	// Read via STORAGE_S3_SECRET_ACCESS_KEY.
	StorageS3SecretAccessKey string

	// StorageS3UsePathStyle forces path-style addressing ("bucket.example.com/key"
	// vs "example.com/bucket/key"). Required for most MinIO deployments.
	// Read via STORAGE_S3_USE_PATH_STYLE.
	StorageS3UsePathStyle bool

	// StorageS3PublicBaseURL is the base URL served to clients (the bucket's public
	// URL or a CDN/CloudFront distribution, e.g. "https://cdn.example.com").
	// GetURL returns this prefix + object key. Read via STORAGE_S3_PUBLIC_BASE_URL.
	StorageS3PublicBaseURL string

	JWTSecret string
	LogLevel  string
	// PIIMasterKey is the base64-encoded 32-byte master key for
	// application-level commerce PII encryption (orders and payments
	// customer fields). Read via PII_MASTER_KEY. Only the commerce
	// edition requires it — wireOrders/wirePayments fail closed when it
	// is missing or invalid — every other edition ignores it.
	PIIMasterKey       string
	SMTPHost           string
	SMTPPort           int
	SMTPUser           string
	SMTPPassword       string
	SMTPFrom           string
	ConfigDir          string
	ConfigFile         string
	CORSAllowedOrigins string
	SiteURL            string
	DevMode            bool
	AdminDevURL        string
	ThemeDir           string
	PostPerPage        int

	// ServerReadHeaderTimeout is the maximum duration to read request headers
	// (Slowloris protection). Read via SERVER_READ_HEADER_TIMEOUT.
	ServerReadHeaderTimeout time.Duration

	// ServerReadTimeout is the maximum duration to read the entire request
	// including the body. A zero value means no timeout — body size is capped
	// per-handler via MaxBytesReader / maxBodySizeMiddleware. Read via
	// SERVER_READ_TIMEOUT.
	ServerReadTimeout time.Duration

	// ServerWriteTimeout is the maximum duration to write the response after
	// the request headers have been read. A zero value means no timeout. Read
	// via SERVER_WRITE_TIMEOUT.
	ServerWriteTimeout time.Duration

	RateLimitEnabled         bool
	RateLimitAuthPerMinute   int
	RateLimitAPIPerMinute    int
	RateLimitPublicPerMinute int

	// AgentFailuresPerMinute is the per-IP budget of Bearer 401 responses
	// before the outcome-based limiter refuses further Bearer requests
	// with 429. Low enough to stop fake-key rotation, high enough to
	// never touch legitimate use. Read via
	// RATE_LIMIT_AGENT_FAILURES_PER_MINUTE.
	AgentFailuresPerMinute int

	// HSTSMaxAge is the Strict-Transport-Security max-age in seconds. It
	// defaults to one year when SITE_URL is https:// and to 0 (header
	// omitted) otherwise, so plain-HTTP local deployments keep working.
	// Read via HSTS_MAX_AGE_SECONDS; set it to 0 to disable the header
	// explicitly on an HTTPS origin.
	HSTSMaxAge int

	AIImageGenerationAPIKey      string
	AIImageGenerationBaseURL     string
	AIImageGenerationModel       string
	AIImageGenerationSize        string
	AIImageGenerationAspectRatio string

	AITextGenerationAPIKey  string
	AITextGenerationBaseURL string
	AITextGenerationModel   string

	// AIThemGenAPIKey enables the AI theme generator: a dedicated key for
	// theme CSS generation. Empty falls back to AITextGenerationAPIKey.
	// Read via AI_THEMGEN_API_KEY.
	AIThemGenAPIKey string
	// AIThemGenBaseURL is the OpenAI-compatible base URL for theme
	// generation. Empty falls back to AITextGenerationBaseURL.
	// Read via AI_THEMGEN_BASE_URL.
	AIThemGenBaseURL string
	// AIThemGenModel is the chat model for theme generation. Empty falls
	// back to AITextGenerationModel, then to gpt-5-mini.
	// Read via AI_THEMGEN_MODEL.
	AIThemGenModel string
	// AIThemGenReasoningEffort is the reasoning_effort sent with theme
	// generation chat completions. Read via AI_THEMGEN_REASONING_EFFORT.
	AIThemGenReasoningEffort string
	// AIThemGenMaxCompletionTokens is the first-attempt
	// max_completion_tokens for theme generation. Read via
	// AI_THEMGEN_MAX_COMPLETION_TOKENS.
	AIThemGenMaxCompletionTokens int

	// AIPlugGenAPIKey enables the AI plugin generator: a dedicated key for
	// plugin project generation. Empty falls back to AITextGenerationAPIKey.
	// Read via AI_PLUGGEN_API_KEY.
	AIPlugGenAPIKey string
	// AIPlugGenBaseURL is the OpenAI-compatible base URL for plugin
	// generation. Empty falls back to AITextGenerationBaseURL.
	// Read via AI_PLUGGEN_BASE_URL.
	AIPlugGenBaseURL string
	// AIPlugGenModel is the chat model for plugin generation. Empty falls
	// back to AITextGenerationModel, then to gpt-5-mini.
	// Read via AI_PLUGGEN_MODEL.
	AIPlugGenModel string
	// AIPlugGenReasoningEffort is the reasoning_effort sent with plugin
	// generation chat completions. Read via AI_PLUGGEN_REASONING_EFFORT.
	AIPlugGenReasoningEffort string
	// AIPlugGenMaxCompletionTokens is the first-attempt
	// max_completion_tokens for plugin generation. Read via
	// AI_PLUGGEN_MAX_COMPLETION_TOKENS.
	AIPlugGenMaxCompletionTokens int

	// AIModGenAPIKey enables the AI module generator: a dedicated key for
	// module project generation. Empty falls back to AITextGenerationAPIKey.
	// Read via AI_MODGEN_API_KEY.
	AIModGenAPIKey string
	// AIModGenBaseURL is the OpenAI-compatible base URL for module
	// generation. Empty falls back to AITextGenerationBaseURL.
	// Read via AI_MODGEN_BASE_URL.
	AIModGenBaseURL string
	// AIModGenModel is the chat model for module generation. Empty falls
	// back to AITextGenerationModel, then to gpt-5-mini.
	// Read via AI_MODGEN_MODEL.
	AIModGenModel string
	// AIModGenReasoningEffort is the reasoning_effort sent with module
	// generation chat completions. Read via AI_MODGEN_REASONING_EFFORT.
	AIModGenReasoningEffort string
	// AIModGenMaxCompletionTokens is the first-attempt
	// max_completion_tokens for module generation. Read via
	// AI_MODGEN_MAX_COMPLETION_TOKENS.
	AIModGenMaxCompletionTokens int

	// AIAssistantAPIKey enables the site assistant: a dedicated key for
	// assistant chat completions. Empty falls back to
	// AITextGenerationAPIKey. Read via AI_ASSISTANT_API_KEY.
	AIAssistantAPIKey string
	// AIAssistantBaseURL is the OpenAI-compatible base URL for the
	// assistant. Empty falls back to AITextGenerationBaseURL.
	// Read via AI_ASSISTANT_BASE_URL.
	AIAssistantBaseURL string
	// AIAssistantModel is the chat model for the assistant. Empty falls
	// back to AITextGenerationModel, then to gpt-5-mini.
	// Read via AI_ASSISTANT_MODEL.
	AIAssistantModel string
	// AIAssistantReasoningEffort is the reasoning_effort sent with
	// assistant chat completions. Read via
	// AI_ASSISTANT_REASONING_EFFORT.
	AIAssistantReasoningEffort string
	// AIAssistantMaxCompletionTokens is the per-call output budget for
	// assistant chat completions. Read via
	// AI_ASSISTANT_MAX_COMPLETION_TOKENS.
	AIAssistantMaxCompletionTokens int
	// AssistantEnabled gates the whole assistant surface. Read via
	// ASSISTANT_ENABLED (default on when a key resolves).
	AssistantEnabled bool
	// AssistantMaxReadRounds bounds read-tool rounds per turn.
	// Read via ASSISTANT_MAX_READ_ROUNDS.
	AssistantMaxReadRounds int
	// AssistantMaxContextMessages bounds history sent to the model.
	// Read via ASSISTANT_MAX_CONTEXT_MESSAGES.
	AssistantMaxContextMessages int
	// AssistantDailyTokens is the site-wide daily token cap. 0 is
	// unlimited. Read via ASSISTANT_DAILY_TOKENS.
	AssistantDailyTokens int
	// AssistantMaxConversationsPerUser caps a user's active
	// conversations; creating past it archives the oldest.
	// Read via ASSISTANT_MAX_CONVERSATIONS_PER_USER.
	AssistantMaxConversationsPerUser int
	// AssistantSendsPerMinute bounds messages one user may send a
	// minute. Read via ASSISTANT_SENDS_PER_MINUTE.
	AssistantSendsPerMinute int

	// PluginBuildEnabled gates server-side plugin builds: compiling a
	// generated project with TinyGo and installing the .wasm into plugins/.
	// Explicit opt-in — a host never shells out to a compiler by accident.
	// Read via PLUGIN_BUILD_ENABLED.
	PluginBuildEnabled bool
	// TinyGoPath names the TinyGo binary used for server-side plugin builds.
	// Read via TINYGO_PATH.
	TinyGoPath string
	// PluginBuildTimeout caps one server-side plugin build end to end.
	// Read via PLUGIN_BUILD_TIMEOUT.
	PluginBuildTimeout time.Duration

	// ModuleApplyEnabled gates checkout applies: staging a generated module
	// into the server's source checkout and verifying it. Explicit opt-in —
	// a host never edits its own source tree by accident.
	// Read via MODULE_APPLY_ENABLED.
	ModuleApplyEnabled bool
	// ModuleApplyRoot is the source checkout applies target. Empty means the
	// server working directory.
	// Read via MODULE_APPLY_ROOT.
	ModuleApplyRoot string
	// GoPath names the Go toolchain used for apply verification (module
	// tests and the custom-binary build).
	// Read via GO_PATH.
	GoPath string
	// ModuleApplyTimeout caps one apply verification end to end: module
	// tests in both workspaces plus the custom-binary build share it.
	// Read via MODULE_APPLY_TIMEOUT.
	ModuleApplyTimeout time.Duration

	// ThemesDir is the filesystem root for installed (generated or manual)
	// themes: one directory per theme. Read via THEMES_DIR.
	ThemesDir string

	// AISamAPIKey enables the privacy redaction pass: when set, every
	// media and profile-picture upload is scanned with SAM 3.1 and
	// sensitive regions are blurred before anything is stored. Empty
	// keeps the legacy pipeline byte-identical. Read via AI_SAM_API_KEY.
	AISamAPIKey string
	// AISamModel is the SAM model name sent to the Model API.
	// Read via AI_SAM_MODEL.
	AISamModel string
	// AISamConcepts is the comma-separated scan vocabulary, e.g.
	// "face,license plate,nudity" (plain noun phrases — the Model API
	// matches concrete nouns best). Read via AI_SAM_CONCEPTS.
	AISamConcepts string

	AISpeechToTextAPIKey   string
	AISpeechToTextBaseURL  string
	AISpeechToTextModel    string
	AISpeechToTextProvider string

	APIKeyPepper string

	// ImportMaxSizeMB is the ceiling (in megabytes) for any importer upload
	// (WordPress WXR now; future importers reuse the same cap). Read via
	// IMPORT_MAX_SIZE_MB. Use ImportMaxSize() for the byte value.
	ImportMaxSizeMB int

	// WordPressImportTimeout is the maximum duration a WordPress import job may
	// run after the HTTP response has been sent (the job runs in a background
	// goroutine). Read via WORDPRESS_IMPORT_TIMEOUT.
	WordPressImportTimeout time.Duration

	// HugoImportTimeout is the maximum duration a Hugo import job may run after
	// the HTTP response has been sent (the job runs in a background goroutine).
	// Read via HUGO_IMPORT_TIMEOUT.
	HugoImportTimeout time.Duration
}

// ImportMaxSize returns the importer upload ceiling in bytes.
func (c *Config) ImportMaxSize() int64 {
	return int64(c.ImportMaxSizeMB) << 20
}

// IsImageGenerationEnabled returns true if the AI image generation API key is configured
func (c *Config) IsImageGenerationEnabled() bool {
	return c.AIImageGenerationAPIKey != ""
}

// IsTextGenerationEnabled returns true if the AI text generation API key is configured
func (c *Config) IsTextGenerationEnabled() bool {
	return c.AITextGenerationAPIKey != ""
}

// IsThemeGenerationEnabled returns true when the theme generator can run:
// a dedicated AI_THEMGEN_API_KEY or the shared text-generation key.
func (c *Config) IsThemeGenerationEnabled() bool {
	return c.AIThemGenAPIKey != "" || c.AITextGenerationAPIKey != ""
}

// EffectiveThemGenBaseURL resolves the theme generation base URL: the
// dedicated value when set, otherwise the shared text-generation URL.
func (c *Config) EffectiveThemGenBaseURL() string {
	if c.AIThemGenBaseURL != "" {
		return c.AIThemGenBaseURL
	}
	return c.AITextGenerationBaseURL
}

// EffectiveThemGenModel resolves the theme generation model: the dedicated
// value when set, otherwise the shared text-generation model, then gpt-5-mini.
func (c *Config) EffectiveThemGenModel() string {
	if c.AIThemGenModel != "" {
		return c.AIThemGenModel
	}
	if c.AITextGenerationModel != "" {
		return c.AITextGenerationModel
	}
	return "gpt-5-mini"
}

// EffectiveThemGenReasoningEffort resolves the theme generation
// reasoning_effort, defaulting to low.
func (c *Config) EffectiveThemGenReasoningEffort() string {
	return normalizeGenerationReasoningEffort(c.AIThemGenReasoningEffort)
}

// EffectiveThemGenMaxCompletionTokens resolves the theme generation
// first-attempt output budget, defaulting to 65536.
func (c *Config) EffectiveThemGenMaxCompletionTokens() int {
	if c.AIThemGenMaxCompletionTokens <= 0 {
		return DefaultGenerationMaxCompletionTokens
	}
	return c.AIThemGenMaxCompletionTokens
}

// IsPluginGenerationEnabled returns true when the plugin generator can run:
// a dedicated AI_PLUGGEN_API_KEY or the shared text-generation key.
func (c *Config) IsPluginGenerationEnabled() bool {
	return c.AIPlugGenAPIKey != "" || c.AITextGenerationAPIKey != ""
}

// EffectivePlugGenBaseURL resolves the plugin generation base URL: the
// dedicated value when set, otherwise the shared text-generation URL.
func (c *Config) EffectivePlugGenBaseURL() string {
	if c.AIPlugGenBaseURL != "" {
		return c.AIPlugGenBaseURL
	}
	return c.AITextGenerationBaseURL
}

// EffectivePlugGenModel resolves the plugin generation model: the dedicated
// value when set, otherwise the shared text-generation model, then gpt-5-mini.
func (c *Config) EffectivePlugGenModel() string {
	if c.AIPlugGenModel != "" {
		return c.AIPlugGenModel
	}
	if c.AITextGenerationModel != "" {
		return c.AITextGenerationModel
	}
	return "gpt-5-mini"
}

// EffectivePlugGenReasoningEffort resolves the plugin generation
// reasoning_effort, defaulting to low.
func (c *Config) EffectivePlugGenReasoningEffort() string {
	return normalizeGenerationReasoningEffort(c.AIPlugGenReasoningEffort)
}

// EffectivePlugGenMaxCompletionTokens resolves the plugin generation
// first-attempt output budget, defaulting to 65536.
func (c *Config) EffectivePlugGenMaxCompletionTokens() int {
	if c.AIPlugGenMaxCompletionTokens <= 0 {
		return DefaultGenerationMaxCompletionTokens
	}
	return c.AIPlugGenMaxCompletionTokens
}

// IsModuleGenerationEnabled returns true when the module generator can run:
// a dedicated AI_MODGEN_API_KEY or the shared text-generation key.
func (c *Config) IsModuleGenerationEnabled() bool {
	return c.AIModGenAPIKey != "" || c.AITextGenerationAPIKey != ""
}

// IsModuleApplyEnabled returns true when checkout applies are explicitly
// opted in. The edition additionally requires a source checkout and a Go
// toolchain before the feature reports ready on /api/health.
func (c *Config) IsModuleApplyEnabled() bool {
	return c.ModuleApplyEnabled
}

// EffectiveModGenBaseURL resolves the module generation base URL: the
// dedicated value when set, otherwise the shared text-generation URL.
func (c *Config) EffectiveModGenBaseURL() string {
	if c.AIModGenBaseURL != "" {
		return c.AIModGenBaseURL
	}
	return c.AITextGenerationBaseURL
}

// EffectiveModGenModel resolves the module generation model: the dedicated
// value when set, otherwise the shared text-generation model, then gpt-5-mini.
func (c *Config) EffectiveModGenModel() string {
	if c.AIModGenModel != "" {
		return c.AIModGenModel
	}
	if c.AITextGenerationModel != "" {
		return c.AITextGenerationModel
	}
	return "gpt-5-mini"
}

// EffectiveModGenReasoningEffort resolves the module generation
// reasoning_effort, defaulting to low.
func (c *Config) EffectiveModGenReasoningEffort() string {
	return normalizeGenerationReasoningEffort(c.AIModGenReasoningEffort)
}

// EffectiveModGenMaxCompletionTokens resolves the module generation
// first-attempt output budget, defaulting to 65536.
func (c *Config) EffectiveModGenMaxCompletionTokens() int {
	if c.AIModGenMaxCompletionTokens <= 0 {
		return DefaultGenerationMaxCompletionTokens
	}
	return c.AIModGenMaxCompletionTokens
}

// IsAssistantEnabled returns true when the assistant surface is on: the
// ASSISTANT_ENABLED gate is open and a chat key resolves (a dedicated
// AI_ASSISTANT_API_KEY or the shared text-generation key).
func (c *Config) IsAssistantEnabled() bool {
	return c.AssistantEnabled && (c.AIAssistantAPIKey != "" || c.AITextGenerationAPIKey != "")
}

// EffectiveAssistantBaseURL resolves the assistant base URL: the
// dedicated value when set, otherwise the shared text-generation URL.
func (c *Config) EffectiveAssistantBaseURL() string {
	if c.AIAssistantBaseURL != "" {
		return c.AIAssistantBaseURL
	}
	return c.AITextGenerationBaseURL
}

// EffectiveAssistantModel resolves the assistant chat model: the
// dedicated value when set, otherwise the shared text-generation model,
// then gpt-5-mini.
func (c *Config) EffectiveAssistantModel() string {
	if c.AIAssistantModel != "" {
		return c.AIAssistantModel
	}
	if c.AITextGenerationModel != "" {
		return c.AITextGenerationModel
	}
	return "gpt-5-mini"
}

// EffectiveAssistantReasoningEffort resolves the assistant
// reasoning_effort, defaulting to low.
func (c *Config) EffectiveAssistantReasoningEffort() string {
	return normalizeGenerationReasoningEffort(c.AIAssistantReasoningEffort)
}

// EffectiveAssistantMaxCompletionTokens resolves the assistant per-call
// output budget, defaulting to 4096.
func (c *Config) EffectiveAssistantMaxCompletionTokens() int {
	if c.AIAssistantMaxCompletionTokens <= 0 {
		return 4096
	}
	return c.AIAssistantMaxCompletionTokens
}

// IsSamEnabled returns true when the SAM API key is configured. The privacy
// redaction pass runs only then; otherwise uploads use the legacy pipeline.
// A whitespace-only key counts as unset so a pasted blank cannot brick
// every upload fail-closed.
func (c *Config) IsSamEnabled() bool {
	return strings.TrimSpace(c.AISamAPIKey) != ""
}

// IsSpeechToTextEnabled returns true if the speech-to-text API key is
// configured. The provider value itself is validated at Load, so presence of
// the key is the only runtime gate. Voice dictation additionally requires
// text generation (the transcription is enhanced into TipTap content), which
// callers compose as IsSpeechToTextEnabled() && IsTextGenerationEnabled().
func (c *Config) IsSpeechToTextEnabled() bool {
	return c.AISpeechToTextAPIKey != ""
}

// ParseCORSOrigins parses the comma-separated CORS origins string into a slice
// It handles whitespace trimming and validates that each origin has a valid http/https scheme
func (c *Config) ParseCORSOrigins() []string {
	if c.CORSAllowedOrigins == "" {
		return []string{}
	}

	origins := strings.Split(c.CORSAllowedOrigins, ",")
	result := make([]string, 0, len(origins))

	for _, origin := range origins {
		trimmed := strings.TrimSpace(origin)
		if trimmed != "" && isValidOrigin(trimmed) {
			result = append(result, trimmed)
		}
	}

	return result
}

// ParsePIIMasterKey decodes the PII_MASTER_KEY value into the 32-byte
// master key the commerce PII cipher needs: standard-base64 of exactly 32
// random bytes (generate with `openssl rand -base64 32`). A missing value
// or anything that is not 32 bytes fails closed — the commerce edition
// aborts startup instead of serving customer PII in plaintext.
func ParsePIIMasterKey(raw string) ([]byte, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, fmt.Errorf("PII_MASTER_KEY is required for the commerce edition")
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
	if err != nil {
		return nil, fmt.Errorf("PII_MASTER_KEY must be base64-encoded: %w", err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("PII_MASTER_KEY must decode to 32 bytes, got %d", len(key))
	}
	return key, nil
}

// Load loads configuration from environment variables
// It tries to load .env file first, then reads from actual environment
func Load() (*Config, error) {
	// Try to load .env file (ignore error if file doesn't exist)
	_ = godotenv.Load()

	// HSTS follows the public origin: an https SITE_URL opts in at one year,
	// a plain-http origin leaves it off. HSTS_MAX_AGE_SECONDS overrides both.
	siteURL := getEnv("SITE_URL", "http://localhost:8080")
	defaultHSTSMaxAge := 0
	if strings.HasPrefix(strings.ToLower(siteURL), "https://") {
		defaultHSTSMaxAge = 31536000
	}

	// The Bearer auth-failure budget never drops below 1: values below 1
	// fall back to the default instead of disabling the limiter (only
	// RATE_LIMIT_ENABLED=false disables it).
	agentFailuresPerMinute := getEnvInt("RATE_LIMIT_AGENT_FAILURES_PER_MINUTE", 15)
	if agentFailuresPerMinute < 1 {
		agentFailuresPerMinute = 15
	}

	// The generators' output budgets fail closed on non-numeric values: a
	// typo like "32k" must not silently widen the budget to the default.
	themeGenerationTokens, err := generationTokensEnv("AI_THEMGEN_MAX_COMPLETION_TOKENS")
	if err != nil {
		return nil, err
	}
	pluginGenerationTokens, err := generationTokensEnv("AI_PLUGGEN_MAX_COMPLETION_TOKENS")
	if err != nil {
		return nil, err
	}
	moduleGenerationTokens, err := generationTokensEnv("AI_MODGEN_MAX_COMPLETION_TOKENS")
	if err != nil {
		return nil, err
	}
	assistantGenerationTokens, err := assistantTokensEnv()
	if err != nil {
		return nil, err
	}

	cfg := &Config{
		Host:                     getEnv("HOST", "0.0.0.0"),
		Port:                     getEnvInt("PORT", 8080),
		DBPath:                   getEnv("DB_PATH", "data/lesstruct.db"),
		DBDriver:                 getEnv("DB_DRIVER", "sqlite"),
		DBDSN:                    getEnv("DB_DSN", ""),
		DBPoolMaxConns:           getEnvInt("DB_POOL_MAX_CONNS", 20),
		StorageDriver:            getEnv("STORAGE_DRIVER", "local"),
		StorageS3Endpoint:        getEnv("STORAGE_S3_ENDPOINT", ""),
		StorageS3Region:          getEnv("STORAGE_S3_REGION", "us-east-1"),
		StorageS3Bucket:          getEnv("STORAGE_S3_BUCKET", ""),
		StorageS3AccessKeyID:     getEnv("STORAGE_S3_ACCESS_KEY_ID", ""),
		StorageS3SecretAccessKey: getEnv("STORAGE_S3_SECRET_ACCESS_KEY", ""),
		StorageS3UsePathStyle:    getEnvBool("STORAGE_S3_USE_PATH_STYLE", false),
		StorageS3PublicBaseURL:   getEnv("STORAGE_S3_PUBLIC_BASE_URL", ""),
		JWTSecret:                getEnv("JWT_SECRET", ""),
		LogLevel:                 getEnv("LOG_LEVEL", "info"),
		PIIMasterKey:             getEnv("PII_MASTER_KEY", ""),
		SMTPHost:                 getEnv("SMTP_HOST", ""),
		SMTPPort:                 getEnvInt("SMTP_PORT", 587),
		SMTPUser:                 getEnv("SMTP_USER", ""),
		SMTPPassword:             getEnv("SMTP_PASSWORD", ""),
		SMTPFrom:                 getEnv("SMTP_FROM", ""),
		ConfigDir:                getEnv("CONFIG_DIR", "."),
		ConfigFile:               getEnv("CONFIG_FILE", "config.toml"),
		CORSAllowedOrigins:       getEnv("CORS_ALLOWED_ORIGINS", "http://localhost:5173"),
		SiteURL:                  siteURL,
		DevMode:                  getEnvBool("DEV_MODE", false),
		AdminDevURL:              getEnv("ADMIN_DEV_URL", "http://localhost:5173"),
		ThemeDir:                 getEnv("THEME_DIR", ""),
		PostPerPage:              getEnvInt("POSTS_PER_PAGE", 50),

		// ServerReadHeaderTimeout defaults to 15s for Slowloris protection.
		ServerReadHeaderTimeout: getEnvDuration("SERVER_READ_HEADER_TIMEOUT", 15*time.Second),
		// ReadTimeout defaults to zero (off) so large import uploads are not
		// capped by a global timeout — per-handler MaxBytesReader limits body
		// size, and ReadHeaderTimeout provides Slowloris protection.
		ServerReadTimeout: getEnvDuration("SERVER_READ_TIMEOUT", 0),
		// WriteTimeout defaults to zero (off). Per-handler context deadlines
		// (e.g. WORDPRESS_IMPORT_TIMEOUT) bound long-running operations.
		ServerWriteTimeout: getEnvDuration("SERVER_WRITE_TIMEOUT", 0),

		RateLimitEnabled:         getEnvBool("RATE_LIMIT_ENABLED", true),
		RateLimitAuthPerMinute:   getEnvInt("RATE_LIMIT_AUTH_PER_MINUTE", 5),
		RateLimitAPIPerMinute:    getEnvInt("RATE_LIMIT_API_PER_MINUTE", 100),
		RateLimitPublicPerMinute: getEnvInt("RATE_LIMIT_PUBLIC_PER_MINUTE", 60),
		AgentFailuresPerMinute:   agentFailuresPerMinute,
		HSTSMaxAge:               getEnvInt("HSTS_MAX_AGE_SECONDS", defaultHSTSMaxAge),

		AIImageGenerationAPIKey:      getEnv("AI_IMAGE_GENERATION_API_KEY", ""),
		AIImageGenerationBaseURL:     getEnv("AI_IMAGE_GENERATION_BASE_URL", ""),
		AIImageGenerationModel:       getEnv("AI_IMAGE_GENERATION_MODEL", "gemini-3.1-flash-lite-image"),
		AIImageGenerationSize:        getEnv("AI_IMAGE_GENERATION_SIZE", ""),
		AIImageGenerationAspectRatio: getEnv("AI_IMAGE_GENERATION_ASPECT_RATIO", ""),

		AITextGenerationAPIKey:  getEnv("AI_TEXT_GENERATION_API_KEY", ""),
		AITextGenerationBaseURL: getEnv("AI_TEXT_GENERATION_BASE_URL", ""),
		AITextGenerationModel:   getEnv("AI_TEXT_GENERATION_MODEL", "gpt-5-mini"),

		AIThemGenAPIKey:  getEnv("AI_THEMGEN_API_KEY", ""),
		AIThemGenBaseURL: getEnv("AI_THEMGEN_BASE_URL", ""),
		AIThemGenModel:   getEnv("AI_THEMGEN_MODEL", ""),
		AIThemGenReasoningEffort: normalizeGenerationReasoningEffort(
			getEnv("AI_THEMGEN_REASONING_EFFORT", DefaultGenerationReasoningEffort),
		),
		AIThemGenMaxCompletionTokens: themeGenerationTokens,
		ThemesDir:                    getEnv("THEMES_DIR", "themes"),

		AIPlugGenAPIKey:  getEnv("AI_PLUGGEN_API_KEY", ""),
		AIPlugGenBaseURL: getEnv("AI_PLUGGEN_BASE_URL", ""),
		AIPlugGenModel:   getEnv("AI_PLUGGEN_MODEL", ""),
		AIPlugGenReasoningEffort: normalizeGenerationReasoningEffort(
			getEnv("AI_PLUGGEN_REASONING_EFFORT", DefaultGenerationReasoningEffort),
		),
		AIPlugGenMaxCompletionTokens: pluginGenerationTokens,
		AIModGenAPIKey:               getEnv("AI_MODGEN_API_KEY", ""),
		AIModGenBaseURL:              getEnv("AI_MODGEN_BASE_URL", ""),
		AIModGenModel:                getEnv("AI_MODGEN_MODEL", ""),
		AIModGenReasoningEffort: normalizeGenerationReasoningEffort(
			getEnv("AI_MODGEN_REASONING_EFFORT", DefaultGenerationReasoningEffort),
		),
		AIModGenMaxCompletionTokens: moduleGenerationTokens,

		AIAssistantAPIKey:  getEnv("AI_ASSISTANT_API_KEY", ""),
		AIAssistantBaseURL: getEnv("AI_ASSISTANT_BASE_URL", ""),
		AIAssistantModel:   getEnv("AI_ASSISTANT_MODEL", ""),
		AIAssistantReasoningEffort: normalizeGenerationReasoningEffort(
			getEnv("AI_ASSISTANT_REASONING_EFFORT", DefaultGenerationReasoningEffort),
		),
		AIAssistantMaxCompletionTokens:   assistantGenerationTokens,
		AssistantEnabled:                 getEnvBool("ASSISTANT_ENABLED", true),
		AssistantMaxReadRounds:           getEnvInt("ASSISTANT_MAX_READ_ROUNDS", 3),
		AssistantMaxContextMessages:      getEnvInt("ASSISTANT_MAX_CONTEXT_MESSAGES", 30),
		AssistantDailyTokens:             getEnvInt("ASSISTANT_DAILY_TOKENS", 0),
		AssistantMaxConversationsPerUser: getEnvInt("ASSISTANT_MAX_CONVERSATIONS_PER_USER", 20),
		AssistantSendsPerMinute:          getEnvInt("ASSISTANT_SENDS_PER_MINUTE", 10),

		PluginBuildEnabled: getEnvBool("PLUGIN_BUILD_ENABLED", false),
		TinyGoPath:         getEnv("TINYGO_PATH", "tinygo"),
		PluginBuildTimeout: getEnvDuration("PLUGIN_BUILD_TIMEOUT", 5*time.Minute),
		ModuleApplyEnabled: getEnvBool("MODULE_APPLY_ENABLED", false),
		ModuleApplyRoot:    getEnv("MODULE_APPLY_ROOT", ""),
		GoPath:             getEnv("GO_PATH", "go"),
		ModuleApplyTimeout: getEnvDuration("MODULE_APPLY_TIMEOUT", 10*time.Minute),

		AISamAPIKey:   getEnv("AI_SAM_API_KEY", ""),
		AISamModel:    getEnv("AI_SAM_MODEL", "sam-3.1"),
		AISamConcepts: getEnv("AI_SAM_CONCEPTS", "face,license plate,nudity"),

		AISpeechToTextAPIKey:   getEnv("AI_SPEECH_TO_TEXT_API_KEY", ""),
		AISpeechToTextBaseURL:  getEnv("AI_SPEECH_TO_TEXT_BASE_URL", "https://api.meta.ai"),
		AISpeechToTextModel:    getEnv("AI_SPEECH_TO_TEXT_MODEL", "muse-voice-transcribe-1.0"),
		AISpeechToTextProvider: strings.ToLower(strings.TrimSpace(getEnv("AI_SPEECH_TO_TEXT_PROVIDER", SpeechToTextProviderMeta))),

		APIKeyPepper: getEnv("API_KEY_PEPPER", ""),

		ImportMaxSizeMB:        getEnvInt("IMPORT_MAX_SIZE_MB", 100),
		WordPressImportTimeout: getEnvDuration("WORDPRESS_IMPORT_TIMEOUT", 2*time.Hour),
		HugoImportTimeout:      getEnvDuration("HUGO_IMPORT_TIMEOUT", 10*time.Minute),
	}

	// Validate JWT secret
	if cfg.JWTSecret == "" {
		return nil, fmt.Errorf("JWT_SECRET is required")
	}
	if len(cfg.JWTSecret) < 32 {
		return nil, fmt.Errorf("JWT_SECRET must be at least 32 characters long for security")
	}

	// Validate database driver
	switch cfg.DBDriver {
	case "sqlite":
		// sqlite is the default — no additional validation needed
	case "postgres":
		if cfg.DBDSN == "" {
			return nil, fmt.Errorf("DB_DSN is required when DB_DRIVER=postgres")
		}
		if cfg.DBPoolMaxConns < 1 {
			return nil, fmt.Errorf("DB_POOL_MAX_CONNS must be at least 1, got %d", cfg.DBPoolMaxConns)
		}
	case "mysql":
		if cfg.DBDSN == "" {
			return nil, fmt.Errorf("DB_DSN is required when DB_DRIVER=mysql")
		}
		if !strings.Contains(cfg.DBDSN, "parseTime=true") {
			return nil, fmt.Errorf("DB_DSN must contain parseTime=true for MySQL driver")
		}
		if !strings.Contains(cfg.DBDSN, "multiStatements=true") {
			return nil, fmt.Errorf("DB_DSN must contain multiStatements=true for MySQL driver")
		}
		if cfg.DBPoolMaxConns < 1 {
			return nil, fmt.Errorf("DB_POOL_MAX_CONNS must be at least 1, got %d", cfg.DBPoolMaxConns)
		}
	default:
		return nil, fmt.Errorf("unsupported DB_DRIVER %q: must be 'sqlite', 'postgres', or 'mysql'", cfg.DBDriver)
	}

	// Validate storage driver
	switch cfg.StorageDriver {
	case "local":
		// local is the default — no additional validation needed
	case "s3":
		if cfg.StorageS3Region == "" {
			return nil, fmt.Errorf("STORAGE_S3_REGION is required when STORAGE_DRIVER=s3")
		}
		if cfg.StorageS3Bucket == "" {
			return nil, fmt.Errorf("STORAGE_S3_BUCKET is required when STORAGE_DRIVER=s3")
		}
		if cfg.StorageS3AccessKeyID == "" {
			return nil, fmt.Errorf("STORAGE_S3_ACCESS_KEY_ID is required when STORAGE_DRIVER=s3")
		}
		if cfg.StorageS3SecretAccessKey == "" {
			return nil, fmt.Errorf("STORAGE_S3_SECRET_ACCESS_KEY is required when STORAGE_DRIVER=s3")
		}
		if cfg.StorageS3PublicBaseURL == "" {
			return nil, fmt.Errorf("STORAGE_S3_PUBLIC_BASE_URL is required when STORAGE_DRIVER=s3")
		}
	default:
		return nil, fmt.Errorf("unsupported STORAGE_DRIVER %q: must be 'local' or 's3'", cfg.StorageDriver)
	}

	// Validate port range
	if cfg.Port < 1 || cfg.Port > 65535 {
		return nil, fmt.Errorf("PORT must be between 1 and 65535, got %d", cfg.Port)
	}

	// Validate public listing page size (0 falls back to the handler default at
	// render time, but a negative or huge value is rejected up front).
	if cfg.PostPerPage < 0 {
		return nil, fmt.Errorf("POSTS_PER_PAGE must be between 0 (use default) and 100, got %d", cfg.PostPerPage)
	}
	if cfg.PostPerPage > 100 {
		return nil, fmt.Errorf("POSTS_PER_PAGE must be between 0 (use default) and 100, got %d", cfg.PostPerPage)
	}

	// Validate import max size
	if cfg.ImportMaxSizeMB < 1 {
		return nil, fmt.Errorf("IMPORT_MAX_SIZE_MB must be at least 1, got %d", cfg.ImportMaxSizeMB)
	}

	if cfg.WordPressImportTimeout <= 0 {
		return nil, fmt.Errorf("WORDPRESS_IMPORT_TIMEOUT must be positive, got %v", cfg.WordPressImportTimeout)
	}

	if cfg.HugoImportTimeout <= 0 {
		return nil, fmt.Errorf("HUGO_IMPORT_TIMEOUT must be positive, got %v", cfg.HugoImportTimeout)
	}

	// Validate the AI generators' reasoning efforts and output budgets.
	if err := validateGenerationBudget(
		"AI_THEMGEN_REASONING_EFFORT",
		cfg.AIThemGenReasoningEffort,
		"AI_THEMGEN_MAX_COMPLETION_TOKENS",
		cfg.AIThemGenMaxCompletionTokens,
	); err != nil {
		return nil, err
	}
	if err := validateGenerationBudget(
		"AI_PLUGGEN_REASONING_EFFORT",
		cfg.AIPlugGenReasoningEffort,
		"AI_PLUGGEN_MAX_COMPLETION_TOKENS",
		cfg.AIPlugGenMaxCompletionTokens,
	); err != nil {
		return nil, err
	}
	if err := validateGenerationBudget(
		"AI_MODGEN_REASONING_EFFORT",
		cfg.AIModGenReasoningEffort,
		"AI_MODGEN_MAX_COMPLETION_TOKENS",
		cfg.AIModGenMaxCompletionTokens,
	); err != nil {
		return nil, err
	}
	if err := validateGenerationBudget(
		"AI_ASSISTANT_REASONING_EFFORT",
		cfg.AIAssistantReasoningEffort,
		"AI_ASSISTANT_MAX_COMPLETION_TOKENS",
		cfg.AIAssistantMaxCompletionTokens,
	); err != nil {
		return nil, err
	}
	if cfg.AssistantMaxReadRounds < 1 {
		return nil, fmt.Errorf("ASSISTANT_MAX_READ_ROUNDS must be at least 1, got %d", cfg.AssistantMaxReadRounds)
	}
	if cfg.AssistantMaxContextMessages < 1 {
		return nil, fmt.Errorf("ASSISTANT_MAX_CONTEXT_MESSAGES must be at least 1, got %d", cfg.AssistantMaxContextMessages)
	}
	if cfg.AssistantDailyTokens < 0 {
		return nil, fmt.Errorf("ASSISTANT_DAILY_TOKENS must not be negative, got %d", cfg.AssistantDailyTokens)
	}
	if cfg.AssistantMaxConversationsPerUser < 1 {
		return nil, fmt.Errorf("ASSISTANT_MAX_CONVERSATIONS_PER_USER must be at least 1, got %d", cfg.AssistantMaxConversationsPerUser)
	}
	if cfg.AssistantSendsPerMinute < 1 {
		return nil, fmt.Errorf("ASSISTANT_SENDS_PER_MINUTE must be at least 1, got %d", cfg.AssistantSendsPerMinute)
	}

	// Validate speech-to-text provider
	switch cfg.AISpeechToTextProvider {
	case SpeechToTextProviderMeta, SpeechToTextProviderOpenAI:
		// supported providers need no further validation
	default:
		return nil, fmt.Errorf(
			"AI_SPEECH_TO_TEXT_PROVIDER must be %q or %q, got %q",
			SpeechToTextProviderMeta,
			SpeechToTextProviderOpenAI,
			cfg.AISpeechToTextProvider,
		)
	}

	return cfg, nil
}
