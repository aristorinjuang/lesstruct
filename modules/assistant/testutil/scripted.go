// Package testutil carries the assistant module's test doubles: a scripted
// model that replays queued answers, and (in fakemodel) the same answers
// behind an OpenAI-compatible HTTP server for live checks.
package testutil

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/aristorinjuang/lesstruct/modules/assistant/agent"
)

// Step is one scripted model answer: text streamed in chunks, optionally
// failing part-way or blocking until released.
type Step struct {
	text    string
	chunks  []string
	err     error
	release <-chan struct{}
}

// NewStep scripts one answer streamed as a single chunk.
func NewStep(text string) Step {
	return Step{text: text}
}

// NewChunks scripts one answer streamed chunk by chunk.
func NewChunks(chunks ...string) Step {
	return Step{chunks: chunks}
}

// NewErrorStep scripts an answer that fails after streaming its text.
func NewErrorStep(text string, err error) Step {
	return Step{
		text: text,
		err:  err,
	}
}

// NewBlockingStep scripts an answer that waits for release (or context
// cancellation) before streaming its text.
func NewBlockingStep(release <-chan struct{}, text string) Step {
	return Step{
		text:    text,
		release: release,
	}
}

// ScriptedModel is a queue of scripted steps implementing agent.Model. It
// records every request for assertions.
type ScriptedModel struct {
	mu       sync.Mutex
	steps    []Step
	index    int
	requests []agent.Request
}

// Stream replays the next scripted step.
func (m *ScriptedModel) Stream(
	ctx context.Context,
	request agent.Request,
	onDelta func(string) error,
) (agent.StreamResult, error) {
	m.mu.Lock()
	m.requests = append(m.requests, request)
	if m.index >= len(m.steps) {
		m.mu.Unlock()
		return agent.StreamResult{}, errors.New("scripted model exhausted")
	}
	step := m.steps[m.index]
	m.index++
	m.mu.Unlock()
	if step.release != nil {
		select {
		case <-ctx.Done():
			return agent.StreamResult{}, ctx.Err()
		case <-step.release:
		}
	}
	chunks := step.chunks
	if len(chunks) == 0 && step.text != "" {
		chunks = []string{step.text}
	}
	var builder strings.Builder
	for _, chunk := range chunks {
		builder.WriteString(chunk)
		if onDelta != nil {
			if err := onDelta(chunk); err != nil {
				return agent.StreamResult{Text: builder.String()}, err
			}
		}
	}
	if step.err != nil {
		return agent.StreamResult{Text: builder.String()}, step.err
	}
	return agent.StreamResult{
		Text:             builder.String(),
		PromptTokens:     3,
		CompletionTokens: 4,
	}, nil
}

// Requests returns a copy of every recorded request.
func (m *ScriptedModel) Requests() []agent.Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]agent.Request, len(m.requests))
	copy(out, m.requests)
	return out
}

// Remaining returns how many scripted steps are unconsumed.
func (m *ScriptedModel) Remaining() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.steps) - m.index
}

// NewScriptedModel builds a model replaying steps in order.
func NewScriptedModel(steps ...Step) *ScriptedModel {
	return &ScriptedModel{steps: steps}
}

var _ agent.Model = (*ScriptedModel)(nil)
