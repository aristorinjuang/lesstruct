package assistantwire

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	assistantapi "github.com/aristorinjuang/lesstruct/modules/assistant/api"
	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
)

var _ assistantapi.JobEnqueuer = (*AssistantJobs)(nil)

// UsageSink receives the provider-reported token usage of each finished
// assistant job. A host that meters assistant work subscribes here: the
// sink is called when the job ends, on success and on failure alike,
// with the total every model call in the job reported through
// jobs.ReportUsage. Core's edition leaves it nil.
//
// Two contract notes. The context handed over is detached from the
// job's budget (cancellation-free), so metering I/O still works when
// the job ended by expiring. And the call is synchronous, inside the
// job's run before its terminal state is stored — keep sinks fast, or
// hand off to a queue. Only job-run turns and applies report: runs the
// API executes inline (Prefer: wait, or a host with no job enqueuer)
// never reach this adapter.
type UsageSink interface {
	TurnEnded(ctx context.Context, actor assistantdomain.Actor, usage jobs.TokenUsage)
	ApplyEnded(ctx context.Context, actor assistantdomain.Actor, proposal assistantdomain.Proposal, usage jobs.TokenUsage)
}

// JobsOption configures an AssistantJobs.
type JobsOption func(*AssistantJobs)

// WithUsageSink attaches the host sink each finished job reports its
// usage to. A nil sink reports nowhere.
func WithUsageSink(sink UsageSink) JobsOption {
	return func(j *AssistantJobs) {
		j.sink = sink
	}
}

// AssistantJobs adapts the kernel job runner to the assistant API's
// JobEnqueuer seam. Each job runs under a fresh usage recorder attached
// to its context, so every model call the job makes — the turn loop's
// own calls and any generator an apply drives — accumulates into the
// total handed to the sink when the job ends.
type AssistantJobs struct {
	runner      *jobs.Runner
	service     *assistantdomain.Service
	turnBudget  int
	applyBudget int
	sink        UsageSink
}

// reportTurnUsage hands one finished turn's usage to the sink. The
// context is detached from the job budget so a job that ended by
// expiring still reports meterably, and a sink panic is contained:
// metering must never fail work that already landed.
func (j *AssistantJobs) reportTurnUsage(ctx context.Context, actor assistantdomain.Actor, recorder *jobs.UsageRecorder) {
	defer func() { _ = recover() }()
	j.sink.TurnEnded(context.WithoutCancel(ctx), actor, recorder.Usage())
}

// reportApplyUsage hands one finished apply's usage to the sink, with
// the same detached context and panic containment as reportTurnUsage.
func (j *AssistantJobs) reportApplyUsage(ctx context.Context, actor assistantdomain.Actor, proposal assistantdomain.Proposal, recorder *jobs.UsageRecorder) {
	defer func() { _ = recover() }()
	j.sink.ApplyEnded(context.WithoutCancel(ctx), actor, proposal, recorder.Usage())
}

// EnqueueTurn starts one assistant_turn job running the turn.
func (j *AssistantJobs) EnqueueTurn(
	ctx context.Context,
	actor assistantdomain.Actor,
	conversationID int64,
	messageID int64,
) (string, error) {
	job, err := j.runner.Enqueue(ctx, jobs.Job{Kind: "assistant_turn", BudgetSeconds: j.turnBudget}, func(jobCtx context.Context) (json.RawMessage, *jobs.JobError) {
		recorder := jobs.NewUsageRecorder()
		runCtx := jobs.WithUsageRecorder(jobCtx, recorder)
		if j.sink != nil {
			defer j.reportTurnUsage(runCtx, actor, recorder)
		}
		if err := j.service.RunTurn(runCtx, actor, conversationID, messageID); err != nil {
			return nil, &jobs.JobError{Status: http.StatusInternalServerError, Code: "turn_failed", Message: err.Error()}
		}
		return json.RawMessage(`{"ok":true}`), nil
	})
	if err != nil {
		return "", err
	}
	return job.ID, nil
}

// EnqueueApply starts one assistant_apply job running a confirmed
// proposal.
func (j *AssistantJobs) EnqueueApply(
	ctx context.Context,
	actor assistantdomain.Actor,
	proposalID int64,
) (string, error) {
	job, err := j.runner.Enqueue(ctx, jobs.Job{Kind: "assistant_apply", BudgetSeconds: j.applyBudget}, func(jobCtx context.Context) (json.RawMessage, *jobs.JobError) {
		recorder := jobs.NewUsageRecorder()
		runCtx := jobs.WithUsageRecorder(jobCtx, recorder)
		var proposal *assistantdomain.Proposal
		if j.sink != nil {
			defer func() {
				ended := proposal
				if ended == nil {
					// The apply refused before a proposal came back
					// (not pending, no catalog): report the stored
					// row when there is one, so the sink still sees
					// the job that ran.
					if fetched, err := j.service.GetProposal(context.WithoutCancel(runCtx), actor, proposalID); err == nil {
						ended = fetched
					}
				}
				if ended != nil {
					j.reportApplyUsage(runCtx, actor, *ended, recorder)
				}
			}()
		}
		var err error
		proposal, err = j.service.RunProposal(runCtx, actor, proposalID)
		if err != nil {
			return nil, &jobs.JobError{Status: http.StatusInternalServerError, Code: "apply_failed", Message: err.Error()}
		}
		return json.RawMessage(`{"ok":true}`), nil
	})
	if err != nil {
		return "", err
	}
	// The job ID is deliberately not written back onto the proposal: the
	// apply job can finish before the write lands, and a read-modify-write
	// snapshot would revert the applied proposal (and wipe its result).
	return job.ID, nil
}

// NewAssistantJobs builds the job adapter over a runner and the service.
func NewAssistantJobs(
	runner *jobs.Runner,
	service *assistantdomain.Service,
	turnBudget int,
	applyBudget int,
	opts ...JobsOption,
) *AssistantJobs {
	j := &AssistantJobs{
		runner:      runner,
		service:     service,
		turnBudget:  turnBudget,
		applyBudget: applyBudget,
	}
	for _, opt := range opts {
		opt(j)
	}
	return j
}
