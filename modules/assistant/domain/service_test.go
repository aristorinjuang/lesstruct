package assistant_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	assistanttools "github.com/aristorinjuang/lesstruct/modules/assistant/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	errBoom   = errors.New("boom")
	fixedNow  = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	streamNow = fixedNow
)

func newActor(userID int) assistantdomain.Actor {
	return assistantdomain.Actor{
		UserID:   userID,
		Username: fmt.Sprintf("user-%d", userID),
		Role:     "Admin",
	}
}

// cloneMessage copies a message including its trace and raw context.
func cloneMessage(msg *assistantdomain.Message) *assistantdomain.Message {
	if msg == nil {
		return nil
	}
	copied := *msg
	copied.Trace = slices.Clone(msg.Trace)
	copied.Context = slices.Clone(msg.Context)
	return &copied
}

// cloneConversation copies a conversation.
func cloneConversation(conv *assistantdomain.Conversation) *assistantdomain.Conversation {
	if conv == nil {
		return nil
	}
	copied := *conv
	return &copied
}

// cloneProposal copies a proposal including every raw JSON payload.
func cloneProposal(prop *assistantdomain.Proposal) *assistantdomain.Proposal {
	if prop == nil {
		return nil
	}
	copied := *prop
	copied.Changes = slices.Clone(prop.Changes)
	copied.Preview = slices.Clone(prop.Preview)
	copied.Arguments = slices.Clone(prop.Arguments)
	copied.Result = slices.Clone(prop.Result)
	copied.Undo = slices.Clone(prop.Undo)
	copied.Followups = slices.Clone(prop.Followups)
	return &copied
}

// cloneEvent copies an event including its payload.
func cloneEvent(event *assistantdomain.Event) *assistantdomain.Event {
	if event == nil {
		return nil
	}
	copied := *event
	copied.Payload = slices.Clone(event.Payload)
	return &copied
}

// cloneSiteBrief copies a site brief.
func cloneSiteBrief(brief *assistantdomain.SiteBrief) *assistantdomain.SiteBrief {
	if brief == nil {
		return nil
	}
	copied := *brief
	return &copied
}

// fakeRepo is an in-memory Repository with call-count failure injection:
// fail[name] = N makes the Nth call to that method return errBoom.
// forceNoTransition makes conditional proposal writes report a lost race.
// Like the SQL store, it copies values on the way in and out, so callers
// never share memory with the stored rows (see the Repository contract).
type fakeRepo struct {
	mu                sync.Mutex
	calls             map[string]int
	fail              map[string]int
	forceNoTransition bool
	// onUpdateMessageIfState runs (under mu) before the state check,
	// so a test can complete a message between StopTurn's read and
	// its conditional write.
	onUpdateMessageIfState func()
	convs                  map[int64]*assistantdomain.Conversation
	msgs                   map[int64]*assistantdomain.Message
	props                  map[int64]*assistantdomain.Proposal
	events                 []*assistantdomain.Event
	brief                  *assistantdomain.SiteBrief
	nextConvID             int64
	nextMsgID              int64
	nextPropID             int64
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{
		calls: map[string]int{},
		fail:  map[string]int{},
		convs: map[int64]*assistantdomain.Conversation{},
		msgs:  map[int64]*assistantdomain.Message{},
		props: map[int64]*assistantdomain.Proposal{},
	}
}

func (f *fakeRepo) shouldFail(name string) error {
	f.calls[name]++
	if target, ok := f.fail[name]; ok && f.calls[name] == target {
		return errBoom
	}
	return nil
}

func (f *fakeRepo) CreateConversation(_ context.Context, conv *assistantdomain.Conversation) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("createConversation"); err != nil {
		return err
	}
	f.nextConvID++
	conv.ID = f.nextConvID
	f.convs[conv.ID] = cloneConversation(conv)
	return nil
}

func (f *fakeRepo) ListConversations(_ context.Context, ownerID int) ([]*assistantdomain.Conversation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("listConversations"); err != nil {
		return nil, err
	}
	var out []*assistantdomain.Conversation
	for _, conv := range f.convs {
		if conv.OwnerID == ownerID {
			out = append(out, cloneConversation(conv))
		}
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].CreatedAt.After(out[i].CreatedAt) || (out[j].CreatedAt.Equal(out[i].CreatedAt) && out[j].ID > out[i].ID) {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out, nil
}

func (f *fakeRepo) ListConversationFlags(
	_ context.Context,
	ownerID int,
) ([]*assistantdomain.ConversationFlags, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("listConversationFlags"); err != nil {
		return nil, err
	}
	var out []*assistantdomain.ConversationFlags
	for _, conv := range f.convs {
		if conv.OwnerID != ownerID {
			continue
		}
		flag := &assistantdomain.ConversationFlags{ConversationID: conv.ID}
		for _, prop := range f.props {
			if prop.ConversationID != conv.ID {
				continue
			}
			if prop.State == assistantdomain.ProposalApplying {
				flag.Running = true
			}
			if prop.State == assistantdomain.ProposalProposed {
				flag.Pending = true
			}
		}
		for _, msg := range f.msgs {
			if msg.ConversationID == conv.ID && msg.Role == assistantdomain.RoleAssistant &&
				(msg.State == assistantdomain.MessageStatePending || msg.State == assistantdomain.MessageStateRunning) {
				flag.Running = true
			}
		}
		if flag.Running || flag.Pending {
			out = append(out, flag)
		}
	}
	return out, nil
}

func (f *fakeRepo) GetConversation(_ context.Context, id int64) (*assistantdomain.Conversation, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("getConversation"); err != nil {
		return nil, err
	}
	return cloneConversation(f.convs[id]), nil
}

func (f *fakeRepo) UpdateConversation(_ context.Context, conv *assistantdomain.Conversation) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("updateConversation"); err != nil {
		return err
	}
	f.convs[conv.ID] = cloneConversation(conv)
	return nil
}

func (f *fakeRepo) DeleteConversation(_ context.Context, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("deleteConversation"); err != nil {
		return err
	}
	delete(f.convs, id)
	for msgID, msg := range f.msgs {
		if msg.ConversationID == id {
			delete(f.msgs, msgID)
		}
	}
	for propID, prop := range f.props {
		if prop.ConversationID == id {
			delete(f.props, propID)
		}
	}
	return nil
}

func (f *fakeRepo) CreateMessage(_ context.Context, msg *assistantdomain.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("createMessage"); err != nil {
		return err
	}
	f.nextMsgID++
	msg.ID = f.nextMsgID
	f.msgs[msg.ID] = cloneMessage(msg)
	return nil
}

func (f *fakeRepo) GetMessage(_ context.Context, id int64) (*assistantdomain.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("getMessage"); err != nil {
		return nil, err
	}
	return cloneMessage(f.msgs[id]), nil
}

func (f *fakeRepo) UpdateMessage(ctx context.Context, msg *assistantdomain.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := f.shouldFail("updateMessage"); err != nil {
		return err
	}
	f.msgs[msg.ID] = cloneMessage(msg)
	return nil
}

func (f *fakeRepo) UpdateMessageIfState(ctx context.Context, msg *assistantdomain.Message, expectedState string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := f.shouldFail("updateMessageIfState"); err != nil {
		return false, err
	}
	if f.onUpdateMessageIfState != nil {
		f.onUpdateMessageIfState()
	}
	current := f.msgs[msg.ID]
	if current == nil || current.State != expectedState {
		return false, nil
	}
	f.msgs[msg.ID] = cloneMessage(msg)
	return true, nil
}

func (f *fakeRepo) ListMessages(_ context.Context, conversationID int64, limit int) ([]*assistantdomain.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("listMessages"); err != nil {
		return nil, err
	}
	var out []*assistantdomain.Message
	for _, msg := range f.msgs {
		if msg.ConversationID == conversationID {
			out = append(out, cloneMessage(msg))
		}
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].ID < out[i].ID {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

func (f *fakeRepo) ListMessagesBefore(_ context.Context, conversationID int64, beforeID int64, limit int) ([]*assistantdomain.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("listMessagesBefore"); err != nil {
		return nil, err
	}
	var out []*assistantdomain.Message
	for _, msg := range f.msgs {
		if msg.ConversationID == conversationID && (beforeID <= 0 || msg.ID < beforeID) {
			out = append(out, cloneMessage(msg))
		}
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].ID < out[i].ID {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	if limit > 0 && len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out, nil
}

func (f *fakeRepo) ListMessagesAfter(_ context.Context, conversationID int64, afterID int64) ([]*assistantdomain.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("listMessagesAfter"); err != nil {
		return nil, err
	}
	var out []*assistantdomain.Message
	for _, msg := range f.msgs {
		if msg.ConversationID == conversationID && msg.ID > afterID {
			out = append(out, cloneMessage(msg))
		}
	}
	return out, nil
}

func (f *fakeRepo) FindMessageByClientID(_ context.Context, conversationID int64, clientMessageID string) (*assistantdomain.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("findMessageByClientID"); err != nil {
		return nil, err
	}
	var best *assistantdomain.Message
	for _, msg := range f.msgs {
		if msg.ConversationID == conversationID && msg.ClientMessageID == clientMessageID {
			if best == nil || msg.ID < best.ID {
				best = msg
			}
		}
	}
	return cloneMessage(best), nil
}

func (f *fakeRepo) HasActiveTurn(_ context.Context, conversationID int64) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("hasActiveTurn"); err != nil {
		return false, err
	}
	for _, msg := range f.msgs {
		if msg.ConversationID == conversationID && msg.Role == assistantdomain.RoleAssistant &&
			(msg.State == assistantdomain.MessageStatePending || msg.State == assistantdomain.MessageStateRunning) {
			return true, nil
		}
	}
	return false, nil
}

func (f *fakeRepo) CreateProposal(_ context.Context, prop *assistantdomain.Proposal) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("createProposal"); err != nil {
		return err
	}
	f.nextPropID++
	prop.ID = f.nextPropID
	f.props[prop.ID] = cloneProposal(prop)
	return nil
}

func (f *fakeRepo) GetProposal(_ context.Context, id int64) (*assistantdomain.Proposal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("getProposal"); err != nil {
		return nil, err
	}
	return cloneProposal(f.props[id]), nil
}

func (f *fakeRepo) UpdateProposal(_ context.Context, prop *assistantdomain.Proposal) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("updateProposal"); err != nil {
		return err
	}
	f.props[prop.ID] = cloneProposal(prop)
	return nil
}

func (f *fakeRepo) UpdateProposalIfState(ctx context.Context, prop *assistantdomain.Proposal, expectedState string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := f.shouldFail("updateProposalIfState"); err != nil {
		return false, err
	}
	if f.forceNoTransition {
		return false, nil
	}
	current := f.props[prop.ID]
	if current == nil || current.State != expectedState {
		return false, nil
	}
	f.props[prop.ID] = cloneProposal(prop)
	return true, nil
}

func (f *fakeRepo) ListStuckMessages(_ context.Context) ([]*assistantdomain.Message, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("listStuckMessages"); err != nil {
		return nil, err
	}
	var out []*assistantdomain.Message
	for _, msg := range f.msgs {
		if msg.Role == assistantdomain.RoleAssistant &&
			(msg.State == assistantdomain.MessageStatePending || msg.State == assistantdomain.MessageStateRunning) {
			out = append(out, cloneMessage(msg))
		}
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].ID < out[i].ID {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out, nil
}

func (f *fakeRepo) ListApplyingProposals(_ context.Context) ([]*assistantdomain.Proposal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("listApplyingProposals"); err != nil {
		return nil, err
	}
	var out []*assistantdomain.Proposal
	for _, prop := range f.props {
		if prop.State == assistantdomain.ProposalApplying {
			out = append(out, cloneProposal(prop))
		}
	}
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j].ID < out[i].ID {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out, nil
}

func (f *fakeRepo) ListProposalsByOwner(_ context.Context, ownerID int) ([]*assistantdomain.Proposal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("listProposalsByOwner"); err != nil {
		return nil, err
	}
	var out []*assistantdomain.Proposal
	for _, prop := range f.props {
		if conv, ok := f.convs[prop.ConversationID]; ok && conv.OwnerID == ownerID {
			out = append(out, cloneProposal(prop))
		}
	}
	return out, nil
}

func (f *fakeRepo) AppendEvent(_ context.Context, event *assistantdomain.Event) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("appendEvent"); err != nil {
		return err
	}
	conv := f.convs[event.ConversationID]
	conv.LastSeq++
	event.Seq = conv.LastSeq
	f.events = append(f.events, cloneEvent(event))
	return nil
}

func (f *fakeRepo) ListEvents(_ context.Context, conversationID int64, afterSeq int64) ([]*assistantdomain.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("listEvents"); err != nil {
		return nil, err
	}
	var out []*assistantdomain.Event
	for _, event := range f.events {
		if event.ConversationID == conversationID && event.Seq > afterSeq {
			out = append(out, cloneEvent(event))
		}
	}
	return out, nil
}

func (f *fakeRepo) GetSiteBrief(_ context.Context) (*assistantdomain.SiteBrief, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("getSiteBrief"); err != nil {
		return nil, err
	}
	return cloneSiteBrief(f.brief), nil
}

func (f *fakeRepo) PutSiteBrief(_ context.Context, brief assistantdomain.SiteBrief, _ int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("putSiteBrief"); err != nil {
		return err
	}
	copy := brief
	f.brief = &copy
	return nil
}

func (f *fakeRepo) DeleteSiteBrief(_ context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("deleteSiteBrief"); err != nil {
		return err
	}
	f.brief = nil
	return nil
}

func (f *fakeRepo) CountTodayTokens(_ context.Context, dayStart time.Time) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("countTodayTokens"); err != nil {
		return 0, err
	}
	total := 0
	for _, msg := range f.msgs {
		if msg.Role == assistantdomain.RoleAssistant && !msg.CreatedAt.Before(dayStart) {
			total += msg.PromptTokens + msg.CompletionTokens
		}
	}
	return total, nil
}

func (f *fakeRepo) CountPendingProposals(_ context.Context, ownerID int) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("countPendingProposals"); err != nil {
		return 0, err
	}
	count := 0
	for _, prop := range f.props {
		if prop.State != assistantdomain.ProposalProposed {
			continue
		}
		if conv, ok := f.convs[prop.ConversationID]; ok && conv.OwnerID == ownerID && conv.Status != assistantdomain.ConversationArchived {
			count++
		}
	}
	return count, nil
}

func (f *fakeRepo) DeleteByUserID(_ context.Context, userID int) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.shouldFail("deleteByUserID"); err != nil {
		return err
	}
	for id, conv := range f.convs {
		if conv.OwnerID == userID {
			delete(f.convs, id)
		}
	}
	return nil
}

// stubRunner runs a scripted turn function and records its input.
type stubRunner struct {
	run   func(ctx context.Context, input assistantdomain.TurnInput, onDelta func(string)) (assistantdomain.TurnOutcome, error)
	input assistantdomain.TurnInput
}

func (r *stubRunner) RunTurn(ctx context.Context, input assistantdomain.TurnInput, onDelta func(string)) (assistantdomain.TurnOutcome, error) {
	r.input = input
	return r.run(ctx, input, onDelta)
}

// stubCatalog is a recording Catalog stub.
type stubCatalog struct {
	descriptors []assistantdomain.ToolDescriptor
	plan        func(name string, args json.RawMessage) (assistantdomain.PlannedChange, error)
	fingerprint func(proposal assistantdomain.Proposal) (string, error)
	apply       func(proposal assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error)
	// reportStage, when set, is reported through jobs.Report during apply.
	reportStage string
	undo        func(proposal assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error)
	followUp    func(proposal assistantdomain.Proposal, action string) (assistantdomain.ApplyOutcome, error)
	// undoCtx and followUpCtx record the context the tool call rode,
	// so a test can prove it survived the caller's cancellation.
	undoCtx     context.Context
	followUpCtx context.Context
}

func (c *stubCatalog) Descriptors() []assistantdomain.ToolDescriptor {
	return c.descriptors
}

func (c *stubCatalog) Descriptor(name string) (assistantdomain.ToolDescriptor, bool) {
	for _, d := range c.descriptors {
		if d.Name == name {
			return d, true
		}
	}
	return assistantdomain.ToolDescriptor{}, false
}

func (c *stubCatalog) RunRead(_ context.Context, _ assistantdomain.Actor, _ string, _ json.RawMessage) (json.RawMessage, error) {
	return nil, nil
}

func (c *stubCatalog) PlanChange(_ context.Context, _ assistantdomain.Actor, name string, args json.RawMessage) (assistantdomain.PlannedChange, error) {
	return c.plan(name, args)
}

func (c *stubCatalog) CurrentFingerprint(_ context.Context, _ assistantdomain.Actor, proposal assistantdomain.Proposal) (string, error) {
	return c.fingerprint(proposal)
}

func (c *stubCatalog) ApplyChange(ctx context.Context, _ assistantdomain.Actor, proposal assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
	if c.reportStage != "" {
		jobs.Report(ctx, c.reportStage, 0)
	}
	return c.apply(proposal)
}

func (c *stubCatalog) UndoChange(ctx context.Context, _ assistantdomain.Actor, proposal assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
	c.undoCtx = ctx
	return c.undo(proposal)
}

func (c *stubCatalog) ApplyFollowUp(ctx context.Context, _ assistantdomain.Actor, proposal assistantdomain.Proposal, action string) (assistantdomain.ApplyOutcome, error) {
	c.followUpCtx = ctx
	return c.followUp(proposal, action)
}

// stubPluginPort is a minimal tools.PluginPort for the real catalog.
type stubPluginPort struct{}

func (stubPluginPort) List(_ context.Context) ([]assistanttools.PluginInfo, error) {
	return nil, nil
}

func (stubPluginPort) Get(_ context.Context, _ string) (assistanttools.PluginInfo, error) {
	return assistanttools.PluginInfo{}, nil
}

func (stubPluginPort) Built(_ context.Context, _ string) (bool, error) { return false, nil }

func (stubPluginPort) ValidateBrief(_ context.Context, _ assistanttools.PluginBrief) error {
	return nil
}

func (stubPluginPort) Generate(_ context.Context, _ assistantdomain.Actor, _ assistanttools.PluginBrief) (assistanttools.PluginInfo, error) {
	return assistanttools.PluginInfo{}, nil
}

func (stubPluginPort) Revise(_ context.Context, _ assistantdomain.Actor, _ string, _ []string) (assistanttools.PluginInfo, error) {
	return assistanttools.PluginInfo{}, nil
}

func (stubPluginPort) RestoreRevision(_ context.Context, _ string, _ int) (assistanttools.PluginInfo, error) {
	return assistanttools.PluginInfo{}, nil
}

func (stubPluginPort) Delete(_ context.Context, _ string) error { return nil }

// stubPublisher records published events.
type stubPublisher struct {
	mu     sync.Mutex
	events []assistantdomain.Event
}

func (p *stubPublisher) Publish(event assistantdomain.Event) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, event)
}

// stubLogger records formatted log lines.
type stubLogger struct {
	mu    sync.Mutex
	lines []string
}

func (l *stubLogger) Info(format string, args ...any) {
	l.record(format, args...)
}

func (l *stubLogger) Error(format string, args ...any) {
	l.record(format, args...)
}

func (l *stubLogger) record(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

func (l *stubLogger) joined() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Join(l.lines, "\n")
}

func seedConversation(repo *fakeRepo, ownerID int, title string) *assistantdomain.Conversation {
	conv := &assistantdomain.Conversation{
		OwnerID:       ownerID,
		Title:         title,
		Status:        assistantdomain.ConversationActive,
		CreatedAt:     fixedNow,
		UpdatedAt:     fixedNow,
		LastMessageAt: fixedNow,
	}
	_ = repo.CreateConversation(context.Background(), conv)
	return conv
}

func seedMessage(repo *fakeRepo, convID int64, role string, state string, text string) *assistantdomain.Message {
	msg := &assistantdomain.Message{
		ConversationID: convID,
		Role:           role,
		State:          state,
		Text:           text,
		CreatedAt:      fixedNow,
	}
	_ = repo.CreateMessage(context.Background(), msg)
	return msg
}

func seedProposal(repo *fakeRepo, convID int64, state string) *assistantdomain.Proposal {
	prop := &assistantdomain.Proposal{
		ConversationID: convID,
		Kind:           "theme.generate",
		Title:          "Create theme",
		State:          state,
		Arguments:      json.RawMessage(`{"name":"candle-shop"}`),
		Fingerprint:    "theme:candle-shop:new",
		CreatedAt:      fixedNow,
	}
	_ = repo.CreateProposal(context.Background(), prop)
	return prop
}

func plainRunner(text string) *stubRunner {
	return &stubRunner{
		run: func(_ context.Context, _ assistantdomain.TurnInput, _ func(string)) (assistantdomain.TurnOutcome, error) {
			return assistantdomain.TurnOutcome{
				Text:             text,
				PromptTokens:     11,
				CompletionTokens: 7,
			}, nil
		},
	}
}

func changeCatalog() *stubCatalog {
	return &stubCatalog{
		descriptors: []assistantdomain.ToolDescriptor{
			{Name: "theme.generate", Kind: "change", Risk: assistantdomain.RiskMedium},
			{Name: "site.summary", Kind: "read"},
		},
		plan: func(_ string, _ json.RawMessage) (assistantdomain.PlannedChange, error) {
			return assistantdomain.PlannedChange{
				Kind:        "theme.generate",
				Title:       "Create theme Candle Shop",
				Risk:        assistantdomain.RiskMedium,
				Fingerprint: "theme:candle-shop:new",
				Changes:     json.RawMessage(`[{"action":"create"}]`),
			}, nil
		},
		fingerprint: func(proposal assistantdomain.Proposal) (string, error) {
			return proposal.Fingerprint, nil
		},
		apply: func(_ assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
			return assistantdomain.ApplyOutcome{
				Label:  "Theme ready",
				Result: json.RawMessage(`{"theme":"candle-shop"}`),
				Undo:   json.RawMessage(`{"action":"delete","theme":"candle-shop"}`),
			}, nil
		},
		undo: func(_ assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
			return assistantdomain.ApplyOutcome{Label: "Undone"}, nil
		},
		followUp: func(_ assistantdomain.Proposal, _ string) (assistantdomain.ApplyOutcome, error) {
			return assistantdomain.ApplyOutcome{
				Label:  "Theme Candle Shop is live",
				Result: json.RawMessage(`{"theme":"candle-shop"}`),
				Undo:   json.RawMessage(`{"previous":""}`),
			}, nil
		},
	}
}

func newService(repo *fakeRepo, opts ...assistantdomain.Option) *assistantdomain.Service {
	base := []assistantdomain.Option{
		assistantdomain.WithClock(func() time.Time { return fixedNow }),
	}
	return assistantdomain.NewService(repo, append(base, opts...)...)
}

func TestConfigEffectiveValues(t *testing.T) {
	tests := []struct {
		name    string
		cfg     assistantdomain.Config
		wantCtx int
		wantMax int
	}{
		{
			name:    "success - defaults when unset",
			cfg:     assistantdomain.Config{},
			wantCtx: assistantdomain.DefaultMaxContextMessages,
			wantMax: assistantdomain.DefaultMaxConversationsPerUser,
		},
		{
			name: "success - configured values win",
			cfg: assistantdomain.Config{
				MaxContextMessages:      5,
				MaxConversationsPerUser: 2,
			},
			wantCtx: 5,
			wantMax: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.wantCtx, tt.cfg.EffectiveMaxContextMessages())
			assert.Equal(t, tt.wantMax, tt.cfg.EffectiveMaxConversationsPerUser())
			assert.True(t, assistantdomain.SiteBrief{}.IsZero())
			assert.False(t, assistantdomain.SiteBrief{Business: "Candles"}.IsZero())
		})
	}
}

func TestServiceStatus(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(repo *fakeRepo)
		opts    []assistantdomain.Option
		wantErr bool
		check   func(t *testing.T, status assistantdomain.Status)
	}{
		{
			name: "success - reports counts and defaults",
			setup: func(repo *fakeRepo) {
				conv := seedConversation(repo, 1, "One")
				seedProposal(repo, conv.ID, assistantdomain.ProposalProposed)
				msg := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStateComplete, "hi")
				repo.msgs[msg.ID].PromptTokens = 30
				repo.msgs[msg.ID].CompletionTokens = 12
				repo.brief = &assistantdomain.SiteBrief{Business: "Candles"}
			},
			check: func(t *testing.T, status assistantdomain.Status) {
				assert.True(t, status.Enabled)
				assert.Equal(t, 42, status.TodayTokens)
				assert.Equal(t, 1, status.PendingProposals)
				assert.True(t, status.HasSiteBrief)
				assert.Equal(t, assistantdomain.DefaultMaxContextMessages, status.MaxContextMessages)
			},
		},
		{
			name:    "error - today tokens fail",
			setup:   func(repo *fakeRepo) { repo.fail["countTodayTokens"] = 1 },
			wantErr: true,
		},
		{
			name:    "error - pending count fails",
			setup:   func(repo *fakeRepo) { repo.fail["countPendingProposals"] = 1 },
			wantErr: true,
		},
		{
			name:    "error - brief lookup fails",
			setup:   func(repo *fakeRepo) { repo.fail["getSiteBrief"] = 1 },
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			tt.setup(repo)
			pub := &stubPublisher{}
			opts := append([]assistantdomain.Option{assistantdomain.WithPublisher(pub)}, tt.opts...)
			service := newService(repo, opts...)
			status, err := service.Status(context.Background(), newActor(1))
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			tt.check(t, status)
		})
	}
}

func TestServiceCreateConversation(t *testing.T) {
	tests := []struct {
		name      string
		title     string
		setup     func(repo *fakeRepo)
		opts      []assistantdomain.Option
		wantErr   bool
		wantErrIs error
		check     func(t *testing.T, repo *fakeRepo, conv *assistantdomain.Conversation)
	}{
		{
			name:  "success - creates with default title",
			title: "",
			check: func(t *testing.T, _ *fakeRepo, conv *assistantdomain.Conversation) {
				assert.Equal(t, assistantdomain.DefaultConversationTitle, conv.Title)
				assert.Equal(t, assistantdomain.ConversationActive, conv.Status)
			},
		},
		{
			name:      "error - title too long",
			title:     strings.Repeat("x", assistantdomain.MaxTitleChars+1),
			wantErr:   true,
			wantErrIs: assistantdomain.ErrInvalidRequest,
		},
		{
			name:    "error - create fails",
			title:   "Hi",
			setup:   func(repo *fakeRepo) { repo.fail["createConversation"] = 1 },
			wantErr: true,
		},
		{
			name:  "success - archives oldest beyond cap",
			title: "Newest",
			setup: func(repo *fakeRepo) {
				for i := range 2 {
					conv := seedConversation(repo, 1, "Old")
					repo.convs[conv.ID].CreatedAt = fixedNow.Add(time.Duration(-24*(i+1)) * time.Hour)
				}
				archived := seedConversation(repo, 1, "Already archived")
				repo.convs[archived.ID].Status = assistantdomain.ConversationArchived
			},
			opts: []assistantdomain.Option{
				assistantdomain.WithConfig(assistantdomain.Config{Enabled: true, MaxConversationsPerUser: 2}),
			},
			check: func(t *testing.T, repo *fakeRepo, conv *assistantdomain.Conversation) {
				assert.Equal(t, "Newest", conv.Title)
				active := 0
				for _, item := range repo.convs {
					if item.Status == assistantdomain.ConversationActive {
						active++
					}
				}
				assert.Equal(t, 2, active)
			},
		},
		{
			name:  "success - skips archiving a thread with a waiting proposal beyond cap",
			title: "Newest",
			setup: func(repo *fakeRepo) {
				old := seedConversation(repo, 1, "Waiting")
				repo.convs[old.ID].CreatedAt = fixedNow.Add(-24 * time.Hour)
				seedProposal(repo, old.ID, assistantdomain.ProposalProposed)
			},
			opts: []assistantdomain.Option{
				assistantdomain.WithConfig(assistantdomain.Config{Enabled: true, MaxConversationsPerUser: 1}),
			},
			check: func(t *testing.T, repo *fakeRepo, _ *assistantdomain.Conversation) {
				active := 0
				for _, item := range repo.convs {
					if item.Status == assistantdomain.ConversationActive {
						active++
					}
				}
				assert.Equal(t, 2, active)
			},
		},
		{
			name:  "success - skips archiving a thread with a running turn beyond cap",
			title: "Newest",
			setup: func(repo *fakeRepo) {
				old := seedConversation(repo, 1, "Running")
				repo.convs[old.ID].CreatedAt = fixedNow.Add(-24 * time.Hour)
				seedMessage(repo, old.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStateRunning, "")
			},
			opts: []assistantdomain.Option{
				assistantdomain.WithConfig(assistantdomain.Config{Enabled: true, MaxConversationsPerUser: 1}),
			},
			check: func(t *testing.T, repo *fakeRepo, _ *assistantdomain.Conversation) {
				active := 0
				for _, item := range repo.convs {
					if item.Status == assistantdomain.ConversationActive {
						active++
					}
				}
				assert.Equal(t, 2, active)
			},
		},
		{
			name:  "error - archive flags fail",
			title: "Hi",
			setup: func(repo *fakeRepo) {
				seedConversation(repo, 1, "Old")
				repo.fail["listConversationFlags"] = 1
			},
			opts: []assistantdomain.Option{
				assistantdomain.WithConfig(assistantdomain.Config{Enabled: true, MaxConversationsPerUser: 1}),
			},
			wantErr: true,
		},
		{
			name:    "error - archive list fails",
			title:   "Hi",
			setup:   func(repo *fakeRepo) { repo.fail["listConversations"] = 1 },
			wantErr: true,
		},
		{
			name:  "error - archive update fails",
			title: "Hi",
			setup: func(repo *fakeRepo) {
				for range 2 {
					seedConversation(repo, 1, "Old")
				}
				repo.fail["updateConversation"] = 1
			},
			opts: []assistantdomain.Option{
				assistantdomain.WithConfig(assistantdomain.Config{Enabled: true, MaxConversationsPerUser: 1}),
			},
			wantErr: true,
		},
		{
			name:  "success - event append failure still creates",
			title: "Hi",
			setup: func(repo *fakeRepo) { repo.fail["appendEvent"] = 1 },
			check: func(t *testing.T, _ *fakeRepo, conv *assistantdomain.Conversation) {
				assert.Equal(t, "Hi", conv.Title)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			if tt.setup != nil {
				tt.setup(repo)
			}
			service := newService(repo, append(tt.opts, assistantdomain.WithPublisher(&stubPublisher{}))...)
			conv, err := service.CreateConversation(context.Background(), newActor(1), tt.title)
			if tt.wantErr {
				require.Error(t, err)
				if tt.wantErrIs != nil {
					assert.ErrorIs(t, err, tt.wantErrIs)
				}
				return
			}
			require.NoError(t, err)
			require.NotNil(t, conv)
			if tt.check != nil {
				tt.check(t, repo, conv)
			}
		})
	}
}

func TestServiceConversations(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(repo *fakeRepo) int64
		run     func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error
		wantErr bool
	}{
		{
			name: "success - list returns own only",
			setup: func(repo *fakeRepo) int64 {
				seedConversation(repo, 1, "Mine")
				seedConversation(repo, 2, "Theirs")
				return 0
			},
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, _ int64) error {
				convs, err := service.ListConversations(context.Background(), actor)
				if err == nil {
					assert.Len(t, convs, 1)
				}
				return err
			},
		},
		{
			name:  "success - list empty returns empty slice",
			setup: func(repo *fakeRepo) int64 { return 0 },
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, _ int64) error {
				convs, err := service.ListConversations(context.Background(), actor)
				if err == nil {
					assert.NotNil(t, convs)
					assert.Len(t, convs, 0)
				}
				return err
			},
		},
		{
			name:    "error - list fails",
			setup:   func(repo *fakeRepo) int64 { repo.fail["listConversations"] = 1; return 0 },
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, _ int64) error {
				_, err := service.ListConversations(context.Background(), actor)
				return err
			},
		},
		{
			name: "success - list flags running and pending threads",
			setup: func(repo *fakeRepo) int64 {
				mine := seedConversation(repo, 1, "Mine")
				idle := seedConversation(repo, 1, "Idle")
				theirs := seedConversation(repo, 2, "Theirs")
				seedMessage(repo, mine.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStateRunning, "")
				seedProposal(repo, mine.ID, assistantdomain.ProposalProposed)
				seedProposal(repo, idle.ID, assistantdomain.ProposalApplying)
				seedMessage(repo, theirs.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStateRunning, "")
				return mine.ID
			},
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				convs, err := service.ListConversations(context.Background(), actor)
				if err == nil {
					assert.Len(t, convs, 2)
					for _, conv := range convs {
						if conv.ID == convID {
							assert.Equal(t, true, conv.Running)
							assert.Equal(t, true, conv.Pending)
						} else {
							assert.Equal(t, true, conv.Running)
							assert.Equal(t, false, conv.Pending)
						}
					}
				}
				return err
			},
		},
		{
			name: "error - list conversation flags fail",
			setup: func(repo *fakeRepo) int64 {
				repo.fail["listConversationFlags"] = 1
				return seedConversation(repo, 1, "Mine").ID
			},
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, _ int64) error {
				_, err := service.ListConversations(context.Background(), actor)
				return err
			},
		},
		{
			name: "success - get detail filters proposals",
			setup: func(repo *fakeRepo) int64 {
				mine := seedConversation(repo, 1, "Mine")
				theirs := seedConversation(repo, 2, "Theirs")
				seedProposal(repo, mine.ID, assistantdomain.ProposalProposed)
				seedProposal(repo, theirs.ID, assistantdomain.ProposalProposed)
				seedMessage(repo, mine.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				return mine.ID
			},
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				detail, err := service.GetConversation(context.Background(), actor, convID, 0)
				if err == nil {
					assert.Len(t, detail.Messages, 1)
					assert.Len(t, detail.Proposals, 1)
				}
				return err
			},
		},
		{
			name: "success - get detail without messages returns empty slice",
			setup: func(repo *fakeRepo) int64 {
				return seedConversation(repo, 1, "Mine").ID
			},
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				detail, err := service.GetConversation(context.Background(), actor, convID, 0)
				if err == nil {
					assert.NotNil(t, detail.Messages)
					assert.Len(t, detail.Messages, 0)
				}
				return err
			},
		},
		{
			name: "success - get detail returns newest page with has more",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Mine")
				for range assistantdomain.DetailMessagePageSize + 5 {
					seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				}
				return conv.ID
			},
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				detail, err := service.GetConversation(context.Background(), actor, convID, 0)
				if err == nil {
					assert.Len(t, detail.Messages, assistantdomain.DetailMessagePageSize)
					assert.True(t, detail.HasMore)
					assert.Equal(t, int64(6), detail.Messages[0].ID)
					assert.Equal(t, int64(assistantdomain.DetailMessagePageSize+5), detail.Messages[len(detail.Messages)-1].ID)
				}
				return err
			},
		},
		{
			name: "success - get detail before returns the earlier page",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Mine")
				for range assistantdomain.DetailMessagePageSize + 5 {
					seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				}
				return conv.ID
			},
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				detail, err := service.GetConversation(context.Background(), actor, convID, 6)
				if err == nil {
					assert.Len(t, detail.Messages, 5)
					assert.False(t, detail.HasMore)
					assert.Equal(t, int64(1), detail.Messages[0].ID)
					assert.Equal(t, int64(5), detail.Messages[len(detail.Messages)-1].ID)
				}
				return err
			},
		},
		{
			name:    "error - get detail negative before",
			setup:   func(repo *fakeRepo) int64 { return seedConversation(repo, 1, "Mine").ID },
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				_, err := service.GetConversation(context.Background(), actor, convID, -1)
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				return err
			},
		},
		{
			name:    "error - get conversation repo fails",
			setup:   func(repo *fakeRepo) int64 { repo.fail["getConversation"] = 1; return 1 },
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				_, err := service.GetConversation(context.Background(), actor, convID, 0)
				return err
			},
		},
		{
			name:    "error - get other owner conversation",
			setup:   func(repo *fakeRepo) int64 { return seedConversation(repo, 2, "Theirs").ID },
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				_, err := service.GetConversation(context.Background(), actor, convID, 0)
				return err
			},
		},
		{
			name: "error - get detail messages fail",
			setup: func(repo *fakeRepo) int64 {
				repo.fail["listMessagesBefore"] = 1
				return seedConversation(repo, 1, "Mine").ID
			},
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				_, err := service.GetConversation(context.Background(), actor, convID, 0)
				return err
			},
		},
		{
			name: "error - get detail proposals fail",
			setup: func(repo *fakeRepo) int64 {
				repo.fail["listProposalsByOwner"] = 1
				return seedConversation(repo, 1, "Mine").ID
			},
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				_, err := service.GetConversation(context.Background(), actor, convID, 0)
				return err
			},
		},
		{
			name:  "success - update title and status",
			setup: func(repo *fakeRepo) int64 { return seedConversation(repo, 1, "Old").ID },
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				conv, err := service.UpdateConversation(context.Background(), actor, convID, "New", assistantdomain.ConversationArchived)
				if err == nil {
					assert.Equal(t, "New", conv.Title)
					assert.Equal(t, assistantdomain.ConversationArchived, conv.Status)
				}
				return err
			},
		},
		{
			name:  "success - update with empty fields keeps values",
			setup: func(repo *fakeRepo) int64 { return seedConversation(repo, 1, "Keep").ID },
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				conv, err := service.UpdateConversation(context.Background(), actor, convID, "", "")
				if err == nil {
					assert.Equal(t, "Keep", conv.Title)
				}
				return err
			},
		},
		{
			name:    "error - update other owner conversation",
			setup:   func(repo *fakeRepo) int64 { return seedConversation(repo, 2, "Theirs").ID },
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				_, err := service.UpdateConversation(context.Background(), actor, convID, "New", "")
				return err
			},
		},
		{
			name:    "error - update bad status",
			setup:   func(repo *fakeRepo) int64 { return seedConversation(repo, 1, "Old").ID },
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				_, err := service.UpdateConversation(context.Background(), actor, convID, "", "bogus")
				return err
			},
		},
		{
			name:    "error - update title too long",
			setup:   func(repo *fakeRepo) int64 { return seedConversation(repo, 1, "Old").ID },
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				_, err := service.UpdateConversation(context.Background(), actor, convID, strings.Repeat("x", assistantdomain.MaxTitleChars+1), "")
				return err
			},
		},
		{
			name: "error - update save fails",
			setup: func(repo *fakeRepo) int64 {
				repo.fail["updateConversation"] = 1
				return seedConversation(repo, 1, "Old").ID
			},
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				_, err := service.UpdateConversation(context.Background(), actor, convID, "New", "")
				return err
			},
		},
		{
			name:  "success - delete conversation",
			setup: func(repo *fakeRepo) int64 { return seedConversation(repo, 1, "Old").ID },
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				return service.DeleteConversation(context.Background(), actor, convID)
			},
		},
		{
			name: "error - delete repo fails",
			setup: func(repo *fakeRepo) int64 {
				repo.fail["deleteConversation"] = 1
				return seedConversation(repo, 1, "Old").ID
			},
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				return service.DeleteConversation(context.Background(), actor, convID)
			},
		},
		{
			name:    "error - delete other owner conversation",
			setup:   func(repo *fakeRepo) int64 { return seedConversation(repo, 2, "Theirs").ID },
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				return service.DeleteConversation(context.Background(), actor, convID)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			convID := tt.setup(repo)
			service := newService(repo, assistantdomain.WithPublisher(&stubPublisher{}))
			err := tt.run(service, newActor(1), convID)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestServiceStartTurn(t *testing.T) {
	tests := []struct {
		name        string
		setup       func(repo *fakeRepo) int64
		opts        []assistantdomain.Option
		text        string
		pageContext string
		clientID    string
		wantErr     bool
		check       func(t *testing.T, repo *fakeRepo, assistant *assistantdomain.Message, owner *assistantdomain.Message)
	}{
		{
			name:  "success - stores owner and pending assistant",
			setup: func(repo *fakeRepo) int64 { return seedConversation(repo, 1, "Chat").ID },
			text:  "make me a theme",
			check: func(t *testing.T, _ *fakeRepo, assistant *assistantdomain.Message, owner *assistantdomain.Message) {
				assert.Equal(t, assistantdomain.MessageStatePending, assistant.State)
				assert.Equal(t, owner.ID+1, assistant.ID)
			},
		},
		{
			name:    "error - other owner conversation",
			setup:   func(repo *fakeRepo) int64 { return seedConversation(repo, 2, "Theirs").ID },
			text:    "hi",
			wantErr: true,
		},
		{
			name:    "error - empty text",
			setup:   func(repo *fakeRepo) int64 { return seedConversation(repo, 1, "Chat").ID },
			text:    "   ",
			wantErr: true,
		},
		{
			name:        "error - page context too long",
			setup:       func(repo *fakeRepo) int64 { return seedConversation(repo, 1, "Chat").ID },
			text:        "hi",
			pageContext: strings.Repeat("p", assistantdomain.MaxPageContextChars+1),
			wantErr:     true,
		},
		{
			name:     "error - client message id too long",
			setup:    func(repo *fakeRepo) int64 { return seedConversation(repo, 1, "Chat").ID },
			text:     "hi",
			clientID: strings.Repeat("c", assistantdomain.MaxClientMessageIDChars+1),
			wantErr:  true,
		},
		{
			name:    "error - text too long",
			setup:   func(repo *fakeRepo) int64 { return seedConversation(repo, 1, "Chat").ID },
			text:    strings.Repeat("x", assistantdomain.MaxMessageChars+1),
			wantErr: true,
		},
		{
			name: "success - repeated client id returns earlier turn",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				owner := seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hi")
				repo.msgs[owner.ID].ClientMessageID = "abc"
				seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStateComplete, "hello")
				return conv.ID
			},
			text:     "hi again",
			clientID: "abc",
			check: func(t *testing.T, _ *fakeRepo, assistant *assistantdomain.Message, owner *assistantdomain.Message) {
				assert.Equal(t, "hi", owner.Text)
				assert.Equal(t, "hello", assistant.Text)
			},
		},
		{
			name: "success - repeated client id without assistant creates a new assistant message",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				owner := seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hi")
				repo.msgs[owner.ID].ClientMessageID = "abc"
				return conv.ID
			},
			text:     "hi again",
			clientID: "abc",
			check: func(t *testing.T, repo *fakeRepo, assistant *assistantdomain.Message, owner *assistantdomain.Message) {
				assert.Equal(t, "hi", owner.Text)
				assert.Equal(t, assistantdomain.MessageStatePending, assistant.State)
				assert.Greater(t, assistant.ID, owner.ID)
				// No duplicate owner row for the retried client id.
				assert.Len(t, repo.msgs, 2)
			},
		},
		{
			name: "error - client id lookup fails",
			setup: func(repo *fakeRepo) int64 {
				repo.fail["findMessageByClientID"] = 1
				return seedConversation(repo, 1, "Chat").ID
			},
			text:     "hi",
			clientID: "abc",
			wantErr:  true,
		},
		{
			name: "error - dedupe assistant lookup fails",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				owner := seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hi")
				repo.msgs[owner.ID].ClientMessageID = "abc"
				repo.fail["listMessagesAfter"] = 1
				return conv.ID
			},
			text:     "hi again",
			clientID: "abc",
			wantErr:  true,
		},
		{
			name: "error - daily cap spent",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				msg := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStateComplete, "done")
				repo.msgs[msg.ID].PromptTokens = 100
				return conv.ID
			},
			opts: []assistantdomain.Option{
				assistantdomain.WithConfig(assistantdomain.Config{Enabled: true, DailyTokens: 100}),
			},
			text:    "hi",
			wantErr: true,
		},
		{
			name: "error - daily count fails",
			setup: func(repo *fakeRepo) int64 {
				repo.fail["countTodayTokens"] = 1
				return seedConversation(repo, 1, "Chat").ID
			},
			opts: []assistantdomain.Option{
				assistantdomain.WithConfig(assistantdomain.Config{Enabled: true, DailyTokens: 100}),
			},
			text:    "hi",
			wantErr: true,
		},
		{
			name: "error - second active turn refused",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStateRunning, "")
				return conv.ID
			},
			text:    "hi",
			wantErr: true,
		},
		{
			name: "error - active turn check fails",
			setup: func(repo *fakeRepo) int64 {
				repo.fail["hasActiveTurn"] = 1
				return seedConversation(repo, 1, "Chat").ID
			},
			text:    "hi",
			wantErr: true,
		},
		{
			name: "error - owner store fails",
			setup: func(repo *fakeRepo) int64 {
				repo.fail["createMessage"] = 1
				return seedConversation(repo, 1, "Chat").ID
			},
			text:    "hi",
			wantErr: true,
		},
		{
			name: "error - assistant store fails",
			setup: func(repo *fakeRepo) int64 {
				repo.fail["createMessage"] = 2
				return seedConversation(repo, 1, "Chat").ID
			},
			text:    "hi",
			wantErr: true,
		},
		{
			name: "error - conversation touch fails",
			setup: func(repo *fakeRepo) int64 {
				repo.fail["updateConversation"] = 1
				return seedConversation(repo, 1, "Chat").ID
			},
			text:    "hi",
			wantErr: true,
			check: func(t *testing.T, repo *fakeRepo, _ *assistantdomain.Message, _ *assistantdomain.Message) {
				// Both messages were stored before the touch failed,
				// so the pending assistant row must be failed
				// best-effort instead of wedging the thread.
				var failed *assistantdomain.Message
				for _, msg := range repo.msgs {
					if msg.Role == assistantdomain.RoleAssistant {
						failed = msg
					}
				}
				require.NotNil(t, failed)
				assert.Equal(t, assistantdomain.MessageStateFailed, failed.State)
				assert.Equal(t, assistantdomain.ErrorCodeTurnFailed, failed.ErrorCode)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			convID := tt.setup(repo)
			service := newService(repo, append(tt.opts, assistantdomain.WithPublisher(&stubPublisher{}))...)
			assistant, owner, _, err := service.StartTurn(context.Background(), newActor(1), convID, tt.text, tt.pageContext, tt.clientID)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			if tt.check != nil {
				tt.check(t, repo, assistant, owner)
			}
		})
	}
}

func TestServiceStartTurnDerivesTitle(t *testing.T) {
	tests := []struct {
		name      string
		setup     func(repo *fakeRepo) int64
		text      string
		wantTitle string
		wantErr   bool
	}{
		{
			name: "success - default title becomes first owner message cut at 48 runes",
			setup: func(repo *fakeRepo) int64 {
				return seedConversation(repo, 1, assistantdomain.DefaultConversationTitle).ID
			},
			text:      strings.Repeat("é", 60),
			wantTitle: strings.Repeat("é", 48),
		},
		{
			name: "success - prior owner message keeps the default title",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, assistantdomain.DefaultConversationTitle)
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "first")
				return conv.ID
			},
			text:      "second message",
			wantTitle: assistantdomain.DefaultConversationTitle,
		},
		{
			name: "success - custom title is unchanged",
			setup: func(repo *fakeRepo) int64 {
				return seedConversation(repo, 1, "Chat").ID
			},
			text:      "hi",
			wantTitle: "Chat",
		},
		{
			name: "error - prior messages lookup fails",
			setup: func(repo *fakeRepo) int64 {
				repo.fail["listMessagesAfter"] = 1
				return seedConversation(repo, 1, assistantdomain.DefaultConversationTitle).ID
			},
			text:    "hi",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			convID := tt.setup(repo)
			service := newService(repo, assistantdomain.WithPublisher(&stubPublisher{}))
			_, _, _, err := service.StartTurn(context.Background(), newActor(1), convID, tt.text, "", "")
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantTitle, repo.convs[convID].Title)
		})
	}
}

func TestServiceRunTurn(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(repo *fakeRepo) (int64, int64)
		runner  *stubRunner
		catalog *stubCatalog
		now     func() time.Time
		wantErr bool
		check   func(t *testing.T, repo *fakeRepo, runner *stubRunner)
	}{
		{
			name: "success - plain answer completes",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				return conv.ID, assistant.ID
			},
			runner: plainRunner("Here is your answer"),
			check: func(t *testing.T, repo *fakeRepo, runner *stubRunner) {
				msg := repo.msgs[runner.input.AssistantMessageID]
				assert.Equal(t, assistantdomain.MessageStateComplete, msg.State)
				assert.Equal(t, "Here is your answer", msg.Text)
				assert.Equal(t, 11, msg.PromptTokens)
				assert.Equal(t, "hello", runner.input.Text)
			},
		},
		{
			name: "success - change action becomes proposal",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "make a theme")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				return conv.ID, assistant.ID
			},
			runner: &stubRunner{run: func(_ context.Context, _ assistantdomain.TurnInput, _ func(string)) (assistantdomain.TurnOutcome, error) {
				return assistantdomain.TurnOutcome{
					Text: "I will create that theme.",
					Action: &assistantdomain.Action{
						Tool:      "theme.generate",
						Arguments: json.RawMessage(`{"name":"candle-shop"}`),
					},
				}, nil
			}},
			catalog: changeCatalog(),
			check: func(t *testing.T, repo *fakeRepo, _ *stubRunner) {
				assert.Len(t, repo.props, 1)
				for _, prop := range repo.props {
					assert.Equal(t, assistantdomain.ProposalProposed, prop.State)
					assert.Equal(t, "theme:candle-shop:new", prop.Fingerprint)
				}
			},
		},
		{
			name: "success - failed plan keeps a note in the reply",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "make a theme")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				return conv.ID, assistant.ID
			},
			runner: &stubRunner{run: func(_ context.Context, _ assistantdomain.TurnInput, _ func(string)) (assistantdomain.TurnOutcome, error) {
				return assistantdomain.TurnOutcome{
					Text:   "I will create that theme.",
					Action: &assistantdomain.Action{Tool: "theme.generate", Arguments: json.RawMessage(`{}`)},
				}, nil
			}},
			catalog: &stubCatalog{
				descriptors: []assistantdomain.ToolDescriptor{{Name: "theme.generate", Kind: "change"}},
				plan: func(_ string, _ json.RawMessage) (assistantdomain.PlannedChange, error) {
					return assistantdomain.PlannedChange{}, errBoom
				},
			},
			check: func(t *testing.T, repo *fakeRepo, _ *stubRunner) {
				assert.Empty(t, repo.props)
				for _, msg := range repo.msgs {
					if msg.Role == assistantdomain.RoleAssistant {
						assert.Contains(t, msg.Text, "could not prepare")
					}
				}
			},
		},
		{
			name: "success - runner panic fails the message instead of stranding it running",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				return conv.ID, assistant.ID
			},
			runner: &stubRunner{run: func(_ context.Context, _ assistantdomain.TurnInput, _ func(string)) (assistantdomain.TurnOutcome, error) {
				panic("model exploded")
			}},
			check: func(t *testing.T, repo *fakeRepo, runner *stubRunner) {
				msg := repo.msgs[runner.input.AssistantMessageID]
				assert.Equal(t, assistantdomain.MessageStateFailed, msg.State)
				assert.Equal(t, assistantdomain.ErrorCodeTurnFailed, msg.ErrorCode)
			},
		},
		{
			name: "error - runner panic and failed save fails",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				repo.fail["updateMessage"] = 1
				return conv.ID, assistant.ID
			},
			runner: &stubRunner{run: func(_ context.Context, _ assistantdomain.TurnInput, _ func(string)) (assistantdomain.TurnOutcome, error) {
				panic("model exploded")
			}},
			wantErr: true,
			check: func(t *testing.T, repo *fakeRepo, runner *stubRunner) {
				msg := repo.msgs[runner.input.AssistantMessageID]
				assert.Equal(t, assistantdomain.MessageStateRunning, msg.State)
			},
		},
		{
			name: "success - validation plan failure shows its safe reason",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "make a theme")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				return conv.ID, assistant.ID
			},
			runner: &stubRunner{run: func(_ context.Context, _ assistantdomain.TurnInput, _ func(string)) (assistantdomain.TurnOutcome, error) {
				return assistantdomain.TurnOutcome{
					Text:   "I will create that theme.",
					Action: &assistantdomain.Action{Tool: "theme.generate", Arguments: json.RawMessage(`{}`)},
				}, nil
			}},
			catalog: &stubCatalog{
				descriptors: []assistantdomain.ToolDescriptor{{Name: "theme.generate", Kind: "change"}},
				plan: func(_ string, _ json.RawMessage) (assistantdomain.PlannedChange, error) {
					return assistantdomain.PlannedChange{}, &assistantdomain.ValidationError{
						Message: "theme candle-shop already exists",
					}
				},
			},
			check: func(t *testing.T, repo *fakeRepo, _ *stubRunner) {
				assert.ErrorIs(t, &assistantdomain.ValidationError{Message: "x"}, assistantdomain.ErrInvalidRequest)
				assert.Empty(t, repo.props)
				for _, msg := range repo.msgs {
					if msg.Role == assistantdomain.RoleAssistant {
						assert.Contains(t, msg.Text, "theme candle-shop already exists")
						assert.NotContains(t, msg.Text, "Please try again")
					}
				}
			},
		},
		{
			name: "success - unknown tool action keeps a note",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "do it")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				return conv.ID, assistant.ID
			},
			runner: &stubRunner{run: func(_ context.Context, _ assistantdomain.TurnInput, _ func(string)) (assistantdomain.TurnOutcome, error) {
				return assistantdomain.TurnOutcome{
					Text:   "Doing it.",
					Action: &assistantdomain.Action{Tool: "nope", Arguments: json.RawMessage(`{}`)},
				}, nil
			}},
			catalog: changeCatalog(),
			check: func(t *testing.T, repo *fakeRepo, _ *stubRunner) {
				assert.Empty(t, repo.props)
			},
		},
		{
			name: "success - read tool action keeps a note",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "summarize")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				return conv.ID, assistant.ID
			},
			runner: &stubRunner{run: func(_ context.Context, _ assistantdomain.TurnInput, _ func(string)) (assistantdomain.TurnOutcome, error) {
				return assistantdomain.TurnOutcome{
					Text:   "Looking it up.",
					Action: &assistantdomain.Action{Tool: "site.summary", Arguments: json.RawMessage(`{}`)},
				}, nil
			}},
			catalog: changeCatalog(),
			check: func(t *testing.T, repo *fakeRepo, _ *stubRunner) {
				assert.Empty(t, repo.props)
			},
		},
		{
			name: "success - change action without catalog keeps a note",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "make a theme")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				return conv.ID, assistant.ID
			},
			runner: &stubRunner{run: func(_ context.Context, _ assistantdomain.TurnInput, _ func(string)) (assistantdomain.TurnOutcome, error) {
				return assistantdomain.TurnOutcome{
					Text:   "Creating.",
					Action: &assistantdomain.Action{Tool: "theme.generate", Arguments: json.RawMessage(`{}`)},
				}, nil
			}},
			check: func(t *testing.T, repo *fakeRepo, _ *stubRunner) {
				assert.Empty(t, repo.props)
			},
		},
		{
			name: "error - proposal store fails mid turn",
			setup: func(repo *fakeRepo) (int64, int64) {
				repo.fail["createProposal"] = 1
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "make a theme")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				return conv.ID, assistant.ID
			},
			runner: &stubRunner{run: func(_ context.Context, _ assistantdomain.TurnInput, _ func(string)) (assistantdomain.TurnOutcome, error) {
				return assistantdomain.TurnOutcome{
					Text:   "Creating.",
					Action: &assistantdomain.Action{Tool: "theme.generate", Arguments: json.RawMessage(`{}`)},
				}, nil
			}},
			catalog: changeCatalog(),
			wantErr: true,
		},
		{
			name: "success - model failure marks message failed",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				return conv.ID, assistant.ID
			},
			runner: &stubRunner{run: func(_ context.Context, _ assistantdomain.TurnInput, onDelta func(string)) (assistantdomain.TurnOutcome, error) {
				onDelta("partial ")
				return assistantdomain.TurnOutcome{}, fmt.Errorf("down: %w", assistantdomain.ErrModelUnavailable)
			}},
			check: func(t *testing.T, repo *fakeRepo, _ *stubRunner) {
				for _, msg := range repo.msgs {
					if msg.Role == assistantdomain.RoleAssistant {
						assert.Equal(t, assistantdomain.MessageStateFailed, msg.State)
						assert.Equal(t, "model_unavailable", msg.ErrorCode)
						assert.Equal(t, "partial ", msg.Text)
					}
				}
			},
		},
		{
			name: "success - generic runner failure marks message failed",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				return conv.ID, assistant.ID
			},
			runner: &stubRunner{run: func(_ context.Context, _ assistantdomain.TurnInput, _ func(string)) (assistantdomain.TurnOutcome, error) {
				return assistantdomain.TurnOutcome{}, errBoom
			}},
			check: func(t *testing.T, repo *fakeRepo, _ *stubRunner) {
				for _, msg := range repo.msgs {
					if msg.Role == assistantdomain.RoleAssistant {
						assert.Equal(t, "turn_failed", msg.ErrorCode)
					}
				}
			},
		},
		{
			name: "error - runner failure cannot save failed message",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				repo.fail["updateMessage"] = 1
				return conv.ID, assistant.ID
			},
			runner: &stubRunner{run: func(_ context.Context, _ assistantdomain.TurnInput, _ func(string)) (assistantdomain.TurnOutcome, error) {
				return assistantdomain.TurnOutcome{}, errBoom
			}},
			wantErr: true,
		},
		{
			name: "error - mark running fails",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				repo.fail["updateMessageIfState"] = 1
				return conv.ID, assistant.ID
			},
			runner:  plainRunner("x"),
			wantErr: true,
			check: func(t *testing.T, repo *fakeRepo, _ *stubRunner) {
				for _, msg := range repo.msgs {
					if msg.Role == assistantdomain.RoleAssistant {
						assert.Equal(t, assistantdomain.MessageStateFailed, msg.State)
					}
				}
			},
		},
		{
			name: "success - stopped between the pending check and mark running does not run",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				repo.onUpdateMessageIfState = func() {
					copied := *repo.msgs[assistant.ID]
					copied.State = assistantdomain.MessageStateStopped
					repo.msgs[assistant.ID] = &copied
				}
				return conv.ID, assistant.ID
			},
			runner: plainRunner("x"),
			check: func(t *testing.T, repo *fakeRepo, _ *stubRunner) {
				for _, msg := range repo.msgs {
					if msg.Role == assistantdomain.RoleAssistant {
						assert.Equal(t, assistantdomain.MessageStateStopped, msg.State)
					}
				}
			},
		},
		{
			name: "error - history load fails",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				repo.fail["listMessages"] = 1
				return conv.ID, assistant.ID
			},
			runner:  plainRunner("x"),
			wantErr: true,
		},
		{
			name: "error - history failure cannot save failed message",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				repo.fail["listMessages"] = 1
				repo.fail["updateMessage"] = 1
				return conv.ID, assistant.ID
			},
			runner:  plainRunner("x"),
			wantErr: true,
		},
		{
			name: "error - brief load fails",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				repo.fail["getSiteBrief"] = 1
				return conv.ID, assistant.ID
			},
			runner:  plainRunner("x"),
			wantErr: true,
		},
		{
			name: "error - missing assistant message",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				return conv.ID, 9999
			},
			runner:  plainRunner("x"),
			wantErr: true,
		},
		{
			name: "success - stopped message is never overwritten",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStateStopped, "partial")
				return conv.ID, assistant.ID
			},
			runner: plainRunner("late answer"),
			check: func(t *testing.T, repo *fakeRepo, runner *stubRunner) {
				msg := repo.msgs[runner.input.AssistantMessageID]
				assert.Nil(t, msg)
				for _, item := range repo.msgs {
					if item.Role == assistantdomain.RoleAssistant {
						assert.Equal(t, assistantdomain.MessageStateStopped, item.State)
						assert.Equal(t, "partial", item.Text)
					}
				}
			},
		},
		{
			name: "success - no runner fails the message",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				return conv.ID, assistant.ID
			},
			check: func(t *testing.T, repo *fakeRepo, _ *stubRunner) {
				for _, msg := range repo.msgs {
					if msg.Role == assistantdomain.RoleAssistant {
						assert.Equal(t, assistantdomain.MessageStateFailed, msg.State)
					}
				}
			},
		},
		{
			name: "success - streamed partial saves after interval",
			setup: func(repo *fakeRepo) (int64, int64) {
				streamNow = fixedNow
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				return conv.ID, assistant.ID
			},
			runner: &stubRunner{run: func(_ context.Context, _ assistantdomain.TurnInput, onDelta func(string)) (assistantdomain.TurnOutcome, error) {
				onDelta("one ")
				streamNow = streamNow.Add(time.Second)
				onDelta("two")
				return assistantdomain.TurnOutcome{Text: "one two"}, nil
			}},
			now: func() time.Time { return streamNow },
			check: func(t *testing.T, repo *fakeRepo, _ *stubRunner) {
				// mark-running (conditional) + partial save + final save.
				assert.GreaterOrEqual(t, repo.calls["updateMessage"]+repo.calls["updateMessageIfState"], 3)
			},
		},
		{
			name: "success - runner failure keeps tokens and a generic message",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				return conv.ID, assistant.ID
			},
			runner: &stubRunner{run: func(_ context.Context, _ assistantdomain.TurnInput, _ func(string)) (assistantdomain.TurnOutcome, error) {
				return assistantdomain.TurnOutcome{PromptTokens: 13, CompletionTokens: 9}, errors.New(strings.Repeat("x", 600))
			}},
			check: func(t *testing.T, repo *fakeRepo, _ *stubRunner) {
				for _, msg := range repo.msgs {
					if msg.Role == assistantdomain.RoleAssistant {
						assert.Equal(t, 13, msg.PromptTokens)
						assert.Equal(t, 9, msg.CompletionTokens)
						assert.NotContains(t, msg.ErrorMessage, strings.Repeat("x", 20))
						assert.Equal(t, "The assistant could not finish that reply. Please try again.", msg.ErrorMessage)
					}
				}
			},
		},
		{
			name: "error - run turn for other owner conversation",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 2, "Theirs")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				return conv.ID, assistant.ID
			},
			runner:  plainRunner("x"),
			wantErr: true,
		},
		{
			name: "error - transient ownership lookup failure fails the pending message",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				repo.fail["getConversation"] = 1
				return conv.ID, assistant.ID
			},
			runner:  plainRunner("x"),
			wantErr: true,
			check: func(t *testing.T, repo *fakeRepo, _ *stubRunner) {
				for _, msg := range repo.msgs {
					if msg.Role == assistantdomain.RoleAssistant {
						assert.Equal(t, assistantdomain.MessageStateFailed, msg.State)
					}
				}
			},
		},
		{
			name: "error - run turn message lookup fails",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				repo.fail["getMessage"] = 1
				return conv.ID, assistant.ID
			},
			runner:  plainRunner("x"),
			wantErr: true,
		},
		{
			name: "error - no runner and failed save fails",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				repo.fail["updateMessage"] = 1
				return conv.ID, assistant.ID
			},
			wantErr: true,
		},
		{
			name: "error - final save fails",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				repo.fail["updateMessage"] = 1
				return conv.ID, assistant.ID
			},
			runner:  plainRunner("x"),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			convID, msgID := tt.setup(repo)
			var opts []assistantdomain.Option
			opts = append(opts, assistantdomain.WithPublisher(&stubPublisher{}))
			if tt.runner != nil {
				opts = append(opts, assistantdomain.WithTurnRunner(tt.runner))
			}
			if tt.catalog != nil {
				opts = append(opts, assistantdomain.WithCatalog(tt.catalog))
			}
			if tt.now != nil {
				opts = append(opts, assistantdomain.WithClock(tt.now))
			} else {
				opts = append(opts, assistantdomain.WithClock(func() time.Time { return fixedNow }))
			}
			service := assistantdomain.NewService(repo, opts...)
			err := service.RunTurn(context.Background(), newActor(1), convID, msgID)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			if tt.check != nil {
				tt.check(t, repo, tt.runner)
			}
		})
	}
}

func TestServiceRunTurnHistoryProposals(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(repo *fakeRepo) (int64, int64)
		runner  *stubRunner
		wantErr bool
		check   func(t *testing.T, repo *fakeRepo, runner *stubRunner)
	}{
		{
			name: "success - history carries the proposal's action line",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "make a theme")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStateComplete, "I can make that theme.")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalProposed)
				repo.props[prop.ID].MessageID = assistant.ID
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "make it warmer")
				pending := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				return conv.ID, pending.ID
			},
			runner: plainRunner("Here is the warmer variant."),
			check: func(t *testing.T, _ *fakeRepo, runner *stubRunner) {
				require.Len(t, runner.input.HistoryProposals, 1)
				proposal := runner.input.HistoryProposals[0]
				assert.Equal(t, assistantdomain.ToolThemeGenerate, proposal.Kind)
				assert.Contains(t, string(proposal.Arguments), "candle-shop")
				for _, item := range runner.input.History {
					if item.Role == assistantdomain.RoleAssistant {
						assert.Equal(t, proposal.MessageID, item.ID)
						assert.Equal(t, "I can make that theme.", item.Text)
					}
				}
			},
		},
		{
			name: "success - follow-up and foreign proposals are not replayed",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				owner := seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "make a theme")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStateComplete, "I can make that theme.")
				original := seedProposal(repo, conv.ID, assistantdomain.ProposalApplied)
				repo.props[original.ID].MessageID = assistant.ID
				followUp := seedProposal(repo, conv.ID, assistantdomain.ProposalApplied)
				repo.props[followUp.ID].MessageID = assistant.ID
				repo.props[followUp.ID].Kind = assistantdomain.ProposalFollowup
				ownerProp := seedProposal(repo, conv.ID, assistantdomain.ProposalProposed)
				repo.props[ownerProp.ID].MessageID = owner.ID
				other := seedConversation(repo, 1, "Other")
				otherProp := seedProposal(repo, other.ID, assistantdomain.ProposalProposed)
				repo.props[otherProp.ID].MessageID = assistant.ID
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "again")
				pending := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				return conv.ID, pending.ID
			},
			runner: plainRunner("answer"),
			check: func(t *testing.T, _ *fakeRepo, runner *stubRunner) {
				require.Len(t, runner.input.HistoryProposals, 1)
				assert.Equal(t, assistantdomain.ToolThemeGenerate, runner.input.HistoryProposals[0].Kind)
			},
		},
		{
			name: "success - no proposals in history",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				pending := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				return conv.ID, pending.ID
			},
			runner: plainRunner("answer"),
			check: func(t *testing.T, _ *fakeRepo, runner *stubRunner) {
				assert.Empty(t, runner.input.HistoryProposals)
			},
		},
		{
			name: "success - proposal list failure replays without action lines",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "make a theme")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStateComplete, "I can make that theme.")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalProposed)
				repo.props[prop.ID].MessageID = assistant.ID
				repo.fail["listProposalsByOwner"] = 1
				pending := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				return conv.ID, pending.ID
			},
			runner: plainRunner("answer"),
			check: func(t *testing.T, _ *fakeRepo, runner *stubRunner) {
				assert.Empty(t, runner.input.HistoryProposals)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			convID, msgID := tt.setup(repo)
			service := newService(repo,
				assistantdomain.WithTurnRunner(tt.runner),
				assistantdomain.WithPublisher(&stubPublisher{}),
			)
			err := service.RunTurn(context.Background(), newActor(1), convID, msgID)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			if tt.check != nil {
				tt.check(t, repo, tt.runner)
			}
		})
	}
}

func TestServiceRunTurnPluginHooks(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(repo *fakeRepo) (int64, int64)
		runner  *stubRunner
		wantErr bool
		check   func(t *testing.T, repo *fakeRepo, runner *stubRunner)
	}{
		{
			name: "success - plugin.generate without hooks names the hooks",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "make a plugin that uppercases titles")
				pending := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				return conv.ID, pending.ID
			},
			runner: &stubRunner{run: func(_ context.Context, _ assistantdomain.TurnInput, _ func(string)) (assistantdomain.TurnOutcome, error) {
				return assistantdomain.TurnOutcome{
					Text:   "I can generate that plugin.",
					Action: &assistantdomain.Action{Tool: assistantdomain.ToolPluginGenerate, Arguments: json.RawMessage(`{"description":"Uppercase titles before save"}`)},
				}, nil
			}},
			check: func(t *testing.T, repo *fakeRepo, _ *stubRunner) {
				assert.Empty(t, repo.props)
				for _, msg := range repo.msgs {
					if msg.Role == assistantdomain.RoleAssistant {
						assert.Contains(t, msg.Text, "could not prepare")
						assert.Contains(t, msg.Text, "after_publish")
					}
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			convID, msgID := tt.setup(repo)
			service := newService(repo,
				assistantdomain.WithTurnRunner(tt.runner),
				assistantdomain.WithCatalog(assistanttools.NewCatalog(assistanttools.Deps{Plugins: stubPluginPort{}})),
				assistantdomain.WithPublisher(&stubPublisher{}),
			)
			err := service.RunTurn(context.Background(), newActor(1), convID, msgID)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			if tt.check != nil {
				tt.check(t, repo, tt.runner)
			}
		})
	}
}

func TestServiceRunTurnCancelled(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(repo *fakeRepo) (int64, int64)
		wantErr bool
	}{
		{
			name: "success - stop during run marks stopped with partial text",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				return conv.ID, assistant.ID
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			convID, msgID := tt.setup(repo)
			entered := make(chan struct{})
			runner := &stubRunner{run: func(ctx context.Context, _ assistantdomain.TurnInput, onDelta func(string)) (assistantdomain.TurnOutcome, error) {
				onDelta("partial")
				close(entered)
				<-ctx.Done()
				return assistantdomain.TurnOutcome{PromptTokens: 5, CompletionTokens: 3}, ctx.Err()
			}}
			service := newService(repo,
				assistantdomain.WithTurnRunner(runner),
				assistantdomain.WithPublisher(&stubPublisher{}),
			)
			done := make(chan error, 1)
			go func() {
				done <- service.RunTurn(context.Background(), newActor(1), convID, msgID)
			}()
			<-entered
			require.NoError(t, service.StopTurn(context.Background(), newActor(1), msgID))
			err := <-done
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			msg := repo.msgs[msgID]
			assert.Equal(t, assistantdomain.MessageStateStopped, msg.State)
			assert.Equal(t, "partial", msg.Text)
			assert.Equal(t, 5, msg.PromptTokens)
			assert.Equal(t, 3, msg.CompletionTokens)
		})
	}
}

func TestServiceRunTurnStoppedSaveFails(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "error - stopped save fails",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			conv := seedConversation(repo, 1, "Chat")
			seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
			assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
			entered := make(chan struct{})
			runner := &stubRunner{run: func(ctx context.Context, _ assistantdomain.TurnInput, _ func(string)) (assistantdomain.TurnOutcome, error) {
				close(entered)
				<-ctx.Done()
				return assistantdomain.TurnOutcome{}, ctx.Err()
			}}
			service := newService(repo,
				assistantdomain.WithTurnRunner(runner),
				assistantdomain.WithPublisher(&stubPublisher{}),
			)
			done := make(chan error, 1)
			go func() {
				done <- service.RunTurn(context.Background(), newActor(1), conv.ID, assistant.ID)
			}()
			<-entered
			repo.fail["updateMessage"] = repo.calls["updateMessage"] + 1
			require.NoError(t, service.StopTurn(context.Background(), newActor(1), assistant.ID))
			err := <-done
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestServiceStopTurn(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(repo *fakeRepo) int64
		wantErr bool
		check   func(t *testing.T, repo *fakeRepo, msgID int64)
	}{
		{
			name: "success - pending message stops without a live turn",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "").ID
			},
			check: func(t *testing.T, repo *fakeRepo, msgID int64) {
				assert.Equal(t, assistantdomain.MessageStateStopped, repo.msgs[msgID].State)
			},
		},
		{
			name:    "error - missing message",
			setup:   func(repo *fakeRepo) int64 { seedConversation(repo, 1, "Chat"); return 9999 },
			wantErr: true,
		},
		{
			name: "error - message lookup fails",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				repo.fail["getMessage"] = 1
				return seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "").ID
			},
			wantErr: true,
		},
		{
			name: "error - other owner message",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 2, "Theirs")
				return seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "").ID
			},
			wantErr: true,
		},
		{
			name: "error - completed message cannot stop",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStateComplete, "done").ID
			},
			wantErr: true,
		},
		{
			name: "success - reply completed between read and stop write is not overwritten",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				msgID := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "").ID
				repo.onUpdateMessageIfState = func() {
					copied := *repo.msgs[msgID]
					copied.State = assistantdomain.MessageStateComplete
					copied.Text = "done"
					repo.msgs[msgID] = &copied
				}
				return msgID
			},
			wantErr: false,
			check: func(t *testing.T, repo *fakeRepo, msgID int64) {
				assert.Equal(t, assistantdomain.MessageStateComplete, repo.msgs[msgID].State)
				assert.Equal(t, "done", repo.msgs[msgID].Text)
			},
		},
		{
			name: "error - stop write loses race and reload is not terminal",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				msgID := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "").ID
				repo.onUpdateMessageIfState = func() {
					copied := *repo.msgs[msgID]
					copied.State = assistantdomain.MessageStateRunning
					repo.msgs[msgID] = &copied
				}
				return msgID
			},
			wantErr: true,
		},
		{
			name: "error - stop write loses race and reload fails",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				msgID := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "").ID
				repo.fail["getMessage"] = 2
				repo.onUpdateMessageIfState = func() {
					copied := *repo.msgs[msgID]
					copied.State = assistantdomain.MessageStateComplete
					copied.Text = "done"
					repo.msgs[msgID] = &copied
				}
				return msgID
			},
			wantErr: true,
		},
		{
			name: "error - stop save fails",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				repo.fail["updateMessageIfState"] = 1
				return seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "").ID
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			msgID := tt.setup(repo)
			service := newService(repo, assistantdomain.WithPublisher(&stubPublisher{}))
			err := service.StopTurn(context.Background(), newActor(1), msgID)
			if tt.wantErr {
				require.Error(t, err)
				if tt.check != nil {
					tt.check(t, repo, msgID)
				}
				return
			}
			require.NoError(t, err)
			if tt.check != nil {
				tt.check(t, repo, msgID)
			}
		})
	}
}

func TestServiceProposals(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(repo *fakeRepo) int64
		catalog *stubCatalog
		run     func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error
		wantErr bool
		check   func(t *testing.T, repo *fakeRepo, propID int64)
	}{
		{
			name: "success - get proposal",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalProposed).ID
			},
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				prop, err := service.GetProposal(context.Background(), actor, propID)
				if err == nil {
					assert.Equal(t, propID, prop.ID)
				}
				return err
			},
		},
		{
			name:    "error - get missing proposal",
			setup:   func(repo *fakeRepo) int64 { seedConversation(repo, 1, "Chat"); return 9999 },
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				_, err := service.GetProposal(context.Background(), actor, propID)
				return err
			},
		},
		{
			name: "error - get other owner proposal",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 2, "Theirs")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalProposed).ID
			},
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				_, err := service.GetProposal(context.Background(), actor, propID)
				return err
			},
		},
		{
			name: "error - proposal lookup fails",
			setup: func(repo *fakeRepo) int64 {
				repo.fail["getProposal"] = 1
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalProposed).ID
			},
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				_, err := service.GetProposal(context.Background(), actor, propID)
				return err
			},
		},
		{
			name: "error - ownership lookup fails during get proposal",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalProposed)
				repo.fail["getConversation"] = 1
				return prop.ID
			},
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				_, err := service.GetProposal(context.Background(), actor, propID)
				return err
			},
		},
		{
			name:    "error - confirm missing proposal",
			setup:   func(repo *fakeRepo) int64 { seedConversation(repo, 1, "Chat"); return 9999 },
			catalog: changeCatalog(),
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				_, err := service.ConfirmProposal(context.Background(), actor, propID)
				return err
			},
		},
		{
			name:    "error - run missing proposal",
			setup:   func(repo *fakeRepo) int64 { seedConversation(repo, 1, "Chat"); return 9999 },
			catalog: changeCatalog(),
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				_, err := service.RunProposal(context.Background(), actor, propID)
				return err
			},
		},
		{
			name:    "error - reject missing proposal",
			setup:   func(repo *fakeRepo) int64 { seedConversation(repo, 1, "Chat"); return 9999 },
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				_, err := service.RejectProposal(context.Background(), actor, propID)
				return err
			},
		},
		{
			name: "success - confirm proposal",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalProposed).ID
			},
			catalog: changeCatalog(),
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				prop, err := service.ConfirmProposal(context.Background(), actor, propID)
				if err == nil {
					assert.Equal(t, assistantdomain.ProposalApplying, prop.State)
					assert.Equal(t, 1, prop.ConfirmedBy)
				}
				return err
			},
		},
		{
			name: "error - confirm stale fingerprint",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalProposed).ID
			},
			catalog: &stubCatalog{
				fingerprint: func(_ assistantdomain.Proposal) (string, error) { return "theme:other:new", nil },
			},
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				_, err := service.ConfirmProposal(context.Background(), actor, propID)
				assert.ErrorIs(t, err, assistantdomain.ErrStaleProposal)
				return err
			},
		},
		{
			name: "error - confirm fingerprint check fails",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalProposed).ID
			},
			catalog: &stubCatalog{
				fingerprint: func(_ assistantdomain.Proposal) (string, error) { return "", errBoom },
			},
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				_, err := service.ConfirmProposal(context.Background(), actor, propID)
				return err
			},
		},
		{
			name: "error - confirm non proposed",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalApplied).ID
			},
			catalog: changeCatalog(),
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				_, err := service.ConfirmProposal(context.Background(), actor, propID)
				return err
			},
		},
		{
			name: "error - confirm without catalog",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalProposed).ID
			},
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				_, err := service.ConfirmProposal(context.Background(), actor, propID)
				return err
			},
		},
		{
			name: "error - confirm save fails",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalProposed)
				repo.fail["updateProposalIfState"] = 1
				return prop.ID
			},
			catalog: changeCatalog(),
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				_, err := service.ConfirmProposal(context.Background(), actor, propID)
				return err
			},
		},
		{
			name: "success - run proposal applies",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalApplying).ID
			},
			catalog: changeCatalog(),
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				prop, err := service.RunProposal(context.Background(), actor, propID)
				if err == nil {
					assert.Equal(t, assistantdomain.ProposalApplied, prop.State)
				}
				return err
			},
		},
		{
			name: "success - run proposal records apply failure",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalApplying).ID
			},
			catalog: &stubCatalog{
				apply: func(_ assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
					return assistantdomain.ApplyOutcome{}, errBoom
				},
			},
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				prop, err := service.RunProposal(context.Background(), actor, propID)
				if err == nil {
					assert.Equal(t, assistantdomain.ProposalFailed, prop.State)
				}
				return err
			},
		},
		{
			name: "success - run proposal tool panic fails the proposal",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalApplying).ID
			},
			catalog: &stubCatalog{
				apply: func(_ assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
					panic("tool exploded")
				},
			},
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				prop, err := service.RunProposal(context.Background(), actor, propID)
				if err == nil {
					assert.Equal(t, assistantdomain.ProposalFailed, prop.State)
					assert.Equal(t, assistantdomain.ErrorCodeApplyFailed, prop.ErrorCode)
				}
				return err
			},
		},
		{
			name: "error - run proposal tool panic and failed save fails",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplying)
				repo.fail["updateProposalIfState"] = 1
				return prop.ID
			},
			catalog: &stubCatalog{
				apply: func(_ assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
					panic("tool exploded")
				},
			},
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				prop, err := service.RunProposal(context.Background(), actor, propID)
				assert.Nil(t, prop)
				assert.ErrorIs(t, err, errBoom)
				return err
			},
		},
		{
			name: "success - run proposal tool panic lost race reports stored state",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				repo.forceNoTransition = true
				return seedProposal(repo, conv.ID, assistantdomain.ProposalApplying).ID
			},
			catalog: &stubCatalog{
				apply: func(_ assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
					panic("tool exploded")
				},
			},
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				prop, err := service.RunProposal(context.Background(), actor, propID)
				if err == nil {
					assert.Equal(t, assistantdomain.ProposalApplying, prop.State)
				}
				return err
			},
		},
		{
			name: "error - run proposal tool panic lost race and stored lookup fails",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplying)
				repo.forceNoTransition = true
				repo.fail["getProposal"] = 2
				return prop.ID
			},
			catalog: &stubCatalog{
				apply: func(_ assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
					panic("tool exploded")
				},
			},
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				prop, err := service.RunProposal(context.Background(), actor, propID)
				assert.Nil(t, prop)
				assert.ErrorIs(t, err, errBoom)
				return err
			},
		},
		{
			name: "error - run proposal not applying",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalProposed).ID
			},
			catalog: changeCatalog(),
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				_, err := service.RunProposal(context.Background(), actor, propID)
				return err
			},
		},
		{
			name: "error - run proposal without catalog",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalApplying).ID
			},
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				_, err := service.RunProposal(context.Background(), actor, propID)
				return err
			},
		},
		{
			name: "success - run proposal stores a generic apply error, not the raw error",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalApplying).ID
			},
			catalog: &stubCatalog{
				apply: func(_ assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
					return assistantdomain.ApplyOutcome{}, errors.New(strings.Repeat("x", 600))
				},
			},
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				prop, err := service.RunProposal(context.Background(), actor, propID)
				if err == nil {
					assert.Equal(t, "The change could not be applied. Please try again.", prop.ErrorMessage)
				}
				return err
			},
		},
		{
			name: "error - applied save fails",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplying)
				repo.fail["updateProposalIfState"] = 1
				return prop.ID
			},
			catalog: changeCatalog(),
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				_, err := service.RunProposal(context.Background(), actor, propID)
				return err
			},
		},
		{
			name: "error - failed save after apply error fails",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplying)
				repo.fail["updateProposalIfState"] = 1
				return prop.ID
			},
			catalog: &stubCatalog{
				apply: func(_ assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
					return assistantdomain.ApplyOutcome{}, errBoom
				},
			},
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				_, err := service.RunProposal(context.Background(), actor, propID)
				return err
			},
		},
		{
			name: "success - run proposal lost race reports stored state",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				repo.forceNoTransition = true
				return seedProposal(repo, conv.ID, assistantdomain.ProposalApplying).ID
			},
			catalog: changeCatalog(),
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				prop, err := service.RunProposal(context.Background(), actor, propID)
				if err == nil {
					assert.Equal(t, assistantdomain.ProposalApplying, prop.State)
				}
				return err
			},
		},
		{
			name: "success - failed run lost race reports stored state",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				repo.forceNoTransition = true
				return seedProposal(repo, conv.ID, assistantdomain.ProposalApplying).ID
			},
			catalog: &stubCatalog{
				apply: func(_ assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
					return assistantdomain.ApplyOutcome{}, errBoom
				},
			},
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				prop, err := service.RunProposal(context.Background(), actor, propID)
				if err == nil {
					assert.Equal(t, assistantdomain.ProposalApplying, prop.State)
				}
				return err
			},
		},
		{
			name: "success - reject proposal",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalProposed).ID
			},
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				prop, err := service.RejectProposal(context.Background(), actor, propID)
				if err == nil {
					assert.Equal(t, assistantdomain.ProposalRejected, prop.State)
				}
				return err
			},
		},
		{
			name: "error - reject non proposed",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalApplied).ID
			},
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				_, err := service.RejectProposal(context.Background(), actor, propID)
				return err
			},
		},
		{
			name: "error - reject save fails",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalProposed)
				repo.fail["updateProposalIfState"] = 1
				return prop.ID
			},
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, propID int64) error {
				_, err := service.RejectProposal(context.Background(), actor, propID)
				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			propID := tt.setup(repo)
			var opts []assistantdomain.Option
			opts = append(opts, assistantdomain.WithPublisher(&stubPublisher{}))
			if tt.catalog != nil {
				opts = append(opts, assistantdomain.WithCatalog(tt.catalog))
			}
			service := newService(repo, opts...)
			err := tt.run(service, newActor(1), propID)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			if tt.check != nil {
				tt.check(t, repo, propID)
			}
		})
	}
}

func TestServiceFollowUps(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(repo *fakeRepo) int64
		catalog *stubCatalog
		action  string
		wantErr bool
		check   func(t *testing.T, repo *fakeRepo, got *assistantdomain.Proposal)
	}{
		{
			name: "success - activate follow-up records applied followup",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplied)
				repo.props[prop.ID].Arguments = json.RawMessage(`{"name":"candle-shop","description":"warm","style":"amber"}`)
				repo.props[prop.ID].Result = json.RawMessage(`{"theme":"candle-shop"}`)
				return prop.ID
			},
			catalog: changeCatalog(),
			action:  assistantdomain.FollowUpActivate,
			check: func(t *testing.T, repo *fakeRepo, got *assistantdomain.Proposal) {
				assert.Equal(t, assistantdomain.ProposalFollowup, got.Kind)
				assert.Equal(t, assistantdomain.ProposalApplied, got.State)
				assert.Equal(t, json.RawMessage(`{"name":"candle-shop"}`), got.Arguments)
				assert.Len(t, repo.props, 2)
			},
		},
		{
			name: "error - activate claim save fails",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplied)
				repo.fail["updateProposalIfState"] = 1
				return prop.ID
			},
			catalog: changeCatalog(),
			action:  assistantdomain.FollowUpActivate,
			wantErr: true,
		},
		{
			name: "error - activate loses the claim race",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplied)
				repo.forceNoTransition = true
				return prop.ID
			},
			catalog: changeCatalog(),
			action:  assistantdomain.FollowUpActivate,
			wantErr: true,
		},
		{
			name: "error - activate apply fails",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalApplied).ID
			},
			catalog: &stubCatalog{
				followUp: func(_ assistantdomain.Proposal, _ string) (assistantdomain.ApplyOutcome, error) {
					return assistantdomain.ApplyOutcome{}, errBoom
				},
			},
			action:  assistantdomain.FollowUpActivate,
			wantErr: true,
		},
		{
			name: "error - activate without catalog",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalApplied).ID
			},
			action:  assistantdomain.FollowUpActivate,
			wantErr: true,
		},
		{
			name: "error - activate on non applied",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalProposed).ID
			},
			catalog: changeCatalog(),
			action:  assistantdomain.FollowUpActivate,
			wantErr: true,
		},
		{
			name: "error - activate record fails",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplied)
				repo.fail["createProposal"] = 2
				return prop.ID
			},
			catalog: changeCatalog(),
			action:  assistantdomain.FollowUpActivate,
			wantErr: true,
		},
		{
			name: "success - undo follow-up marks original undone",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplied)
				repo.props[prop.ID].Arguments = json.RawMessage(`{"name":"candle-shop","description":"warm","style":"amber"}`)
				repo.props[prop.ID].Undo = json.RawMessage(`{"theme":"candle-shop","action":"delete"}`)
				return prop.ID
			},
			catalog: changeCatalog(),
			action:  assistantdomain.FollowUpUndo,
			check: func(t *testing.T, repo *fakeRepo, got *assistantdomain.Proposal) {
				assert.Equal(t, assistantdomain.ProposalUndo, got.Kind)
				assert.Equal(t, json.RawMessage(`{"theme":"candle-shop","action":"delete"}`), got.Arguments)
				for _, prop := range repo.props {
					if prop.Kind == "theme.generate" {
						assert.Equal(t, assistantdomain.ProposalUndone, prop.State)
					}
				}
			},
		},
		{
			name: "error - undo fails",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalApplied).ID
			},
			catalog: &stubCatalog{
				undo: func(_ assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
					return assistantdomain.ApplyOutcome{}, errBoom
				},
			},
			action:  assistantdomain.FollowUpUndo,
			wantErr: true,
		},
		{
			name: "error - undo without catalog",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalApplied).ID
			},
			action:  assistantdomain.FollowUpUndo,
			wantErr: true,
		},
		{
			name: "error - undo on non applied",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalFailed).ID
			},
			catalog: changeCatalog(),
			action:  assistantdomain.FollowUpUndo,
			wantErr: true,
		},
		{
			name: "error - undo mark fails",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplied)
				repo.fail["updateProposalIfState"] = 1
				return prop.ID
			},
			catalog: changeCatalog(),
			action:  assistantdomain.FollowUpUndo,
			wantErr: true,
		},
		{
			name: "success - retry failed proposal applies",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalFailed).ID
			},
			catalog: changeCatalog(),
			action:  assistantdomain.FollowUpRetry,
			check: func(t *testing.T, _ *fakeRepo, got *assistantdomain.Proposal) {
				assert.Equal(t, assistantdomain.ProposalApplied, got.State)
			},
		},
		{
			name: "error - retry with stale fingerprint refused",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalFailed).ID
			},
			catalog: &stubCatalog{
				fingerprint: func(_ assistantdomain.Proposal) (string, error) { return "theme:other:new", nil },
				apply: func(_ assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
					return assistantdomain.ApplyOutcome{}, errBoom
				},
			},
			action:  assistantdomain.FollowUpRetry,
			wantErr: true,
			check: func(t *testing.T, repo *fakeRepo, _ *assistantdomain.Proposal) {
				for _, prop := range repo.props {
					assert.Equal(t, assistantdomain.ProposalFailed, prop.State)
				}
			},
		},
		{
			name: "error - retry on non failed",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalApplied).ID
			},
			catalog: changeCatalog(),
			action:  assistantdomain.FollowUpRetry,
			wantErr: true,
		},
		{
			name: "error - retry without catalog",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalFailed).ID
			},
			action:  assistantdomain.FollowUpRetry,
			wantErr: true,
		},
		{
			name: "error - retry save fails",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalFailed)
				repo.fail["updateProposalIfState"] = 1
				return prop.ID
			},
			catalog: changeCatalog(),
			action:  assistantdomain.FollowUpRetry,
			wantErr: true,
		},
		{
			name:    "error - follow-up missing proposal",
			setup:   func(repo *fakeRepo) int64 { seedConversation(repo, 1, "Chat"); return 9999 },
			catalog: changeCatalog(),
			action:  assistantdomain.FollowUpUndo,
			wantErr: true,
		},
		{
			name: "error - unknown follow-up action",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalApplied).ID
			},
			catalog: changeCatalog(),
			action:  "explode",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			propID := tt.setup(repo)
			var opts []assistantdomain.Option
			opts = append(opts, assistantdomain.WithPublisher(&stubPublisher{}))
			if tt.catalog != nil {
				opts = append(opts, assistantdomain.WithCatalog(tt.catalog))
			}
			service := newService(repo, opts...)
			got, err := service.FollowUp(context.Background(), newActor(1), propID, tt.action)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			if tt.check != nil {
				tt.check(t, repo, got)
			}
		})
	}
}

func TestServiceFollowUpToolPanicReleasesClaim(t *testing.T) {
	tests := []struct {
		name    string
		action  string
		catalog *stubCatalog
		wantErr bool
	}{
		{
			name:   "error - activate tool panic releases the claim",
			action: assistantdomain.FollowUpActivate,
			catalog: &stubCatalog{
				followUp: func(_ assistantdomain.Proposal, _ string) (assistantdomain.ApplyOutcome, error) {
					panic("tool exploded")
				},
			},
			wantErr: true,
		},
		{
			name:   "error - undo tool panic releases the claim",
			action: assistantdomain.FollowUpUndo,
			catalog: &stubCatalog{
				undo: func(_ assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
					panic("tool exploded")
				},
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			conv := seedConversation(repo, 1, "Chat")
			propID := seedProposal(repo, conv.ID, assistantdomain.ProposalApplied).ID
			service := newService(
				repo,
				assistantdomain.WithCatalog(tt.catalog),
				assistantdomain.WithPublisher(&stubPublisher{}),
			)
			_, err := service.FollowUp(context.Background(), newActor(1), propID, tt.action)
			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "panicked")
			}
			stored, getErr := repo.GetProposal(context.Background(), propID)
			require.NoError(t, getErr)
			assert.Equal(t, assistantdomain.ProposalApplied, stored.State)
		})
	}
}

func TestServiceFollowUpFailurePublishesRevertedProposal(t *testing.T) {
	tests := []struct {
		name    string
		action  string
		catalog *stubCatalog
		wantErr bool
	}{
		{
			name:   "error - failed activate publishes the reverted proposal",
			action: assistantdomain.FollowUpActivate,
			catalog: &stubCatalog{
				followUp: func(_ assistantdomain.Proposal, _ string) (assistantdomain.ApplyOutcome, error) {
					return assistantdomain.ApplyOutcome{}, errBoom
				},
			},
			wantErr: true,
		},
		{
			name:   "error - failed undo publishes the reverted proposal",
			action: assistantdomain.FollowUpUndo,
			catalog: &stubCatalog{
				undo: func(_ assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
					return assistantdomain.ApplyOutcome{}, errBoom
				},
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			conv := seedConversation(repo, 1, "Chat")
			propID := seedProposal(repo, conv.ID, assistantdomain.ProposalApplied).ID
			pub := &stubPublisher{}
			service := newService(
				repo,
				assistantdomain.WithCatalog(tt.catalog),
				assistantdomain.WithPublisher(pub),
			)
			_, err := service.FollowUp(context.Background(), newActor(1), propID, tt.action)
			if tt.wantErr {
				require.Error(t, err)
			}
			stored, getErr := repo.GetProposal(context.Background(), propID)
			require.NoError(t, getErr)
			assert.Equal(t, assistantdomain.ProposalApplied, stored.State)
			found := false
			for _, event := range pub.events {
				if event.Type != assistantdomain.EventProposalUpserted {
					continue
				}
				var payload assistantdomain.Proposal
				require.NoError(t, json.Unmarshal(event.Payload, &payload))
				if payload.ID == propID && payload.State == assistantdomain.ProposalApplied {
					found = true
				}
			}
			assert.True(t, found)
		})
	}
}

func TestServicePrepareRetry(t *testing.T) {
	tests := []struct {
		name      string
		setup     func(repo *fakeRepo) int64
		catalog   *stubCatalog
		wantErr   bool
		wantErrIs error
		check     func(t *testing.T, repo *fakeRepo, propID int64)
	}{
		{
			name: "success - failed proposal moves to applying",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalFailed).ID
			},
			catalog: changeCatalog(),
			check: func(t *testing.T, repo *fakeRepo, propID int64) {
				assert.Equal(t, assistantdomain.ProposalApplying, repo.props[propID].State)
				assert.Equal(t, 1, repo.props[propID].ConfirmedBy)
			},
		},
		{
			name: "error - stale fingerprint",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalFailed).ID
			},
			catalog: &stubCatalog{
				fingerprint: func(_ assistantdomain.Proposal) (string, error) { return "theme:other:new", nil },
			},
			wantErr:   true,
			wantErrIs: assistantdomain.ErrStaleProposal,
		},
		{
			name: "error - fingerprint check fails",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalFailed).ID
			},
			catalog: &stubCatalog{
				fingerprint: func(_ assistantdomain.Proposal) (string, error) { return "", errBoom },
			},
			wantErr: true,
		},
		{
			name: "error - retry on non failed",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalApplied).ID
			},
			catalog: changeCatalog(),
			wantErr: true,
		},
		{
			name: "error - retry without catalog",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalFailed).ID
			},
			wantErr: true,
		},
		{
			name: "error - retry save fails",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalFailed)
				repo.fail["updateProposalIfState"] = 1
				return prop.ID
			},
			catalog: changeCatalog(),
			wantErr: true,
		},
		{
			name: "error - retry loses the conditional race",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalFailed)
				repo.forceNoTransition = true
				return prop.ID
			},
			catalog:   changeCatalog(),
			wantErr:   true,
			wantErrIs: assistantdomain.ErrProposalNotPending,
		},
		{
			name:    "error - missing proposal",
			setup:   func(repo *fakeRepo) int64 { seedConversation(repo, 1, "Chat"); return 9999 },
			catalog: changeCatalog(),
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			propID := tt.setup(repo)
			var opts []assistantdomain.Option
			opts = append(opts, assistantdomain.WithPublisher(&stubPublisher{}))
			if tt.catalog != nil {
				opts = append(opts, assistantdomain.WithCatalog(tt.catalog))
			}
			service := newService(repo, opts...)
			_, err := service.PrepareRetry(context.Background(), newActor(1), propID)
			if tt.wantErr {
				require.Error(t, err)
				if tt.wantErrIs != nil {
					assert.ErrorIs(t, err, tt.wantErrIs)
				}
				return
			}
			require.NoError(t, err)
			if tt.check != nil {
				tt.check(t, repo, propID)
			}
		})
	}
}

func TestServiceRevertRetryToFailed(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(repo *fakeRepo) int64
		wantErr bool
		check   func(t *testing.T, repo *fakeRepo, propID int64)
	}{
		{
			name: "success - applying retry reverts to failed",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalApplying).ID
			},
			check: func(t *testing.T, repo *fakeRepo, propID int64) {
				assert.Equal(t, assistantdomain.ProposalFailed, repo.props[propID].State)
			},
		},
		{
			name: "success - non applying proposal untouched",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalProposed).ID
			},
			check: func(t *testing.T, repo *fakeRepo, propID int64) {
				assert.Equal(t, assistantdomain.ProposalProposed, repo.props[propID].State)
			},
		},
		{
			name: "success - lost race reports stored state",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplying)
				repo.forceNoTransition = true
				return prop.ID
			},
			check: func(t *testing.T, repo *fakeRepo, propID int64) {
				assert.Equal(t, assistantdomain.ProposalApplying, repo.props[propID].State)
			},
		},
		{
			name:    "error - missing proposal",
			setup:   func(repo *fakeRepo) int64 { seedConversation(repo, 1, "Chat"); return 9999 },
			wantErr: true,
		},
		{
			name: "error - revert save fails",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplying)
				repo.fail["updateProposalIfState"] = 1
				return prop.ID
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			propID := tt.setup(repo)
			service := newService(repo, assistantdomain.WithPublisher(&stubPublisher{}))
			prop, err := service.RevertRetryToFailed(context.Background(), newActor(1), propID)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, prop)
			if tt.check != nil {
				tt.check(t, repo, propID)
			}
		})
	}
}

func TestServiceListsAndBrief(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(repo *fakeRepo) int64
		run     func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error
		wantErr bool
	}{
		{
			name: "success - list proposals filtered",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				other := seedConversation(repo, 1, "Other")
				seedProposal(repo, conv.ID, assistantdomain.ProposalProposed)
				seedProposal(repo, conv.ID, assistantdomain.ProposalApplied)
				seedProposal(repo, other.ID, assistantdomain.ProposalProposed)
				return conv.ID
			},
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				props, err := service.ListProposals(context.Background(), actor, convID, []string{assistantdomain.ProposalProposed})
				if err == nil {
					assert.Len(t, props, 1)
				}
				return err
			},
		},
		{
			name: "success - list proposals unfiltered across conversations",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				seedProposal(repo, conv.ID, assistantdomain.ProposalProposed)
				return 0
			},
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, _ int64) error {
				props, err := service.ListProposals(context.Background(), actor, 0, nil)
				if err == nil {
					assert.Len(t, props, 1)
				}
				return err
			},
		},
		{
			name:    "error - list proposals other owner conversation",
			setup:   func(repo *fakeRepo) int64 { return seedConversation(repo, 2, "Theirs").ID },
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				_, err := service.ListProposals(context.Background(), actor, convID, nil)
				return err
			},
		},
		{
			name: "error - list proposals repo fails",
			setup: func(repo *fakeRepo) int64 {
				repo.fail["listProposalsByOwner"] = 1
				return seedConversation(repo, 1, "Chat").ID
			},
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				_, err := service.ListProposals(context.Background(), actor, convID, nil)
				return err
			},
		},
		{
			name: "success - events after empty returns empty slice",
			setup: func(repo *fakeRepo) int64 {
				return seedConversation(repo, 1, "Chat").ID
			},
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				events, err := service.EventsAfter(context.Background(), actor, convID, 0)
				if err == nil {
					assert.NotNil(t, events)
					assert.Len(t, events, 0)
				}
				return err
			},
		},
		{
			name: "success - events after",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				_ = repo.AppendEvent(context.Background(), &assistantdomain.Event{ConversationID: conv.ID, Type: assistantdomain.EventHello})
				return conv.ID
			},
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				events, err := service.EventsAfter(context.Background(), actor, convID, 0)
				if err == nil {
					assert.Len(t, events, 1)
				}
				return err
			},
		},
		{
			name: "error - events after repo fails",
			setup: func(repo *fakeRepo) int64 {
				repo.fail["listEvents"] = 1
				return seedConversation(repo, 1, "Chat").ID
			},
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				_, err := service.EventsAfter(context.Background(), actor, convID, 0)
				return err
			},
		},
		{
			name:    "error - events after other owner",
			setup:   func(repo *fakeRepo) int64 { return seedConversation(repo, 2, "Theirs").ID },
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, convID int64) error {
				_, err := service.EventsAfter(context.Background(), actor, convID, 0)
				return err
			},
		},
		{
			name:  "success - get empty brief",
			setup: func(repo *fakeRepo) int64 { return 0 },
			run: func(service *assistantdomain.Service, _ assistantdomain.Actor, _ int64) error {
				brief, exists, err := service.GetSiteBrief(context.Background())
				if err == nil {
					assert.False(t, exists)
					assert.True(t, brief.IsZero())
				}
				return err
			},
		},
		{
			name: "success - get stored brief",
			setup: func(repo *fakeRepo) int64 {
				repo.brief = &assistantdomain.SiteBrief{Business: "Candles"}
				return 0
			},
			run: func(service *assistantdomain.Service, _ assistantdomain.Actor, _ int64) error {
				brief, exists, err := service.GetSiteBrief(context.Background())
				if err == nil {
					assert.True(t, exists)
					assert.Equal(t, "Candles", brief.Business)
				}
				return err
			},
		},
		{
			name: "success - stored empty brief reads exists false",
			setup: func(repo *fakeRepo) int64 {
				repo.brief = &assistantdomain.SiteBrief{}
				return 0
			},
			run: func(service *assistantdomain.Service, _ assistantdomain.Actor, _ int64) error {
				brief, exists, err := service.GetSiteBrief(context.Background())
				if err == nil {
					assert.False(t, exists)
					assert.True(t, brief.IsZero())
				}
				return err
			},
		},
		{
			name: "success - stored non-empty brief reads exists true",
			setup: func(repo *fakeRepo) int64 {
				repo.brief = &assistantdomain.SiteBrief{Tone: "warm"}
				return 0
			},
			run: func(service *assistantdomain.Service, _ assistantdomain.Actor, _ int64) error {
				brief, exists, err := service.GetSiteBrief(context.Background())
				if err == nil {
					assert.True(t, exists)
					assert.Equal(t, "warm", brief.Tone)
				}
				return err
			},
		},
		{
			name:    "error - get brief fails",
			setup:   func(repo *fakeRepo) int64 { repo.fail["getSiteBrief"] = 1; return 0 },
			wantErr: true,
			run: func(service *assistantdomain.Service, _ assistantdomain.Actor, _ int64) error {
				_, _, err := service.GetSiteBrief(context.Background())
				return err
			},
		},
		{
			name:  "success - update brief",
			setup: func(repo *fakeRepo) int64 { return 0 },
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, _ int64) error {
				brief, err := service.UpdateSiteBrief(context.Background(), actor, assistantdomain.SiteBrief{Business: "Soap"})
				if err == nil {
					assert.Equal(t, "Soap", brief.Business)
				}
				return err
			},
		},
		{
			name: "success - update empty brief clears the stored brief",
			setup: func(repo *fakeRepo) int64 {
				repo.brief = &assistantdomain.SiteBrief{Business: "Candles"}
				return 0
			},
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, _ int64) error {
				brief, err := service.UpdateSiteBrief(context.Background(), actor, assistantdomain.SiteBrief{})
				if err != nil {
					return err
				}
				assert.True(t, brief.IsZero())
				stored, exists, err := service.GetSiteBrief(context.Background())
				if err == nil {
					assert.False(t, exists)
					assert.True(t, stored.IsZero())
				}
				return err
			},
		},
		{
			name:    "error - update brief field too long",
			setup:   func(repo *fakeRepo) int64 { return 0 },
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, _ int64) error {
				_, err := service.UpdateSiteBrief(context.Background(), actor, assistantdomain.SiteBrief{Business: strings.Repeat("x", assistantdomain.MaxBriefFieldChars+1)})
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				return err
			},
		},
		{
			name:    "error - update brief fails",
			setup:   func(repo *fakeRepo) int64 { repo.fail["putSiteBrief"] = 1; return 0 },
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, _ int64) error {
				_, err := service.UpdateSiteBrief(context.Background(), actor, assistantdomain.SiteBrief{Business: "Soap"})
				return err
			},
		},
		{
			name:    "error - clear brief fails",
			setup:   func(repo *fakeRepo) int64 { repo.fail["deleteSiteBrief"] = 1; return 0 },
			wantErr: true,
			run: func(service *assistantdomain.Service, actor assistantdomain.Actor, _ int64) error {
				_, err := service.UpdateSiteBrief(context.Background(), actor, assistantdomain.SiteBrief{})
				return err
			},
		},
		{
			name: "success - delete by user",
			setup: func(repo *fakeRepo) int64 {
				seedConversation(repo, 1, "Mine")
				return 0
			},
			run: func(service *assistantdomain.Service, _ assistantdomain.Actor, _ int64) error {
				return service.DeleteByUserID(context.Background(), 1)
			},
		},
		{
			name:    "error - delete by user fails",
			setup:   func(repo *fakeRepo) int64 { repo.fail["deleteByUserID"] = 1; return 0 },
			wantErr: true,
			run: func(service *assistantdomain.Service, _ assistantdomain.Actor, _ int64) error {
				return service.DeleteByUserID(context.Background(), 1)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			convID := tt.setup(repo)
			service := newService(repo, assistantdomain.WithPublisher(&stubPublisher{}))
			err := tt.run(service, newActor(1), convID)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestServiceFailAssistantMessage(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(repo *fakeRepo) (int64, int64)
		actorID int
		message string
		wantErr bool
		check   func(t *testing.T, repo *fakeRepo, msgID int64)
	}{
		{
			name: "success - pending message fails",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				return conv.ID, seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "").ID
			},
			actorID: 1,
			check: func(t *testing.T, repo *fakeRepo, msgID int64) {
				assert.Equal(t, assistantdomain.MessageStateFailed, repo.msgs[msgID].State)
				assert.Equal(t, "turn_failed", repo.msgs[msgID].ErrorCode)
			},
		},
		{
			name: "success - a long failure message is truncated",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				return conv.ID, seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "").ID
			},
			actorID: 1,
			message: strings.Repeat("x", 600),
			check: func(t *testing.T, repo *fakeRepo, msgID int64) {
				assert.Equal(t, 500, len([]rune(repo.msgs[msgID].ErrorMessage)))
			},
		},
		{
			name: "success - stopped message left untouched",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				return conv.ID, seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStateStopped, "partial").ID
			},
			actorID: 1,
			check: func(t *testing.T, repo *fakeRepo, msgID int64) {
				assert.Equal(t, assistantdomain.MessageStateStopped, repo.msgs[msgID].State)
			},
		},
		{
			name: "error - other owner conversation",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 2, "Theirs")
				return conv.ID, seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "").ID
			},
			actorID: 1,
			wantErr: true,
		},
		{
			name: "error - missing message",
			setup: func(repo *fakeRepo) (int64, int64) {
				return seedConversation(repo, 1, "Chat").ID, 9999
			},
			actorID: 1,
			wantErr: true,
		},
		{
			name: "error - message lookup fails",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				repo.fail["getMessage"] = 1
				return conv.ID, seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "").ID
			},
			actorID: 1,
			wantErr: true,
		},
		{
			name: "error - save fails",
			setup: func(repo *fakeRepo) (int64, int64) {
				conv := seedConversation(repo, 1, "Chat")
				repo.fail["updateMessage"] = 1
				return conv.ID, seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "").ID
			},
			actorID: 1,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			convID, msgID := tt.setup(repo)
			service := newService(repo, assistantdomain.WithPublisher(&stubPublisher{}))
			message := tt.message
			if message == "" {
				message = "could not queue"
			}
			err := service.FailAssistantMessage(context.Background(), newActor(tt.actorID), convID, msgID, "turn_failed", message)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			if tt.check != nil {
				tt.check(t, repo, msgID)
			}
		})
	}
}

func TestServiceRevertProposal(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(repo *fakeRepo) int64
		wantErr bool
		check   func(t *testing.T, repo *fakeRepo, propID int64)
	}{
		{
			name: "success - applying reverts to proposed",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalApplying).ID
			},
			check: func(t *testing.T, repo *fakeRepo, propID int64) {
				assert.Equal(t, assistantdomain.ProposalProposed, repo.props[propID].State)
			},
		},
		{
			name: "success - proposed proposal untouched",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				return seedProposal(repo, conv.ID, assistantdomain.ProposalProposed).ID
			},
			check: func(t *testing.T, repo *fakeRepo, propID int64) {
				assert.Equal(t, assistantdomain.ProposalProposed, repo.props[propID].State)
			},
		},
		{
			name: "success - lost race reports stored state",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				repo.forceNoTransition = true
				return seedProposal(repo, conv.ID, assistantdomain.ProposalApplying).ID
			},
		},
		{
			name:    "error - missing proposal",
			setup:   func(repo *fakeRepo) int64 { seedConversation(repo, 1, "Chat"); return 9999 },
			wantErr: true,
		},
		{
			name: "error - revert save fails",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				repo.fail["updateProposalIfState"] = 1
				return seedProposal(repo, conv.ID, assistantdomain.ProposalApplying).ID
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			propID := tt.setup(repo)
			service := newService(repo, assistantdomain.WithPublisher(&stubPublisher{}))
			prop, err := service.RevertProposalToProposed(context.Background(), newActor(1), propID)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, prop)
			if tt.check != nil {
				tt.check(t, repo, propID)
			}
		})
	}
}

func TestServiceSweepStuck(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(repo *fakeRepo)
		wantErr bool
		check   func(t *testing.T, repo *fakeRepo)
	}{
		{
			name: "success - stuck work fails and settled work untouched",
			setup: func(repo *fakeRepo) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStateRunning, "partial")
				seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStateComplete, "done")
				seedProposal(repo, conv.ID, assistantdomain.ProposalApplying)
				seedProposal(repo, conv.ID, assistantdomain.ProposalProposed)
			},
			check: func(t *testing.T, repo *fakeRepo) {
				failed := 0
				for _, msg := range repo.msgs {
					if msg.State == assistantdomain.MessageStateFailed {
						failed++
						assert.Equal(t, "interrupted", msg.ErrorCode)
					}
				}
				assert.Equal(t, 2, failed)
				for _, prop := range repo.props {
					if prop.State == assistantdomain.ProposalFailed {
						assert.Equal(t, "interrupted", prop.ErrorCode)
					} else {
						assert.Equal(t, assistantdomain.ProposalProposed, prop.State)
					}
				}
			},
		},
		{
			name: "success - lost race leaves proposal applying",
			setup: func(repo *fakeRepo) {
				conv := seedConversation(repo, 1, "Chat")
				seedProposal(repo, conv.ID, assistantdomain.ProposalApplying)
				repo.forceNoTransition = true
			},
			check: func(t *testing.T, repo *fakeRepo) {
				for _, prop := range repo.props {
					assert.Equal(t, assistantdomain.ProposalApplying, prop.State)
				}
			},
		},
		{
			name:    "error - stuck messages list fails",
			setup:   func(repo *fakeRepo) { repo.fail["listStuckMessages"] = 1 },
			wantErr: true,
		},
		{
			name: "error - stuck message save fails",
			setup: func(repo *fakeRepo) {
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				repo.fail["updateMessage"] = 1
			},
			wantErr: true,
		},
		{
			name:    "error - applying proposals list fails",
			setup:   func(repo *fakeRepo) { repo.fail["listApplyingProposals"] = 1 },
			wantErr: true,
		},
		{
			name: "error - applying proposal save fails",
			setup: func(repo *fakeRepo) {
				conv := seedConversation(repo, 1, "Chat")
				seedProposal(repo, conv.ID, assistantdomain.ProposalApplying)
				repo.fail["updateProposalIfState"] = 1
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			tt.setup(repo)
			service := newService(repo, assistantdomain.WithPublisher(&stubPublisher{}))
			err := service.SweepStuck(context.Background())
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			if tt.check != nil {
				tt.check(t, repo)
			}
		})
	}
}

func TestServiceRunTurnTraceAdded(t *testing.T) {
	tests := []struct {
		name   string
		runner *stubRunner
		check  func(t *testing.T, pub *stubPublisher)
	}{
		{
			name: "success - trace entries publish trace.added",
			runner: &stubRunner{run: func(_ context.Context, _ assistantdomain.TurnInput, _ func(string)) (assistantdomain.TurnOutcome, error) {
				return assistantdomain.TurnOutcome{
					Text: "done",
					Trace: []assistantdomain.TraceEntry{
						{Kind: "tool", Tool: "site.summary", Text: "Called site.summary"},
					},
				}, nil
			}},
			check: func(t *testing.T, pub *stubPublisher) {
				found := false
				for _, event := range pub.events {
					if event.Type == assistantdomain.EventTraceAdded {
						found = true
						assert.Contains(t, string(event.Payload), "site.summary")
					}
				}
				assert.True(t, found)
			},
		},
		{
			name: "success - entries reported live publish once, not again at the end",
			runner: &stubRunner{run: func(_ context.Context, input assistantdomain.TurnInput, _ func(string)) (assistantdomain.TurnOutcome, error) {
				entry := assistantdomain.TraceEntry{Kind: "tool", Tool: "site.summary", Text: "Called site.summary"}
				if input.OnTrace != nil {
					input.OnTrace(entry)
				}
				return assistantdomain.TurnOutcome{
					Text:  "done",
					Trace: []assistantdomain.TraceEntry{entry},
				}, nil
			}},
			check: func(t *testing.T, pub *stubPublisher) {
				count := 0
				for _, event := range pub.events {
					if event.Type == assistantdomain.EventTraceAdded {
						count++
					}
				}
				assert.Equal(t, 1, count)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			conv := seedConversation(repo, 1, "Chat")
			seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
			assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
			pub := &stubPublisher{}
			service := newService(repo,
				assistantdomain.WithTurnRunner(tt.runner),
				assistantdomain.WithPublisher(pub),
			)
			require.NoError(t, service.RunTurn(context.Background(), newActor(1), conv.ID, assistant.ID))
			tt.check(t, pub)
		})
	}
}

func TestServiceRunTurnTraceSavedMidTurn(t *testing.T) {
	tests := []struct {
		name     string
		wantTool string
		wantErr  bool
	}{
		{
			name:     "success - partial save mid-turn carries the trace so far",
			wantTool: "site.summary",
			wantErr:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			conv := seedConversation(repo, 1, "Chat")
			seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
			assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
			now := fixedNow
			entry := assistantdomain.TraceEntry{Kind: assistantdomain.TraceKindStatus, Text: "Checking", Tool: "site.summary"}
			var midTrace []assistantdomain.TraceEntry
			runner := &stubRunner{run: func(_ context.Context, input assistantdomain.TurnInput, onDelta func(string)) (assistantdomain.TurnOutcome, error) {
				if input.OnTrace != nil {
					input.OnTrace(entry)
				}
				now = now.Add(time.Second)
				onDelta("partial")
				// The partial save inside onDelta is what a refresh
				// mid-turn would reopen from.
				midTrace = slices.Clone(repo.msgs[assistant.ID].Trace)
				return assistantdomain.TurnOutcome{Text: "partial"}, nil
			}}
			service := newService(repo,
				assistantdomain.WithClock(func() time.Time { return now }),
				assistantdomain.WithTurnRunner(runner),
				assistantdomain.WithPublisher(&stubPublisher{}),
			)
			err := service.RunTurn(context.Background(), newActor(1), conv.ID, assistant.ID)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.Len(t, midTrace, 1)
			assert.Equal(t, tt.wantTool, midTrace[0].Tool)
		})
	}
}

func TestServiceRunTurnStatusTraceClearsPartial(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "success - status trace clears the streamed lead-in",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			conv := seedConversation(repo, 1, "Chat")
			seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
			assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
			now := fixedNow
			pub := &stubPublisher{}
			statusEntry := assistantdomain.TraceEntry{Kind: assistantdomain.TraceKindStatus, Text: "Checking themes"}
			var midText string
			var sawResetDelta bool
			runner := &stubRunner{run: func(_ context.Context, input assistantdomain.TurnInput, onDelta func(string)) (assistantdomain.TurnOutcome, error) {
				now = now.Add(time.Second)
				onDelta("Checking themes")
				if input.OnTrace != nil {
					input.OnTrace(statusEntry)
				}
				for _, event := range pub.events {
					if event.Type == assistantdomain.EventMessageDelta && string(event.Payload) != "" {
						var payload map[string]any
						if err := json.Unmarshal(event.Payload, &payload); err == nil && payload["text"] == "" {
							sawResetDelta = true
						}
					}
				}
				now = now.Add(time.Second)
				onDelta("Hello")
				midText = repo.msgs[assistant.ID].Text
				return assistantdomain.TurnOutcome{
					Text:  "Hello",
					Trace: []assistantdomain.TraceEntry{statusEntry},
				}, nil
			}}
			service := newService(repo,
				assistantdomain.WithClock(func() time.Time { return now }),
				assistantdomain.WithTurnRunner(runner),
				assistantdomain.WithPublisher(pub),
			)
			err := service.RunTurn(context.Background(), newActor(1), conv.ID, assistant.ID)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.True(t, sawResetDelta)
			assert.Equal(t, "Hello", midText)
			assert.Equal(t, "Hello", repo.msgs[assistant.ID].Text)
			assert.Equal(t, assistantdomain.MessageStateComplete, repo.msgs[assistant.ID].State)
		})
	}
}

func TestServiceRunApplyPublishesStages(t *testing.T) {
	tests := []struct {
		name        string
		reportStage string
		wantStages  []string
	}{
		{
			name:        "success - tool stage publishes after working",
			reportStage: "validating",
			wantStages:  []string{"working", "validating"},
		},
		{
			name:        "success - working publishes even when the tool reports nothing",
			reportStage: "",
			wantStages:  []string{"working"},
		},
		{
			name:        "success - duplicate working stage from the tool is not published again",
			reportStage: "working",
			wantStages:  []string{"working"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			conv := seedConversation(repo, 1, "Chat")
			prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplying)
			catalog := changeCatalog()
			catalog.reportStage = tt.reportStage
			pub := &stubPublisher{}
			service := newService(repo,
				assistantdomain.WithCatalog(catalog),
				assistantdomain.WithPublisher(pub),
			)
			got, err := service.RunProposal(context.Background(), newActor(1), prop.ID)
			require.NoError(t, err)
			assert.Equal(t, assistantdomain.ProposalApplied, got.State)
			var stages []string
			for _, event := range pub.events {
				if event.Type != assistantdomain.EventProposalUpserted {
					continue
				}
				var payload assistantdomain.Proposal
				require.NoError(t, json.Unmarshal(event.Payload, &payload))
				if payload.Stage != "" {
					stages = append(stages, payload.Stage)
				}
			}
			assert.Equal(t, tt.wantStages, stages)
		})
	}
}

func TestServiceFollowUpActivateClearsFollowups(t *testing.T) {
	tests := []struct {
		name  string
		setup func(repo *fakeRepo) int64
	}{
		{
			name: "success - original card keeps no follow-up or undo after activate",
			setup: func(repo *fakeRepo) int64 {
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplied)
				repo.props[prop.ID].Followups = json.RawMessage(`[{"action":"activate","label":"Activate"}]`)
				repo.props[prop.ID].Undo = json.RawMessage(`{"theme":"candle-shop","action":"delete"}`)
				return prop.ID
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			propID := tt.setup(repo)
			pub := &stubPublisher{}
			service := newService(repo,
				assistantdomain.WithCatalog(changeCatalog()),
				assistantdomain.WithPublisher(pub),
			)
			record, err := service.FollowUp(context.Background(), newActor(1), propID, assistantdomain.FollowUpActivate)
			require.NoError(t, err)
			require.NotNil(t, record)
			assert.Equal(t, assistantdomain.ProposalFollowup, record.Kind)
			original := repo.props[propID]
			require.NotNil(t, original)
			assert.Equal(t, assistantdomain.ProposalApplied, original.State)
			assert.Empty(t, original.Followups)
			// The undo would delete the now-live theme; it is gone, and
			// the follow-up record carries the way back instead.
			assert.Empty(t, original.Undo)
			lastOriginal := -1
			for i, event := range pub.events {
				if event.Type != assistantdomain.EventProposalUpserted {
					continue
				}
				var payload assistantdomain.Proposal
				require.NoError(t, json.Unmarshal(event.Payload, &payload))
				if payload.ID == propID {
					lastOriginal = i
					assert.Empty(t, payload.Followups)
					assert.Empty(t, payload.Undo)
				}
			}
			assert.NotEqual(t, -1, lastOriginal)
		})
	}
}

func TestServiceConfirmLostRace(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(repo *fakeRepo)
		run     func(service *assistantdomain.Service, propID int64) error
		wantErr bool
	}{
		{
			name: "error - second confirm loses the conditional race",
			setup: func(repo *fakeRepo) {
				repo.forceNoTransition = true
			},
			run: func(service *assistantdomain.Service, propID int64) error {
				_, err := service.ConfirmProposal(context.Background(), newActor(1), propID)
				assert.ErrorIs(t, err, assistantdomain.ErrProposalNotPending)
				return err
			},
			wantErr: true,
		},
		{
			name: "error - reject loses the conditional race",
			setup: func(repo *fakeRepo) {
				repo.forceNoTransition = true
			},
			run: func(service *assistantdomain.Service, propID int64) error {
				_, err := service.RejectProposal(context.Background(), newActor(1), propID)
				assert.ErrorIs(t, err, assistantdomain.ErrProposalNotPending)
				return err
			},
			wantErr: true,
		},
		{
			name: "error - retry loses the conditional race",
			setup: func(repo *fakeRepo) {
				repo.forceNoTransition = true
			},
			run: func(service *assistantdomain.Service, propID int64) error {
				_, err := service.FollowUp(context.Background(), newActor(1), propID, assistantdomain.FollowUpRetry)
				assert.ErrorIs(t, err, assistantdomain.ErrProposalNotPending)
				return err
			},
			wantErr: true,
		},
		{
			name: "error - undo loses the conditional race",
			setup: func(repo *fakeRepo) {
				repo.forceNoTransition = true
			},
			run: func(service *assistantdomain.Service, propID int64) error {
				_, err := service.FollowUp(context.Background(), newActor(1), propID, assistantdomain.FollowUpUndo)
				assert.ErrorIs(t, err, assistantdomain.ErrProposalNotPending)
				return err
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			conv := seedConversation(repo, 1, "Chat")
			state := assistantdomain.ProposalProposed
			if tt.name == "error - retry loses the conditional race" {
				state = assistantdomain.ProposalFailed
			}
			if tt.name == "error - undo loses the conditional race" {
				state = assistantdomain.ProposalApplied
			}
			propID := seedProposal(repo, conv.ID, state).ID
			tt.setup(repo)
			service := newService(repo,
				assistantdomain.WithCatalog(changeCatalog()),
				assistantdomain.WithPublisher(&stubPublisher{}),
			)
			err := tt.run(service, propID)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestServiceTerminalSaveOnCancelledContext(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T)
	}{
		{
			name: "success - completed turn saves past a context cancelled mid-run",
			run: func(t *testing.T) {
				repo := newFakeRepo()
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				var cancelParent context.CancelFunc
				runner := &stubRunner{run: func(_ context.Context, _ assistantdomain.TurnInput, _ func(string)) (assistantdomain.TurnOutcome, error) {
					cancelParent()
					return assistantdomain.TurnOutcome{Text: "answer"}, nil
				}}
				service := newService(repo,
					assistantdomain.WithTurnRunner(runner),
					assistantdomain.WithPublisher(&stubPublisher{}),
				)
				ctx, cancel := context.WithCancel(context.Background())
				cancelParent = cancel
				require.NoError(t, service.RunTurn(ctx, newActor(1), conv.ID, assistant.ID))
				assert.Equal(t, assistantdomain.MessageStateComplete, repo.msgs[assistant.ID].State)
			},
		},
		{
			name: "success - applied proposal saves past a context cancelled mid-apply",
			run: func(t *testing.T) {
				repo := newFakeRepo()
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplying)
				var cancelParent context.CancelFunc
				catalog := changeCatalog()
				catalog.apply = func(proposal assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
					cancelParent()
					return assistantdomain.ApplyOutcome{Label: "ready", Result: json.RawMessage(`{"theme":"candle-shop"}`)}, nil
				}
				service := newService(repo,
					assistantdomain.WithCatalog(catalog),
					assistantdomain.WithPublisher(&stubPublisher{}),
				)
				ctx, cancel := context.WithCancel(context.Background())
				cancelParent = cancel
				_, err := service.RunProposal(ctx, newActor(1), prop.ID)
				require.NoError(t, err)
				assert.Equal(t, assistantdomain.ProposalApplied, repo.props[prop.ID].State)
			},
		},
		{
			name: "success - failed proposal saves past a context cancelled mid-apply",
			run: func(t *testing.T) {
				repo := newFakeRepo()
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplying)
				var cancelParent context.CancelFunc
				catalog := changeCatalog()
				catalog.apply = func(proposal assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
					cancelParent()
					return assistantdomain.ApplyOutcome{}, errBoom
				}
				service := newService(repo,
					assistantdomain.WithCatalog(catalog),
					assistantdomain.WithPublisher(&stubPublisher{}),
				)
				ctx, cancel := context.WithCancel(context.Background())
				cancelParent = cancel
				got, err := service.RunProposal(ctx, newActor(1), prop.ID)
				require.NoError(t, err)
				assert.Equal(t, assistantdomain.ProposalFailed, got.State)
				assert.Equal(t, assistantdomain.ProposalFailed, repo.props[prop.ID].State)
				assert.Equal(t, assistantdomain.ErrorCodeApplyFailed, got.ErrorCode)
				assert.Equal(t, "The change could not be applied. Please try again.", got.ErrorMessage)
			},
		},
		{
			name: "success - stopped turn saves past a caller disconnect mid-run",
			run: func(t *testing.T) {
				repo := newFakeRepo()
				conv := seedConversation(repo, 1, "Chat")
				seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
				assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				var cancelParent context.CancelFunc
				runner := &stubRunner{run: func(ctx context.Context, _ assistantdomain.TurnInput, onDelta func(string)) (assistantdomain.TurnOutcome, error) {
					onDelta("partial")
					cancelParent()
					return assistantdomain.TurnOutcome{}, ctx.Err()
				}}
				service := newService(repo,
					assistantdomain.WithTurnRunner(runner),
					assistantdomain.WithPublisher(&stubPublisher{}),
				)
				ctx, cancel := context.WithCancel(context.Background())
				cancelParent = cancel
				require.NoError(t, service.RunTurn(ctx, newActor(1), conv.ID, assistant.ID))
				assert.Equal(t, assistantdomain.MessageStateStopped, repo.msgs[assistant.ID].State)
				assert.Equal(t, "partial", repo.msgs[assistant.ID].Text)
			},
		},
		{
			name: "success - activate follow-up saves past a context cancelled mid-follow-up",
			run: func(t *testing.T) {
				repo := newFakeRepo()
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplied)
				repo.props[prop.ID].Followups = json.RawMessage(`[{"action":"activate","label":"Activate"}]`)
				var cancelParent context.CancelFunc
				catalog := changeCatalog()
				catalog.followUp = func(_ assistantdomain.Proposal, _ string) (assistantdomain.ApplyOutcome, error) {
					cancelParent()
					return assistantdomain.ApplyOutcome{
						Label:  "Theme Candle Shop is live",
						Result: json.RawMessage(`{"theme":"candle-shop"}`),
						Undo:   json.RawMessage(`{"previous":""}`),
					}, nil
				}
				service := newService(repo,
					assistantdomain.WithCatalog(catalog),
					assistantdomain.WithPublisher(&stubPublisher{}),
				)
				ctx, cancel := context.WithCancel(context.Background())
				cancelParent = cancel
				record, err := service.FollowUp(ctx, newActor(1), prop.ID, assistantdomain.FollowUpActivate)
				require.NoError(t, err)
				// The tool call rode a cancellation-surviving context,
				// not the (now cancelled) request context.
				require.NotNil(t, catalog.followUpCtx)
				assert.NoError(t, catalog.followUpCtx.Err())
				assert.Equal(t, assistantdomain.ProposalFollowup, record.Kind)
				assert.Equal(t, assistantdomain.ProposalApplied, repo.props[prop.ID].State)
				assert.Empty(t, repo.props[prop.ID].Followups)
			},
		},
		{
			name: "success - activate claim releases past a context cancelled mid-follow-up",
			run: func(t *testing.T) {
				repo := newFakeRepo()
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplied)
				var cancelParent context.CancelFunc
				catalog := changeCatalog()
				catalog.followUp = func(_ assistantdomain.Proposal, _ string) (assistantdomain.ApplyOutcome, error) {
					cancelParent()
					return assistantdomain.ApplyOutcome{}, errBoom
				}
				service := newService(repo,
					assistantdomain.WithCatalog(catalog),
					assistantdomain.WithPublisher(&stubPublisher{}),
				)
				ctx, cancel := context.WithCancel(context.Background())
				cancelParent = cancel
				_, err := service.FollowUp(ctx, newActor(1), prop.ID, assistantdomain.FollowUpActivate)
				require.ErrorIs(t, err, errBoom)
				assert.Equal(t, assistantdomain.ProposalApplied, repo.props[prop.ID].State)
			},
		},
		{
			name: "success - undo claim releases past a context cancelled mid-undo",
			run: func(t *testing.T) {
				repo := newFakeRepo()
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplied)
				var cancelParent context.CancelFunc
				catalog := changeCatalog()
				catalog.undo = func(_ assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
					cancelParent()
					return assistantdomain.ApplyOutcome{}, errBoom
				}
				service := newService(repo,
					assistantdomain.WithCatalog(catalog),
					assistantdomain.WithPublisher(&stubPublisher{}),
				)
				ctx, cancel := context.WithCancel(context.Background())
				cancelParent = cancel
				_, err := service.FollowUp(ctx, newActor(1), prop.ID, assistantdomain.FollowUpUndo)
				require.ErrorIs(t, err, errBoom)
				assert.Equal(t, assistantdomain.ProposalApplied, repo.props[prop.ID].State)
			},
		},
		{
			name: "success - undo records past a context cancelled mid-undo",
			run: func(t *testing.T) {
				repo := newFakeRepo()
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplied)
				var cancelParent context.CancelFunc
				catalog := changeCatalog()
				catalog.undo = func(_ assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
					cancelParent()
					return assistantdomain.ApplyOutcome{Label: "Undone"}, nil
				}
				service := newService(repo,
					assistantdomain.WithCatalog(catalog),
					assistantdomain.WithPublisher(&stubPublisher{}),
				)
				ctx, cancel := context.WithCancel(context.Background())
				cancelParent = cancel
				record, err := service.FollowUp(ctx, newActor(1), prop.ID, assistantdomain.FollowUpUndo)
				require.NoError(t, err)
				require.NotNil(t, catalog.undoCtx)
				assert.NoError(t, catalog.undoCtx.Err())
				assert.Equal(t, assistantdomain.ProposalUndo, record.Kind)
				assert.Equal(t, assistantdomain.ProposalUndone, repo.props[prop.ID].State)
			},
		},
		{
			name: "error - activate release failure is returned",
			run: func(t *testing.T) {
				repo := newFakeRepo()
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplied)
				repo.fail["updateProposalIfState"] = 2
				catalog := changeCatalog()
				catalog.followUp = func(_ assistantdomain.Proposal, _ string) (assistantdomain.ApplyOutcome, error) {
					return assistantdomain.ApplyOutcome{}, errBoom
				}
				service := newService(repo,
					assistantdomain.WithCatalog(catalog),
					assistantdomain.WithPublisher(&stubPublisher{}),
				)
				_, err := service.FollowUp(context.Background(), newActor(1), prop.ID, assistantdomain.FollowUpActivate)
				require.Error(t, err)
				assert.Contains(t, err.Error(), "failed to release proposal after follow-up failure")
			},
		},
		{
			name: "error - undo release failure is returned",
			run: func(t *testing.T) {
				repo := newFakeRepo()
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplied)
				repo.fail["updateProposalIfState"] = 2
				catalog := changeCatalog()
				catalog.undo = func(_ assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
					return assistantdomain.ApplyOutcome{}, errBoom
				}
				service := newService(repo,
					assistantdomain.WithCatalog(catalog),
					assistantdomain.WithPublisher(&stubPublisher{}),
				)
				_, err := service.FollowUp(context.Background(), newActor(1), prop.ID, assistantdomain.FollowUpUndo)
				require.Error(t, err)
				assert.Contains(t, err.Error(), "failed to release proposal after undo failure")
			},
		},
		{
			name: "error - activate record and release failures are returned",
			run: func(t *testing.T) {
				repo := newFakeRepo()
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplied)
				repo.fail["createProposal"] = 2
				repo.fail["updateProposalIfState"] = 2
				service := newService(repo,
					assistantdomain.WithCatalog(changeCatalog()),
					assistantdomain.WithPublisher(&stubPublisher{}),
				)
				_, err := service.FollowUp(context.Background(), newActor(1), prop.ID, assistantdomain.FollowUpActivate)
				require.Error(t, err)
				assert.Contains(t, err.Error(), "failed to record follow-up")
				assert.Contains(t, err.Error(), "failed to release proposal after follow-up failure")
			},
		},
		{
			name: "error - undo record failure leaves the source undone",
			run: func(t *testing.T) {
				repo := newFakeRepo()
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplied)
				repo.fail["createProposal"] = 2
				service := newService(repo,
					assistantdomain.WithCatalog(changeCatalog()),
					assistantdomain.WithPublisher(&stubPublisher{}),
				)
				_, err := service.FollowUp(context.Background(), newActor(1), prop.ID, assistantdomain.FollowUpUndo)
				require.Error(t, err)
				assert.Contains(t, err.Error(), "failed to record follow-up")
				// The undo tool already ran, so the site matches
				// undone; reverting to applied would offer a live
				// Undo against the reverted site.
				assert.Equal(t, assistantdomain.ProposalUndone, repo.props[prop.ID].State)
			},
		},
		{
			name: "success - activate final save failure falls back to unconditional save",
			run: func(t *testing.T) {
				repo := newFakeRepo()
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplied)
				repo.props[prop.ID].Followups = json.RawMessage(`[{"action":"activate","label":"Activate"}]`)
				repo.props[prop.ID].Undo = json.RawMessage(`{"theme":"candle-shop","action":"delete"}`)
				repo.fail["updateProposalIfState"] = 2
				service := newService(repo,
					assistantdomain.WithCatalog(changeCatalog()),
					assistantdomain.WithPublisher(&stubPublisher{}),
				)
				record, err := service.FollowUp(context.Background(), newActor(1), prop.ID, assistantdomain.FollowUpActivate)
				require.NoError(t, err)
				require.NotNil(t, record)
				assert.Equal(t, assistantdomain.ProposalFollowup, record.Kind)
				assert.Equal(t, assistantdomain.ProposalApplied, repo.props[prop.ID].State)
				assert.Empty(t, repo.props[prop.ID].Followups)
				assert.Empty(t, repo.props[prop.ID].Undo)
			},
		},
		{
			name: "error - activate final save and fallback failure are returned",
			run: func(t *testing.T) {
				repo := newFakeRepo()
				conv := seedConversation(repo, 1, "Chat")
				prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplied)
				repo.fail["updateProposalIfState"] = 2
				repo.fail["updateProposal"] = 1
				service := newService(repo,
					assistantdomain.WithCatalog(changeCatalog()),
					assistantdomain.WithPublisher(&stubPublisher{}),
				)
				_, err := service.FollowUp(context.Background(), newActor(1), prop.ID, assistantdomain.FollowUpActivate)
				require.Error(t, err)
				assert.Contains(t, err.Error(), "failed to save applied proposal after follow-up")
				assert.Contains(t, err.Error(), "failed to save applied proposal unconditionally after follow-up")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, tt.run)
	}
}

func TestServiceStartTurnConcurrent(t *testing.T) {
	tests := []struct {
		name          string
		conversations int
		senders       int
		wantStarted   int
	}{
		{
			name:          "error - racing sends on one conversation start exactly one turn",
			conversations: 1,
			senders:       8,
			wantStarted:   1,
		},
		{
			name:          "success - racing sends on two conversations start one turn each",
			conversations: 2,
			senders:       4,
			wantStarted:   2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			convIDs := make([]int64, 0, tt.conversations)
			for range tt.conversations {
				convIDs = append(convIDs, seedConversation(repo, 1, "Chat").ID)
			}
			service := newService(repo, assistantdomain.WithPublisher(&stubPublisher{}))
			total := tt.conversations * tt.senders
			results := make(chan error, total)
			var wg sync.WaitGroup
			for i := range total {
				wg.Go(func() {
					_, _, _, err := service.StartTurn(context.Background(), newActor(1), convIDs[i%len(convIDs)], "hello", "", "")
					results <- err
				})
			}
			wg.Wait()
			close(results)
			started := 0
			inProgress := 0
			for err := range results {
				if err == nil {
					started++
					continue
				}
				require.ErrorIs(t, err, assistantdomain.ErrTurnInProgress)
				inProgress++
			}
			assert.Equal(t, tt.wantStarted, started)
			assert.Equal(t, total-tt.wantStarted, inProgress)
			pending := 0
			for _, msg := range repo.msgs {
				if msg.Role == assistantdomain.RoleAssistant && msg.State == assistantdomain.MessageStatePending {
					pending++
				}
			}
			assert.Equal(t, tt.wantStarted, pending)
		})
	}
}

func TestServiceRejectProposalStates(t *testing.T) {
	tests := []struct {
		name      string
		state     string
		wantState string
		wantErr   bool
	}{
		{
			name:      "success - reject failed proposal",
			state:     assistantdomain.ProposalFailed,
			wantState: assistantdomain.ProposalRejected,
		},
		{
			name:      "success - reject proposed proposal",
			state:     assistantdomain.ProposalProposed,
			wantState: assistantdomain.ProposalRejected,
		},
		{
			name:    "error - reject applied proposal",
			state:   assistantdomain.ProposalApplied,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			conv := seedConversation(repo, 1, "Chat")
			prop := seedProposal(repo, conv.ID, tt.state)
			service := newService(repo, assistantdomain.WithPublisher(&stubPublisher{}))
			got, err := service.RejectProposal(context.Background(), newActor(1), prop.ID)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantState, got.State)
			assert.Equal(t, tt.wantState, repo.props[prop.ID].State)
		})
	}
}

func TestServiceRunTurnToolTraceResetsPartial(t *testing.T) {
	tests := []struct {
		name     string
		wantText string
	}{
		{
			name:     "success - tool trace clears lead-in from failed reply",
			wantText: "answer",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			conv := seedConversation(repo, 1, "Chat")
			seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
			assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
			runner := &stubRunner{run: func(_ context.Context, input assistantdomain.TurnInput, onDelta func(string)) (assistantdomain.TurnOutcome, error) {
				onDelta("lead-in ")
				if input.OnTrace != nil {
					input.OnTrace(assistantdomain.TraceEntry{Kind: "tool", Tool: "site.summary", Text: "looked"})
				}
				onDelta("answer")
				return assistantdomain.TurnOutcome{}, errBoom
			}}
			pub := &stubPublisher{}
			service := newService(repo,
				assistantdomain.WithTurnRunner(runner),
				assistantdomain.WithPublisher(pub),
			)
			require.NoError(t, service.RunTurn(context.Background(), newActor(1), conv.ID, assistant.ID))
			msg := repo.msgs[assistant.ID]
			assert.Equal(t, assistantdomain.MessageStateFailed, msg.State)
			assert.Equal(t, tt.wantText, msg.Text)
			// The lead-in reset must reach live clients as a clearing
			// delta, not only in the stored final text.
			foundClearingDelta := false
			for _, event := range pub.events {
				if event.Type == assistantdomain.EventMessageDelta && strings.Contains(string(event.Payload), `"text":""`) {
					foundClearingDelta = true
				}
			}
			assert.True(t, foundClearingDelta)
		})
	}
}

func TestServiceRunTurnRoundResetClearsPartial(t *testing.T) {
	tests := []struct {
		name     string
		wantText string
		wantErr  bool
	}{
		{
			name:     "success - corrective round reset clears lead-in from failed reply",
			wantText: "answer",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			conv := seedConversation(repo, 1, "Chat")
			seedMessage(repo, conv.ID, assistantdomain.RoleOwner, assistantdomain.MessageStateComplete, "hello")
			assistant := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
			runner := &stubRunner{run: func(_ context.Context, input assistantdomain.TurnInput, onDelta func(string)) (assistantdomain.TurnOutcome, error) {
				onDelta("lead-in ")
				if input.OnRoundReset != nil {
					input.OnRoundReset()
				}
				onDelta("answer")
				return assistantdomain.TurnOutcome{}, errBoom
			}}
			pub := &stubPublisher{}
			service := newService(repo,
				assistantdomain.WithTurnRunner(runner),
				assistantdomain.WithPublisher(pub),
			)
			err := service.RunTurn(context.Background(), newActor(1), conv.ID, assistant.ID)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			msg := repo.msgs[assistant.ID]
			assert.Equal(t, assistantdomain.MessageStateFailed, msg.State)
			assert.Equal(t, tt.wantText, msg.Text)
			foundClearingDelta := false
			for _, event := range pub.events {
				if event.Type == assistantdomain.EventMessageDelta && strings.Contains(string(event.Payload), `"text":""`) {
					foundClearingDelta = true
				}
			}
			assert.True(t, foundClearingDelta)
		})
	}
}

func TestServiceRunProposalFailureMessageAndLog(t *testing.T) {
	tests := []struct {
		name        string
		apply       func(proposal assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error)
		wantMessage string
		wantLog     string
		wantErr     bool
	}{
		{
			name: "success - validation error shows its reason and logs the cause",
			apply: func(_ assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
				return assistantdomain.ApplyOutcome{}, &assistantdomain.ValidationError{Message: "theme candle-shop failed validation: missing templates/home.gohtml"}
			},
			wantMessage: "theme candle-shop failed validation: missing templates/home.gohtml",
			wantLog:     "theme candle-shop failed validation: missing templates/home.gohtml",
		},
		{
			name: "success - generic error stays generic on the card and logs the cause",
			apply: func(_ assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
				return assistantdomain.ApplyOutcome{}, errBoom
			},
			wantMessage: "The change could not be applied. Please try again.",
			wantLog:     "boom",
		},
		{
			name: "success - panic stays generic on the card and logs the cause",
			apply: func(_ assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
				panic("tool exploded")
			},
			wantMessage: "The change could not be applied. Please try again.",
			wantLog:     "tool exploded",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newFakeRepo()
			conv := seedConversation(repo, 1, "Chat")
			prop := seedProposal(repo, conv.ID, assistantdomain.ProposalApplying)
			logger := &stubLogger{}
			service := newService(repo,
				assistantdomain.WithCatalog(&stubCatalog{apply: tt.apply}),
				assistantdomain.WithLogger(logger),
				assistantdomain.WithPublisher(&stubPublisher{}),
			)
			got, err := service.RunProposal(context.Background(), newActor(1), prop.ID)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, assistantdomain.ProposalFailed, got.State)
			assert.Equal(t, tt.wantMessage, got.ErrorMessage)
			assert.Contains(t, logger.joined(), tt.wantLog)
		})
	}
}

func TestFakeRepoCopySemantics(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T)
	}{
		{
			name: "success - mutating a returned message leaves the stored one untouched",
			run: func(t *testing.T) {
				repo := newFakeRepo()
				conv := seedConversation(repo, 1, "Chat")
				stored := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "original")
				got, err := repo.GetMessage(context.Background(), stored.ID)
				require.NoError(t, err)
				got.State = assistantdomain.MessageStateFailed
				got.Text = "mutated"
				again, err := repo.GetMessage(context.Background(), stored.ID)
				require.NoError(t, err)
				assert.Equal(t, assistantdomain.MessageStatePending, again.State)
				assert.Equal(t, "original", again.Text)
			},
		},
		{
			name: "success - mutating a message after update leaves the stored one untouched",
			run: func(t *testing.T) {
				repo := newFakeRepo()
				conv := seedConversation(repo, 1, "Chat")
				stored := seedMessage(repo, conv.ID, assistantdomain.RoleAssistant, assistantdomain.MessageStatePending, "")
				got, err := repo.GetMessage(context.Background(), stored.ID)
				require.NoError(t, err)
				got.State = assistantdomain.MessageStateRunning
				got.Text = "saved"
				require.NoError(t, repo.UpdateMessage(context.Background(), got))
				got.State = assistantdomain.MessageStateStopped
				got.Text = "mutated after"
				again, err := repo.GetMessage(context.Background(), stored.ID)
				require.NoError(t, err)
				assert.Equal(t, assistantdomain.MessageStateRunning, again.State)
				assert.Equal(t, "saved", again.Text)
			},
		},
		{
			name: "success - mutating a listed proposal leaves the stored one untouched",
			run: func(t *testing.T) {
				repo := newFakeRepo()
				conv := seedConversation(repo, 1, "Chat")
				stored := seedProposal(repo, conv.ID, assistantdomain.ProposalProposed)
				listed, err := repo.ListProposalsByOwner(context.Background(), 1)
				require.NoError(t, err)
				require.Len(t, listed, 1)
				listed[0].State = assistantdomain.ProposalApplied
				listed[0].Arguments[0] = 'x'
				again, err := repo.GetProposal(context.Background(), stored.ID)
				require.NoError(t, err)
				assert.Equal(t, assistantdomain.ProposalProposed, again.State)
				assert.Equal(t, json.RawMessage(`{"name":"candle-shop"}`), again.Arguments)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, tt.run)
	}
}
