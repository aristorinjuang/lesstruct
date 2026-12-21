package assistantwire_test

import (
	"context"
	"errors"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	thememocks "github.com/aristorinjuang/lesstruct/modules/themegen/domain/mocks"
	"github.com/aristorinjuang/lesstruct/pkg/assistantwire"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// fakeRepo is an in-memory assistant Repository for the jobs tests: it
// stores the one conversation, message and proposal each case drives
// and answers every other call with a zero value.
type fakeRepo struct {
	mu            sync.Mutex
	conversations map[int64]*assistantdomain.Conversation
	messages      map[int64]*assistantdomain.Message
	proposals     map[int64]*assistantdomain.Proposal
	seqs          map[int64]int64
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		conversations: map[int64]*assistantdomain.Conversation{},
		messages:      map[int64]*assistantdomain.Message{},
		proposals:     map[int64]*assistantdomain.Proposal{},
		seqs:          map[int64]int64{},
	}
}

func cloneProposal(p *assistantdomain.Proposal) *assistantdomain.Proposal {
	if p == nil {
		return nil
	}
	copied := *p
	return &copied
}

func cloneMessage(m *assistantdomain.Message) *assistantdomain.Message {
	if m == nil {
		return nil
	}
	copied := *m
	return &copied
}

func (r *fakeRepo) CreateConversation(_ context.Context, conv *assistantdomain.Conversation) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	copied := *conv
	r.conversations[conv.ID] = &copied
	return nil
}

func (r *fakeRepo) ListConversations(_ context.Context, _ int) ([]*assistantdomain.Conversation, error) {
	return nil, nil
}

func (r *fakeRepo) ListConversationFlags(_ context.Context, _ int) ([]*assistantdomain.ConversationFlags, error) {
	return nil, nil
}

func (r *fakeRepo) GetConversation(_ context.Context, id int64) (*assistantdomain.Conversation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	conv := r.conversations[id]
	if conv == nil {
		return nil, nil
	}
	copied := *conv
	return &copied, nil
}

func (r *fakeRepo) UpdateConversation(_ context.Context, conv *assistantdomain.Conversation) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	copied := *conv
	r.conversations[conv.ID] = &copied
	return nil
}

func (r *fakeRepo) DeleteConversation(_ context.Context, id int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.conversations, id)
	return nil
}

func (r *fakeRepo) CreateMessage(_ context.Context, msg *assistantdomain.Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.messages[msg.ID] = cloneMessage(msg)
	return nil
}

func (r *fakeRepo) GetMessage(_ context.Context, id int64) (*assistantdomain.Message, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneMessage(r.messages[id]), nil
}

func (r *fakeRepo) UpdateMessage(_ context.Context, msg *assistantdomain.Message) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.messages[msg.ID] = cloneMessage(msg)
	return nil
}

func (r *fakeRepo) UpdateMessageIfState(_ context.Context, msg *assistantdomain.Message, expectedState string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	stored := r.messages[msg.ID]
	if stored == nil || stored.State != expectedState {
		return false, nil
	}
	r.messages[msg.ID] = cloneMessage(msg)
	return true, nil
}

func (r *fakeRepo) ListMessages(_ context.Context, conversationID int64, _ int) ([]*assistantdomain.Message, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]*assistantdomain.Message, 0)
	for _, msg := range r.messages {
		if msg.ConversationID == conversationID {
			out = append(out, cloneMessage(msg))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

func (r *fakeRepo) ListMessagesBefore(_ context.Context, conversationID int64, _ int64, _ int) ([]*assistantdomain.Message, error) {
	return r.ListMessages(context.Background(), conversationID, 0)
}

func (r *fakeRepo) ListMessagesAfter(_ context.Context, conversationID int64, _ int64) ([]*assistantdomain.Message, error) {
	return r.ListMessages(context.Background(), conversationID, 0)
}

func (r *fakeRepo) FindMessageByClientID(_ context.Context, _ int64, _ string) (*assistantdomain.Message, error) {
	return nil, nil
}

func (r *fakeRepo) HasActiveTurn(_ context.Context, _ int64) (bool, error) {
	return false, nil
}

func (r *fakeRepo) CreateProposal(_ context.Context, proposal *assistantdomain.Proposal) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.proposals[proposal.ID] = cloneProposal(proposal)
	return nil
}

func (r *fakeRepo) GetProposal(_ context.Context, id int64) (*assistantdomain.Proposal, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return cloneProposal(r.proposals[id]), nil
}

func (r *fakeRepo) UpdateProposal(_ context.Context, proposal *assistantdomain.Proposal) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.proposals[proposal.ID] = cloneProposal(proposal)
	return nil
}

func (r *fakeRepo) UpdateProposalIfState(_ context.Context, proposal *assistantdomain.Proposal, expectedState string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	stored := r.proposals[proposal.ID]
	if stored == nil || stored.State != expectedState {
		return false, nil
	}
	r.proposals[proposal.ID] = cloneProposal(proposal)
	return true, nil
}

func (r *fakeRepo) ListProposalsByOwner(_ context.Context, _ int) ([]*assistantdomain.Proposal, error) {
	return nil, nil
}

func (r *fakeRepo) ListStuckMessages(_ context.Context) ([]*assistantdomain.Message, error) {
	return nil, nil
}

func (r *fakeRepo) ListApplyingProposals(_ context.Context) ([]*assistantdomain.Proposal, error) {
	return nil, nil
}

func (r *fakeRepo) AppendEvent(_ context.Context, event *assistantdomain.Event) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.seqs[event.ConversationID]++
	event.Seq = r.seqs[event.ConversationID]
	return nil
}

func (r *fakeRepo) ListEvents(_ context.Context, _ int64, _ int64) ([]*assistantdomain.Event, error) {
	return nil, nil
}

func (r *fakeRepo) GetSiteBrief(_ context.Context) (*assistantdomain.SiteBrief, error) {
	return nil, nil
}

func (r *fakeRepo) PutSiteBrief(_ context.Context, _ assistantdomain.SiteBrief, _ int) error {
	return nil
}

func (r *fakeRepo) DeleteSiteBrief(_ context.Context) error {
	return nil
}

func (r *fakeRepo) CountTodayTokens(_ context.Context, _ time.Time) (int, error) {
	return 0, nil
}

func (r *fakeRepo) CountPendingProposals(_ context.Context, _ int) (int, error) {
	return 0, nil
}

func (r *fakeRepo) DeleteByUserID(_ context.Context, _ int) error {
	return nil
}

// recordingSink is a UsageSink capturing every report.
type recordingSink struct {
	mu         sync.Mutex
	turns      []jobs.TokenUsage
	applies    []appliedUsage
	turnCtxErr error
}

type appliedUsage struct {
	proposal assistantdomain.Proposal
	usage    jobs.TokenUsage
}

func (s *recordingSink) TurnEnded(ctx context.Context, _ assistantdomain.Actor, usage jobs.TokenUsage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.turns = append(s.turns, usage)
	s.turnCtxErr = ctx.Err()
}

func (s *recordingSink) ApplyEnded(_ context.Context, _ assistantdomain.Actor, proposal assistantdomain.Proposal, usage jobs.TokenUsage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.applies = append(s.applies, appliedUsage{proposal: proposal, usage: usage})
}

func (s *recordingSink) turnCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.turns)
}

func (s *recordingSink) applyCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.applies)
}

func (s *recordingSink) lastApply() (appliedUsage, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.applies) == 0 {
		return appliedUsage{}, false
	}
	return s.applies[len(s.applies)-1], true
}

var testActor = assistantdomain.Actor{UserID: 7, Username: "owner", Role: "Admin"}

// TestAssistantJobsApplyUsageSink is the K2 verification: an apply that
// generates a theme reports the generator's usage on the sink. The
// generator mock reports through jobs.ReportUsage on the context it
// receives, so a non-zero total on the sink also proves the apply job's
// context (with its recorder) reached the generator.
func TestAssistantJobsApplyUsageSink(t *testing.T) {
	generatedUsage := jobs.TokenUsage{PromptTokens: 120, CompletionTokens: 900, ReasoningTokens: 300, TotalTokens: 1020}

	tests := []struct {
		name      string
		genErr    error
		wantState string
		wantUsage jobs.TokenUsage
		wantErr   bool
	}{
		{
			name:      "success - applied theme generation reports its usage",
			wantState: assistantdomain.ProposalApplied,
			wantUsage: generatedUsage,
		},
		{
			name:      "error - failed theme generation still reports its usage",
			genErr:    errors.New("provider exploded"),
			wantState: assistantdomain.ProposalFailed,
			wantUsage: generatedUsage,
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			repo.conversations[1] = &assistantdomain.Conversation{ID: 1, OwnerID: testActor.UserID}
			repo.proposals[9] = &assistantdomain.Proposal{
				ID:             9,
				ConversationID: 1,
				MessageID:      2,
				Kind:           assistantdomain.ToolThemeGenerate,
				Title:          "Create theme candle-shop",
				State:          assistantdomain.ProposalApplying,
				Arguments:      []byte(`{"name":"candle-shop","description":"A warm candle shop","style":"warm"}`),
			}

			generation := thememocks.NewMockThemeGenerationService(t)
			generation.EXPECT().GenerateTheme(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
				Run(func(ctx context.Context, _ themegendomain.Brief, _ themegendomain.Edition, _ themegendomain.ThemeSources) {
					jobs.ReportUsage(ctx, generatedUsage)
				}).
				Return(
					themegendomain.NewTheme("candle-shop", themegendomain.EditionBlog, map[string]string{
						"static/base.css": ":root{}",
					}, ""),
					tt.genErr,
				).
				Maybe()
			store := thememocks.NewMockThemeStore(t)
			store.EXPECT().Install(mock.Anything, mock.Anything).Return(nil).Maybe()
			themeService := themegendomain.NewService(
				generation,
				nil,
				store,
				nil,
				themegendomain.EditionBlog,
			)
			catalog := assistantwire.NewCatalog(assistantwire.Deps{
				Activation:   &fakeActivation{},
				ThemeService: themeService,
				ThemeEdition: themegendomain.EditionBlog,
			})
			service := assistantdomain.NewService(
				repo,
				assistantdomain.WithCatalog(catalog),
				assistantdomain.WithConfig(assistantdomain.Config{Enabled: true}),
			)
			sink := &recordingSink{}
			adapter := assistantwire.NewAssistantJobs(
				jobs.NewRunner(jobs.NewMemoryStore()),
				service,
				60,
				600,
				assistantwire.WithUsageSink(sink),
			)

			_, err := adapter.EnqueueApply(context.Background(), testActor, 9)
			require.NoError(t, err)

			require.Eventually(t, func() bool {
				return sink.applyCount() == 1
			}, 5*time.Second, 10*time.Millisecond, "the sink must hear the finished apply")

			ended, ok := sink.lastApply()
			require.True(t, ok)
			assert.Equal(t, int64(9), ended.proposal.ID)
			assert.Equal(t, tt.wantState, ended.proposal.State)
			if tt.wantErr {
				// A failed generation may be attempted more than once
				// by the service's repair loop; every attempt reports,
				// so the sink total carries the attempt's usage at
				// least once.
				assert.GreaterOrEqual(t, ended.usage.TotalTokens, tt.wantUsage.TotalTokens)
			} else {
				assert.Equal(t, tt.wantUsage, ended.usage)
			}
			assert.Equal(t, 0, sink.turnCount())
		})
	}
}

// fakeTurnRunner reports usage on the turn context, standing in for the
// agent loop's model calls. With block set it reports, then waits for
// the job budget to expire it.
type fakeTurnRunner struct {
	usage jobs.TokenUsage
	err   error
	block bool
}

func (r fakeTurnRunner) RunTurn(ctx context.Context, _ assistantdomain.TurnInput, _ func(string)) (assistantdomain.TurnOutcome, error) {
	jobs.ReportUsage(ctx, r.usage)
	if r.block {
		<-ctx.Done()
		return assistantdomain.TurnOutcome{}, ctx.Err()
	}
	return assistantdomain.TurnOutcome{Text: "Hello"}, r.err
}

func TestAssistantJobsTurnUsageSink(t *testing.T) {
	turnUsage := jobs.TokenUsage{PromptTokens: 50, CompletionTokens: 25, TotalTokens: 75}

	tests := []struct {
		name      string
		runnerErr error
		wantUsage jobs.TokenUsage
		wantErr   bool
	}{
		{
			name:      "success - finished turn reports its usage",
			wantUsage: turnUsage,
		},
		{
			name:      "error - failed turn still reports its usage",
			runnerErr: errors.New("model exploded"),
			wantUsage: turnUsage,
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			repo.conversations[1] = &assistantdomain.Conversation{ID: 1, OwnerID: testActor.UserID}
			repo.messages[3] = &assistantdomain.Message{
				ID:             3,
				ConversationID: 1,
				Role:           assistantdomain.RoleAssistant,
				State:          assistantdomain.MessageStatePending,
			}
			service := assistantdomain.NewService(
				repo,
				assistantdomain.WithTurnRunner(fakeTurnRunner{usage: turnUsage, err: tt.runnerErr}),
				assistantdomain.WithConfig(assistantdomain.Config{Enabled: true}),
			)
			sink := &recordingSink{}
			adapter := assistantwire.NewAssistantJobs(
				jobs.NewRunner(jobs.NewMemoryStore()),
				service,
				60,
				600,
				assistantwire.WithUsageSink(sink),
			)

			_, err := adapter.EnqueueTurn(context.Background(), testActor, 1, 3)
			require.NoError(t, err)

			require.Eventually(t, func() bool {
				return sink.turnCount() == 1
			}, 5*time.Second, 10*time.Millisecond, "the sink must hear the finished turn")

			sink.mu.Lock()
			got := sink.turns[0]
			sink.mu.Unlock()
			assert.Equal(t, tt.wantUsage, got)
			assert.Equal(t, 0, sink.applyCount())
		})
	}
}

func TestAssistantJobsTurnUsageSinkOnBudgetExpiry(t *testing.T) {
	turnUsage := jobs.TokenUsage{PromptTokens: 50, CompletionTokens: 25, TotalTokens: 75}

	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name: "success - a turn ended by budget expiry still reports on a live context",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			repo.conversations[1] = &assistantdomain.Conversation{ID: 1, OwnerID: testActor.UserID}
			repo.messages[3] = &assistantdomain.Message{
				ID:             3,
				ConversationID: 1,
				Role:           assistantdomain.RoleAssistant,
				State:          assistantdomain.MessageStatePending,
			}
			service := assistantdomain.NewService(
				repo,
				assistantdomain.WithTurnRunner(fakeTurnRunner{usage: turnUsage, block: true}),
				assistantdomain.WithConfig(assistantdomain.Config{Enabled: true}),
			)
			sink := &recordingSink{}
			adapter := assistantwire.NewAssistantJobs(
				jobs.NewRunner(jobs.NewMemoryStore()),
				service,
				1, // one-second turn budget: the blocking runner outlives it
				600,
				assistantwire.WithUsageSink(sink),
			)

			_, err := adapter.EnqueueTurn(context.Background(), testActor, 1, 3)
			require.NoError(t, err)

			require.Eventually(t, func() bool {
				return sink.turnCount() == 1
			}, 5*time.Second, 10*time.Millisecond, "the sink must hear the expired turn")

			sink.mu.Lock()
			got := sink.turns[0]
			ctxErr := sink.turnCtxErr
			sink.mu.Unlock()
			assert.Equal(t, turnUsage, got)
			assert.NoError(t, ctxErr, "the sink context must outlive the job budget so metering I/O works")
		})
	}
}
