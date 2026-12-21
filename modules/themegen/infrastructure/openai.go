package infrastructure

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/openai/openai-go"
	"github.com/openai/openai-go/option"

	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
)

const (
	// defaultMaxCompletionTokens is the first-attempt output budget when the
	// host configures none. Reasoning models spend part of the budget on
	// reasoning tokens, so the budget must leave room for both.
	defaultMaxCompletionTokens = 65536
	// defaultMinTokensPerSecond is the slowest model throughput a call
	// window is sized for, when the host configures none. A budget of B
	// tokens gets B/100 seconds (65536 tokens therefore get 655 seconds).
	defaultMinTokensPerSecond = 100
	// defaultWindowFloor is the minimum time window for one model call,
	// when the host configures none.
	defaultWindowFloor = 60 * time.Second
	// generationRounds is how many model-call rounds one generation may
	// make: the first call and two repairs (theme generation has no
	// malformed-response re-ask). Each round can be two calls (first
	// attempt plus the doubled-budget retry), and each call gets its own
	// window.
	generationRounds = 3
	// reviseRounds budgets one more round than generation: a revision
	// spends its first call plus one malformed-response re-ask before
	// the same two bounded repairs, so the revise job budget carries
	// the extra round generation never makes.
	reviseRounds = generationRounds + 1
	// maxCallWindow caps one call window (and the configured floor) so
	// extreme token budgets or floors cannot overflow time.Duration
	// arithmetic in callWindow or GenerationBudget.
	maxCallWindow = 24 * time.Hour
	// defaultReasoningEffort is the reasoning effort sent when the host
	// configures none.
	defaultReasoningEffort = "low"
	// reasoningEffortOff omits the reasoning_effort field for providers and
	// models that reject it.
	reasoningEffortOff = "off"
	// reasoningEffortNone is the OpenAI-authored no-reasoning value; it omits
	// the field exactly like off.
	reasoningEffortNone = "none"
	// finishReasonLength is the provider finish reason for a completion cut
	// off by the output budget.
	finishReasonLength = "length"
	// finishReasonMaxTokens is the alias some providers use for a
	// budget-truncated completion.
	finishReasonMaxTokens = "max_tokens"
)

// firstLine keeps the head of a multi-line message for error text.
func firstLine(message string) string {
	if head, _, ok := strings.Cut(message, "\n"); ok {
		return head
	}
	return message
}

// normalizeReasoningEffort folds a configured effort to its wire value: an
// empty value selects the default.
func normalizeReasoningEffort(effort string) string {
	normalized := strings.ToLower(strings.TrimSpace(effort))
	if normalized == "" {
		return defaultReasoningEffort
	}
	return normalized
}

// retryMaxCompletionTokens doubles the first-attempt budget for the single
// retry after a budget-truncated completion, saturating at the configured
// value instead of overflowing.
func retryMaxCompletionTokens(tokens int) int {
	doubled := tokens * 2
	if doubled < tokens {
		return tokens
	}
	return doubled
}

// isBudgetFinishReason reports whether a finish reason means the completion
// was cut off by the output budget.
func isBudgetFinishReason(finishReason string) bool {
	return finishReason == finishReasonLength || finishReason == finishReasonMaxTokens
}

// Option configures an OpenAIThemeService.
type Option func(*OpenAIThemeService)

// WithReasoningEffort sets the reasoning_effort sent with every chat
// completion ("off" omits the field; empty selects the default, low).
func WithReasoningEffort(effort string) Option {
	return func(s *OpenAIThemeService) {
		s.reasoningEffort = effort
	}
}

// WithMaxCompletionTokens sets the first-attempt max_completion_tokens. A
// length-truncated empty completion retries once with twice this budget.
// Non-positive values select the default.
func WithMaxCompletionTokens(tokens int) Option {
	return func(s *OpenAIThemeService) {
		s.maxCompletionTokens = tokens
	}
}

// WithMinTokensPerSecond sets the slowest model throughput a call window
// is sized for: a call with a token budget B gets B/rate seconds of wall
// time. Non-positive values select the default.
func WithMinTokensPerSecond(rate int) Option {
	return func(s *OpenAIThemeService) {
		s.minTokensPerSecond = rate
	}
}

// WithWindowFloor sets the minimum time window for one model call.
// Non-positive values select the default.
func WithWindowFloor(window time.Duration) Option {
	return func(s *OpenAIThemeService) {
		s.windowFloor = window
	}
}

// OpenAIThemeService implements themegendomain.ThemeGenerationService over
// any OpenAI-compatible chat-completion API.
type OpenAIThemeService struct {
	client              *openai.Client
	clientOnce          sync.Once
	apiKey              string
	baseURL             string
	model               string
	reasoningEffort     string
	maxCompletionTokens int
	minTokensPerSecond  int
	windowFloor         time.Duration
}

var _ themegendomain.ThemeGenerationService = (*OpenAIThemeService)(nil)

func (s *OpenAIThemeService) ensureClient() {
	s.clientOnce.Do(func() {
		// SDK retries stay off: completeChat owns the single doubled-budget
		// retry, and a timed-out call must never be silently re-sent (each
		// SDK retry would be another paid upstream request). A dedicated
		// client keeps a host-mutated http.DefaultClient.Timeout from
		// truncating calls underneath their context windows.
		opts := []option.RequestOption{
			option.WithAPIKey(s.apiKey),
			option.WithMaxRetries(0),
			option.WithHTTPClient(&http.Client{}),
		}
		if s.baseURL != "" {
			opts = append(opts, option.WithBaseURL(s.baseURL))
		}
		client := openai.NewClient(opts...)
		s.client = &client
	})
}

// effectiveReasoningEffort returns the normalized configured effort.
func (s *OpenAIThemeService) effectiveReasoningEffort() string {
	return normalizeReasoningEffort(s.reasoningEffort)
}

// effectiveMaxCompletionTokens returns the configured first-attempt output
// budget, or the default when none was configured.
func (s *OpenAIThemeService) effectiveMaxCompletionTokens() int {
	if s.maxCompletionTokens <= 0 {
		return defaultMaxCompletionTokens
	}
	return s.maxCompletionTokens
}

// effectiveMinTokensPerSecond returns the configured slowest throughput a
// call window is sized for, or the default when none was configured.
func (s *OpenAIThemeService) effectiveMinTokensPerSecond() int {
	if s.minTokensPerSecond <= 0 {
		return defaultMinTokensPerSecond
	}
	return s.minTokensPerSecond
}

// effectiveWindowFloor returns the configured minimum call window, or the
// default when none was configured.
func (s *OpenAIThemeService) effectiveWindowFloor() time.Duration {
	if s.windowFloor <= 0 {
		return defaultWindowFloor
	}
	return s.windowFloor
}

// callWindow returns the time window for one model call with the given
// token budget: the budget at the slowest configured throughput, floored
// at the configured minimum window. Both terms clamp at maxCallWindow so
// extreme configured values cannot overflow duration arithmetic.
func (s *OpenAIThemeService) callWindow(tokens int) time.Duration {
	secs := int64(0)
	if tokens > 0 {
		secs = int64(tokens) / int64(s.effectiveMinTokensPerSecond())
	}
	if secs > int64(maxCallWindow/time.Second) {
		secs = int64(maxCallWindow / time.Second)
	}
	window := time.Duration(secs) * time.Second
	return max(window, min(s.effectiveWindowFloor(), maxCallWindow))
}

// GenerationBudget returns the total time budget for one generation: the
// sum of the windows of every call it may make (generationRounds rounds,
// each a first attempt plus a doubled-budget retry). The handler adopts
// it as the job budget so the panel shows what will really be allowed.
func (s *OpenAIThemeService) GenerationBudget() time.Duration {
	budget := s.effectiveMaxCompletionTokens()
	return generationRounds * (s.callWindow(budget) + s.callWindow(retryMaxCompletionTokens(budget)))
}

// ReviseBudget returns the total time budget for one revision: the sum
// of the windows of every call it may make (reviseRounds rounds, each a
// first attempt plus a doubled-budget retry). The handler adopts it as
// the revise job budget so a worst-case revision fits inside it.
func (s *OpenAIThemeService) ReviseBudget() time.Duration {
	budget := s.effectiveMaxCompletionTokens()
	return reviseRounds * (s.callWindow(budget) + s.callWindow(retryMaxCompletionTokens(budget)))
}

// requestChat runs one chat completion at the given output budget and returns
// the content, the finish reason, and the provider-reported token usage. A
// provider that omits total_tokens gets prompt + completion instead.
func (s *OpenAIThemeService) requestChat(
	ctx context.Context,
	systemPrompt string,
	userPrompt string,
	maxCompletionTokens int,
) (string, string, jobs.TokenUsage, error) {
	s.ensureClient()
	params := openai.ChatCompletionNewParams{
		Model: s.model,
		Messages: []openai.ChatCompletionMessageParamUnion{
			openai.SystemMessage(systemPrompt),
			openai.UserMessage(userPrompt),
		},
		MaxCompletionTokens: openai.Int(int64(maxCompletionTokens)),
		Temperature:         openai.Float(0.7),
	}
	if effort := s.effectiveReasoningEffort(); effort != reasoningEffortOff && effort != reasoningEffortNone {
		params.ReasoningEffort = openai.ReasoningEffort(effort)
	}
	callCtx, cancel := context.WithTimeout(ctx, s.callWindow(maxCompletionTokens))
	defer cancel()
	started := time.Now()
	completion, err := s.client.Chat.Completions.New(callCtx, params)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(callCtx.Err(), context.DeadlineExceeded) {
			return "", "", jobs.TokenUsage{}, fmt.Errorf("%w: model call timed out after %s: %w", themegendomain.ErrGenerationTimeout, time.Since(started).Round(time.Millisecond), err)
		}
		return "", "", jobs.TokenUsage{}, fmt.Errorf("failed to generate theme: %w", err)
	}
	usage := jobs.TokenUsage{
		PromptTokens:     completion.Usage.PromptTokens,
		CompletionTokens: completion.Usage.CompletionTokens,
		ReasoningTokens:  completion.Usage.CompletionTokensDetails.ReasoningTokens,
		TotalTokens:      completion.Usage.TotalTokens,
	}
	if usage.TotalTokens == 0 {
		usage.TotalTokens = usage.PromptTokens + usage.CompletionTokens
	}
	if len(completion.Choices) == 0 {
		return "", "", usage, fmt.Errorf("no completions returned")
	}
	choice := completion.Choices[0]
	if strings.TrimSpace(choice.Message.Content) == "" && strings.TrimSpace(choice.Message.Refusal) != "" {
		return "", choice.FinishReason, usage, fmt.Errorf("%w: model refused: %s", themegendomain.ErrGenerationFailed, firstLine(strings.TrimSpace(choice.Message.Refusal)))
	}
	return choice.Message.Content, choice.FinishReason, usage, nil
}

// completeChat runs one chat completion, reporting every attempt's token
// usage to the recorder on ctx. A reasoning model can spend its whole output
// budget on reasoning and return an empty completion with a budget finish
// reason ("length" or "max_tokens"); a budget-truncated completion — empty
// or not — retries once with a doubled budget. A retry that errors or still
// returns no content fails with ErrOutputBudgetExhausted. Every call runs
// under its own time window derived from its token budget; a call that
// times out fails with ErrGenerationTimeout and is not retried.
func (s *OpenAIThemeService) completeChat(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
	budget := s.effectiveMaxCompletionTokens()
	content, finishReason, usage, err := s.requestChat(ctx, systemPrompt, userPrompt, budget)
	jobs.ReportUsage(ctx, usage)
	if err != nil {
		return "", err
	}
	if !isBudgetFinishReason(finishReason) {
		return content, nil
	}
	retryBudget := retryMaxCompletionTokens(budget)
	content, _, usage, err = s.requestChat(ctx, systemPrompt, userPrompt, retryBudget)
	jobs.ReportUsage(ctx, usage)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return "", err
		}
		if errors.Is(err, themegendomain.ErrGenerationTimeout) {
			return "", fmt.Errorf("retry with %d tokens timed out: %w", retryBudget, err)
		}
		return "", fmt.Errorf("%w: the model used its output budget on reasoning (retry with %d tokens failed: %w)", themegendomain.ErrOutputBudgetExhausted, retryBudget, err)
	}
	if strings.TrimSpace(content) == "" {
		return "", fmt.Errorf("%w: the model used its output budget on reasoning", themegendomain.ErrOutputBudgetExhausted)
	}
	return content, nil
}

// GenerateTheme asks the model for the JSON envelope and validates it via
// the domain parser. Files stay verbatim so validation and the repair loop
// see the model's original output; minification happens at install time.
// The system prompt is built per call so template overrides and their
// sources are honored.
func (s *OpenAIThemeService) GenerateTheme(
	ctx context.Context,
	brief themegendomain.Brief,
	edition themegendomain.Edition,
	sources themegendomain.ThemeSources,
) (themegendomain.Theme, error) {
	systemPrompt := BuildSystemPrompt(sources, brief.TemplateOverrides)
	userPrompt := BuildUserPrompt(brief.Description, brief.Style)
	responseText, err := s.completeChat(ctx, systemPrompt, userPrompt)
	if err != nil {
		return themegendomain.Theme{}, err
	}
	theme, err := themegendomain.ParseThemeEnvelope(responseText, edition)
	if err != nil {
		return themegendomain.Theme{}, err
	}
	return theme, nil
}

// RepairTheme feeds validation problems back to the model (the caller bounds
// the attempts). The system prompt matches the generation one, so template
// overrides keep their contract across repairs.
func (s *OpenAIThemeService) RepairTheme(
	ctx context.Context,
	brief themegendomain.Brief,
	sources themegendomain.ThemeSources,
	theme themegendomain.Theme,
	problems []string,
) (themegendomain.Theme, error) {
	systemPrompt := BuildSystemPrompt(sources, brief.TemplateOverrides)
	userPrompt := BuildRepairPrompt(brief, theme.Files, problems)
	responseText, err := s.completeChat(ctx, systemPrompt, userPrompt)
	if err != nil {
		return themegendomain.Theme{}, err
	}
	repaired, err := themegendomain.ParseThemeEnvelope(responseText, theme.Edition)
	if err != nil {
		return themegendomain.Theme{}, err
	}
	return repaired, nil
}

// ReviseTheme asks the model to apply the owner's feedback to the
// installed theme (the caller bounds validation repairs). The system
// prompt matches the generation one so template overrides keep their
// contract. A malformed envelope is re-asked once through the repair
// prompt, like a malformed generation in the other generators.
func (s *OpenAIThemeService) ReviseTheme(
	ctx context.Context,
	brief themegendomain.Brief,
	sources themegendomain.ThemeSources,
	previous themegendomain.Theme,
	feedback []string,
) (themegendomain.Theme, error) {
	systemPrompt := BuildSystemPrompt(sources, brief.TemplateOverrides)
	userPrompt := BuildRevisePrompt(brief, previous, feedback)
	responseText, err := s.completeChat(ctx, systemPrompt, userPrompt)
	if err != nil {
		return themegendomain.Theme{}, err
	}
	theme, err := themegendomain.ParseThemeEnvelope(responseText, previous.Edition)
	if err == nil {
		return theme, nil
	}
	retryPrompt := BuildRepairPrompt(brief, previous.Files, append([]string{"previous response was not valid theme JSON: " + firstLine(err.Error())}, feedback...))
	retryText, retryErr := s.completeChat(ctx, systemPrompt, retryPrompt)
	if retryErr != nil {
		if errors.Is(retryErr, context.Canceled) || errors.Is(retryErr, themegendomain.ErrGenerationTimeout) || errors.Is(retryErr, themegendomain.ErrOutputBudgetExhausted) {
			return themegendomain.Theme{}, retryErr
		}
		return themegendomain.Theme{}, err
	}
	repaired, err := themegendomain.ParseThemeEnvelope(retryText, previous.Edition)
	if err != nil {
		return themegendomain.Theme{}, err
	}
	return repaired, nil
}

// NewOpenAIThemeService builds the OpenAI-compatible theme generation
// service. baseURL is optional ("" = provider default); model names the chat
// model. Sources and the template-override flag arrive per generation call.
// Options tune the reasoning effort and the output budget; without them
// completions send reasoning_effort "low" with a 65536-token budget.
func NewOpenAIThemeService(
	apiKey string,
	baseURL string,
	model string,
	opts ...Option,
) *OpenAIThemeService {
	s := &OpenAIThemeService{
		apiKey:              apiKey,
		baseURL:             baseURL,
		model:               model,
		reasoningEffort:     defaultReasoningEffort,
		maxCompletionTokens: defaultMaxCompletionTokens,
		minTokensPerSecond:  defaultMinTokensPerSecond,
		windowFloor:         defaultWindowFloor,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}
