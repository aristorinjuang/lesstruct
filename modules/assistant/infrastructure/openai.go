// Package infrastructure holds the assistant's outbound provider clients:
// the OpenAI-compatible streaming chat client implementing agent.Model.
package infrastructure

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	"github.com/aristorinjuang/lesstruct/modules/assistant/agent"
)

const (
	// defaultMaxCompletionTokens is the per-call output budget when the
	// host configures none.
	defaultMaxCompletionTokens = 4096
	// defaultMinTokensPerSecond is the slowest model throughput a call
	// window is sized for, when the host configures none.
	defaultMinTokensPerSecond = 100
	// defaultWindowFloor is the minimum time window for one model call.
	defaultWindowFloor = 60 * time.Second
	// defaultReasoningEffort is sent when the host configures none.
	defaultReasoningEffort = "low"
	// reasoningEffortOff omits the reasoning_effort field.
	reasoningEffortOff = "off"
	// reasoningEffortNone is the OpenAI-authored no-reasoning value.
	reasoningEffortNone = "none"
	// maxCallWindow caps one call window so extreme budgets cannot
	// overflow time.Duration arithmetic.
	maxCallWindow = 24 * time.Hour
	// maxBodySnippet caps an error response excerpt.
	maxBodySnippet = 300
	// scannerMaxBytes bounds one streamed line.
	scannerMaxBytes = 1 << 20
)

func snippet(body []byte) string {
	text := strings.TrimSpace(string(body))
	if len([]rune(text)) > maxBodySnippet {
		return string([]rune(text)[:maxBodySnippet])
	}
	return text
}

func normalizeReasoningEffort(effort string) string {
	normalized := strings.ToLower(strings.TrimSpace(effort))
	if normalized == "" {
		return defaultReasoningEffort
	}
	return normalized
}

// Option configures an OpenAIChatService.
type Option func(*OpenAIChatService)

// WithReasoningEffort sets the reasoning_effort sent with every call
// ("off" and "none" omit the field; empty selects the default, low).
func WithReasoningEffort(effort string) Option {
	return func(s *OpenAIChatService) {
		s.reasoningEffort = effort
	}
}

// WithMaxCompletionTokens sets the per-call max_completion_tokens.
// Non-positive values select the default.
func WithMaxCompletionTokens(tokens int) Option {
	return func(s *OpenAIChatService) {
		s.maxCompletionTokens = tokens
	}
}

// WithMinTokensPerSecond sets the slowest model throughput a call window
// is sized for. Non-positive values select the default.
func WithMinTokensPerSecond(rate int) Option {
	return func(s *OpenAIChatService) {
		s.minTokensPerSecond = rate
	}
}

// WithWindowFloor sets the minimum time window for one model call.
// Non-positive values select the default.
func WithWindowFloor(window time.Duration) Option {
	return func(s *OpenAIChatService) {
		s.windowFloor = window
	}
}

type streamRefusedError struct {
	status int
	body   string
}

func (e *streamRefusedError) Error() string {
	return fmt.Sprintf("streaming refused (%d): %s", e.status, e.body)
}

type chatPayload struct {
	Model               string              `json:"model"`
	Messages            []map[string]string `json:"messages"`
	Stream              bool                `json:"stream"`
	MaxCompletionTokens int                 `json:"max_completion_tokens"`
	Temperature         float64             `json:"temperature"`
	ReasoningEffort     string              `json:"reasoning_effort,omitempty"`
	StreamOptions       map[string]bool     `json:"stream_options,omitempty"`
}

func (s *OpenAIChatService) buildPayload(request agent.Request, stream bool) chatPayload {
	messages := make([]map[string]string, 0, len(request.Messages)+1)
	if request.System != "" {
		messages = append(messages, map[string]string{"role": "system", "content": request.System})
	}
	for _, message := range request.Messages {
		messages = append(messages, map[string]string{"role": message.Role, "content": message.Content})
	}
	payload := chatPayload{
		Model:               s.model,
		Messages:            messages,
		Stream:              stream,
		MaxCompletionTokens: s.effectiveMaxCompletionTokens(),
		Temperature:         0.7,
	}
	if effort := s.effectiveReasoningEffort(); effort != reasoningEffortOff && effort != reasoningEffortNone {
		payload.ReasoningEffort = effort
	}
	if stream {
		payload.StreamOptions = map[string]bool{"include_usage": true}
	}
	return payload
}

type usageJSON struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type streamChunk struct {
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
	} `json:"choices"`
	Usage *usageJSON `json:"usage"`
}

type completionJSON struct {
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage *usageJSON `json:"usage"`
}

var _ agent.Model = (*OpenAIChatService)(nil)

// OpenAIChatService implements agent.Model over any OpenAI-compatible
// chat-completions endpoint.
type OpenAIChatService struct {
	client              *http.Client
	apiKey              string
	baseURL             string
	model               string
	reasoningEffort     string
	maxCompletionTokens int
	minTokensPerSecond  int
	windowFloor         time.Duration

	mu       sync.Mutex
	noStream bool
}

func (s *OpenAIChatService) effectiveReasoningEffort() string {
	return normalizeReasoningEffort(s.reasoningEffort)
}

func (s *OpenAIChatService) effectiveMaxCompletionTokens() int {
	if s.maxCompletionTokens <= 0 {
		return defaultMaxCompletionTokens
	}
	return s.maxCompletionTokens
}

func (s *OpenAIChatService) effectiveMinTokensPerSecond() int {
	if s.minTokensPerSecond <= 0 {
		return defaultMinTokensPerSecond
	}
	return s.minTokensPerSecond
}

func (s *OpenAIChatService) effectiveWindowFloor() time.Duration {
	if s.windowFloor <= 0 {
		return defaultWindowFloor
	}
	return s.windowFloor
}

// CallWindow returns the time window for one model call at the configured
// budget: the budget at the slowest configured throughput, floored at the
// configured minimum window.
func (s *OpenAIChatService) CallWindow() time.Duration {
	return s.callWindow(s.effectiveMaxCompletionTokens())
}

func (s *OpenAIChatService) callWindow(tokens int) time.Duration {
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

func (s *OpenAIChatService) streamDisabled() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.noStream
}

func (s *OpenAIChatService) disableStream() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noStream = true
}

func (s *OpenAIChatService) reportUsage(ctx context.Context, usage *usageJSON) {
	if usage == nil {
		return
	}
	jobs.ReportUsage(ctx, jobs.TokenUsage{
		PromptTokens:     int64(usage.PromptTokens),
		CompletionTokens: int64(usage.CompletionTokens),
		TotalTokens:      int64(usage.TotalTokens),
	})
}

func (s *OpenAIChatService) doRequest(ctx context.Context, payload chatPayload) (*http.Response, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("failed to encode chat request: %w", err)
	}
	endpoint := strings.TrimSuffix(s.baseURL, "/") + "/chat/completions"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(string(raw)))
	if err != nil {
		return nil, fmt.Errorf("failed to build chat request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if s.apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+s.apiKey)
	}
	client := s.client
	if client == nil {
		client = &http.Client{}
	}
	return client.Do(req)
}

// Stream posts one chat completion, forwarding streamed deltas. A server
// that refuses streaming (400 or 501) gets one non-streaming retry, and
// the client remembers for the process.
func (s *OpenAIChatService) Stream(
	ctx context.Context,
	request agent.Request,
	onDelta func(string) error,
) (agent.StreamResult, error) {
	callCtx, cancel := context.WithTimeout(ctx, s.callWindow(s.effectiveMaxCompletionTokens()))
	defer cancel()
	if s.streamDisabled() {
		return s.streamOnce(callCtx, request, onDelta, false)
	}
	result, err := s.streamOnce(callCtx, request, onDelta, true)
	if err == nil {
		return result, nil
	}
	var refused *streamRefusedError
	if errors.As(err, &refused) {
		s.disableStream()
		return s.streamOnce(callCtx, request, onDelta, false)
	}
	return result, err
}

func (s *OpenAIChatService) streamOnce(
	ctx context.Context,
	request agent.Request,
	onDelta func(string) error,
	stream bool,
) (agent.StreamResult, error) {
	response, err := s.doRequest(ctx, s.buildPayload(request, stream))
	if err != nil {
		return agent.StreamResult{}, fmt.Errorf("chat request failed: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		// Only a refusal that is actually about streaming (501, or a 400
		// naming streams) disables it for the process; an unrelated 400
		// (bad model, bad payload) must not.
		if stream && (response.StatusCode == http.StatusNotImplemented ||
			(response.StatusCode == http.StatusBadRequest && strings.Contains(strings.ToLower(string(body)), "stream"))) {
			return agent.StreamResult{}, &streamRefusedError{status: response.StatusCode, body: snippet(body)}
		}
		return agent.StreamResult{}, fmt.Errorf("chat request failed (%d): %s", response.StatusCode, snippet(body))
	}
	if !stream {
		return s.readCompletion(ctx, response.Body, onDelta)
	}
	return s.readStream(ctx, response.Body, onDelta)
}

func (s *OpenAIChatService) readCompletion(
	ctx context.Context,
	body io.Reader,
	onDelta func(string) error,
) (agent.StreamResult, error) {
	raw, err := io.ReadAll(body)
	if err != nil {
		return agent.StreamResult{}, fmt.Errorf("failed to read chat response: %w", err)
	}
	var completion completionJSON
	if err := json.Unmarshal(raw, &completion); err != nil {
		return agent.StreamResult{}, fmt.Errorf("failed to decode chat response: %w", err)
	}
	s.reportUsage(ctx, completion.Usage)
	result := agent.StreamResult{}
	if len(completion.Choices) > 0 {
		result.Text = completion.Choices[0].Message.Content
	}
	if completion.Usage != nil {
		result.PromptTokens = completion.Usage.PromptTokens
		result.CompletionTokens = completion.Usage.CompletionTokens
	}
	if result.Text != "" && onDelta != nil {
		if err := onDelta(result.Text); err != nil {
			return result, err
		}
	}
	return result, nil
}

func (s *OpenAIChatService) readStream(
	ctx context.Context,
	body io.Reader,
	onDelta func(string) error,
) (agent.StreamResult, error) {
	var result agent.StreamResult
	var builder strings.Builder
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, 64*1024), scannerMaxBytes)
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		var chunk streamChunk
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if chunk.Usage != nil {
			s.reportUsage(ctx, chunk.Usage)
			result.PromptTokens = chunk.Usage.PromptTokens
			result.CompletionTokens = chunk.Usage.CompletionTokens
		}
		for _, choice := range chunk.Choices {
			if choice.Delta.Content == "" {
				continue
			}
			builder.WriteString(choice.Delta.Content)
			if onDelta != nil {
				if err := onDelta(choice.Delta.Content); err != nil {
					result.Text = builder.String()
					return result, err
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		result.Text = builder.String()
		return result, fmt.Errorf("failed to read chat stream: %w", err)
	}
	result.Text = builder.String()
	return result, nil
}

// NewOpenAIChatService builds the streaming chat client. baseURL is the
// OpenAI-compatible base ("" = provider default via the endpoint path);
// model names the chat model. Options tune reasoning effort, the output
// budget, and the per-call time window.
func NewOpenAIChatService(
	apiKey string,
	baseURL string,
	model string,
	opts ...Option,
) *OpenAIChatService {
	service := &OpenAIChatService{
		client:              &http.Client{},
		apiKey:              apiKey,
		baseURL:             baseURL,
		model:               model,
		reasoningEffort:     defaultReasoningEffort,
		maxCompletionTokens: defaultMaxCompletionTokens,
		minTokensPerSecond:  defaultMinTokensPerSecond,
		windowFloor:         defaultWindowFloor,
	}
	for _, opt := range opts {
		opt(service)
	}
	return service
}
