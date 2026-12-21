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
	modgendomain "github.com/aristorinjuang/lesstruct/modules/modgen/domain"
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
	// make in the worst case: GenerateProject on malformed JSON routes
	// through RepairProject, which itself re-asks malformed output once
	// (3 rounds), and each of the two service-level repairs can do the
	// same (2 × 2 rounds) — 7 rounds total. Each round can be two calls
	// (first attempt plus the doubled-budget retry), and each call gets
	// its own window.
	generationRounds = 7
	// reviseRounds budgets one more round than generation: a revision
	// spends its first call plus one malformed-response re-ask before
	// the same two bounded repairs, so the revise job budget carries
	// an extra round of headroom over the generation budget.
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

// firstLine keeps the head of a multi-line error for repair prompts.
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

// Option configures an OpenAIModuleService.
type Option func(*OpenAIModuleService)

// WithReasoningEffort sets the reasoning_effort sent with every chat
// completion ("off" omits the field; empty selects the default, low).
func WithReasoningEffort(effort string) Option {
	return func(s *OpenAIModuleService) {
		s.reasoningEffort = effort
	}
}

// WithMaxCompletionTokens sets the first-attempt max_completion_tokens. A
// length-truncated empty completion retries once with twice this budget.
// Non-positive values select the default.
func WithMaxCompletionTokens(tokens int) Option {
	return func(s *OpenAIModuleService) {
		s.maxCompletionTokens = tokens
	}
}

// WithMinTokensPerSecond sets the slowest model throughput a call window
// is sized for: a call with a token budget B gets B/rate seconds of wall
// time. Non-positive values select the default.
func WithMinTokensPerSecond(rate int) Option {
	return func(s *OpenAIModuleService) {
		s.minTokensPerSecond = rate
	}
}

// WithWindowFloor sets the minimum time window for one model call.
// Non-positive values select the default.
func WithWindowFloor(window time.Duration) Option {
	return func(s *OpenAIModuleService) {
		s.windowFloor = window
	}
}

// OpenAIModuleService implements modgendomain.ModuleGenerationService over
// any OpenAI-compatible chat-completion API.
type OpenAIModuleService struct {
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

func (s *OpenAIModuleService) ensureClient() {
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
func (s *OpenAIModuleService) effectiveReasoningEffort() string {
	return normalizeReasoningEffort(s.reasoningEffort)
}

// effectiveMaxCompletionTokens returns the configured first-attempt output
// budget, or the default when none was configured.
func (s *OpenAIModuleService) effectiveMaxCompletionTokens() int {
	if s.maxCompletionTokens <= 0 {
		return defaultMaxCompletionTokens
	}
	return s.maxCompletionTokens
}

// effectiveMinTokensPerSecond returns the configured slowest throughput a
// call window is sized for, or the default when none was configured.
func (s *OpenAIModuleService) effectiveMinTokensPerSecond() int {
	if s.minTokensPerSecond <= 0 {
		return defaultMinTokensPerSecond
	}
	return s.minTokensPerSecond
}

// effectiveWindowFloor returns the configured minimum call window, or the
// default when none was configured.
func (s *OpenAIModuleService) effectiveWindowFloor() time.Duration {
	if s.windowFloor <= 0 {
		return defaultWindowFloor
	}
	return s.windowFloor
}

// callWindow returns the time window for one model call with the given
// token budget: the budget at the slowest configured throughput, floored
// at the configured minimum window. Both terms clamp at maxCallWindow so
// extreme configured values cannot overflow duration arithmetic.
func (s *OpenAIModuleService) callWindow(tokens int) time.Duration {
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
func (s *OpenAIModuleService) GenerationBudget() time.Duration {
	budget := s.effectiveMaxCompletionTokens()
	return generationRounds * (s.callWindow(budget) + s.callWindow(retryMaxCompletionTokens(budget)))
}

// ReviseBudget returns the total time budget for one revision: the sum
// of the windows of every call it may make (reviseRounds rounds, each a
// first attempt plus a doubled-budget retry). The handler adopts it as
// the revise job budget so a worst-case revision fits inside it.
func (s *OpenAIModuleService) ReviseBudget() time.Duration {
	budget := s.effectiveMaxCompletionTokens()
	return reviseRounds * (s.callWindow(budget) + s.callWindow(retryMaxCompletionTokens(budget)))
}

// requestChat runs one chat completion at the given output budget and returns
// the content, the finish reason, and the provider-reported token usage. A
// provider that omits total_tokens gets prompt + completion instead.
func (s *OpenAIModuleService) requestChat(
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
			return "", "", jobs.TokenUsage{}, fmt.Errorf("%w: model call timed out after %s: %w", modgendomain.ErrGenerationTimeout, time.Since(started).Round(time.Millisecond), err)
		}
		return "", "", jobs.TokenUsage{}, fmt.Errorf("failed to generate module: %w", err)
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
		return "", choice.FinishReason, usage, fmt.Errorf("%w: model refused: %s", modgendomain.ErrGenerationFailed, firstLine(strings.TrimSpace(choice.Message.Refusal)))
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
func (s *OpenAIModuleService) completeChat(ctx context.Context, systemPrompt, userPrompt string) (string, error) {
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
		if errors.Is(err, modgendomain.ErrGenerationTimeout) {
			return "", fmt.Errorf("retry with %d tokens timed out: %w", retryBudget, err)
		}
		return "", fmt.Errorf("%w: the model used its output budget on reasoning (retry with %d tokens failed: %w)", modgendomain.ErrOutputBudgetExhausted, retryBudget, err)
	}
	if strings.TrimSpace(content) == "" {
		return "", fmt.Errorf("%w: the model used its output budget on reasoning", modgendomain.ErrOutputBudgetExhausted)
	}
	return content, nil
}

// GenerateProject asks the model for the JSON envelope and validates it via
// the domain parser. Files stay verbatim so validation and the repair loop
// see the model's original output. A response that is not valid JSON gets
// one immediate re-ask through the repair prompt — malformed output is the
// most common real failure mode, and without this the service-level repair
// loop (which only runs on parsed projects) would never engage.
func (s *OpenAIModuleService) GenerateProject(
	ctx context.Context,
	brief modgendomain.Brief,
	sources modgendomain.ModuleSources,
) (modgendomain.Project, error) {
	systemPrompt := BuildSystemPrompt(sources)
	userPrompt := BuildUserPrompt(brief)
	responseText, err := s.completeChat(ctx, systemPrompt, userPrompt)
	if err != nil {
		return modgendomain.Project{}, err
	}
	project, err := modgendomain.ParseModuleEnvelope(responseText)
	if err == nil {
		return project, nil
	}
	repaired, repairErr := s.RepairProject(ctx, brief, sources, modgendomain.Project{}, []string{"previous response was not valid module JSON: " + firstLine(err.Error())})
	if repairErr != nil {
		if errors.Is(repairErr, context.Canceled) || errors.Is(repairErr, modgendomain.ErrGenerationTimeout) || errors.Is(repairErr, modgendomain.ErrOutputBudgetExhausted) {
			return modgendomain.Project{}, repairErr
		}
		return modgendomain.Project{}, err
	}
	return repaired, nil
}

// RepairProject feeds validation problems back to the model (the caller bounds
// the attempts). The system prompt matches the generation one so the contract
// stays identical across repairs.
func (s *OpenAIModuleService) RepairProject(
	ctx context.Context,
	brief modgendomain.Brief,
	sources modgendomain.ModuleSources,
	project modgendomain.Project,
	problems []string,
) (modgendomain.Project, error) {
	systemPrompt := BuildSystemPrompt(sources)
	userPrompt := BuildRepairPrompt(brief, project.Files, problems)
	responseText, err := s.completeChat(ctx, systemPrompt, userPrompt)
	if err != nil {
		return modgendomain.Project{}, err
	}
	repaired, err := modgendomain.ParseModuleEnvelope(responseText)
	if err == nil {
		return repaired, nil
	}
	// A malformed repair is re-asked once, like a malformed generation:
	// without this the service-level repair loop (which only runs on
	// parsed projects) would burn an attempt on unparseable output.
	retryPrompt := BuildRepairPrompt(brief, project.Files, append([]string{"previous response was not valid module JSON: " + firstLine(err.Error())}, problems...))
	repairedText, repairErr := s.completeChat(ctx, systemPrompt, retryPrompt)
	if repairErr != nil {
		if errors.Is(repairErr, context.Canceled) || errors.Is(repairErr, modgendomain.ErrGenerationTimeout) || errors.Is(repairErr, modgendomain.ErrOutputBudgetExhausted) {
			return modgendomain.Project{}, repairErr
		}
		return modgendomain.Project{}, err
	}
	repaired, err = modgendomain.ParseModuleEnvelope(repairedText)
	if err != nil {
		return modgendomain.Project{}, err
	}
	return repaired, nil
}

// ReviseProject asks the model to apply the owner's feedback to the
// installed project (the caller bounds validation repairs). The system
// prompt matches the generation one so the contract stays identical. A
// malformed envelope is re-asked once through the repair prompt, like a
// malformed generation.
func (s *OpenAIModuleService) ReviseProject(
	ctx context.Context,
	brief modgendomain.Brief,
	sources modgendomain.ModuleSources,
	previous modgendomain.Project,
	feedback []string,
) (modgendomain.Project, error) {
	systemPrompt := BuildSystemPrompt(sources)
	userPrompt := BuildRevisePrompt(brief, previous, feedback)
	responseText, err := s.completeChat(ctx, systemPrompt, userPrompt)
	if err != nil {
		return modgendomain.Project{}, err
	}
	project, err := modgendomain.ParseModuleEnvelope(responseText)
	if err == nil {
		return project, nil
	}
	problems := append([]string{"previous response was not valid module JSON: " + firstLine(err.Error())}, feedback...)
	repaired, repairErr := s.RepairProject(ctx, brief, sources, previous, problems)
	if repairErr != nil {
		if errors.Is(repairErr, context.Canceled) || errors.Is(repairErr, modgendomain.ErrGenerationTimeout) || errors.Is(repairErr, modgendomain.ErrOutputBudgetExhausted) {
			return modgendomain.Project{}, repairErr
		}
		return modgendomain.Project{}, err
	}
	return repaired, nil
}

// NewOpenAIModuleService builds the OpenAI-compatible module generation
// service. baseURL is optional ("" = provider default); model names the chat
// model. Options tune the reasoning effort and the output budget; without
// them completions send reasoning_effort "low" with a 65536-token budget.
func NewOpenAIModuleService(
	apiKey string,
	baseURL string,
	model string,
	opts ...Option,
) *OpenAIModuleService {
	s := &OpenAIModuleService{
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

var _ modgendomain.ModuleGenerationService = (*OpenAIModuleService)(nil)
