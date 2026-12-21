package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	plugingendomain "github.com/aristorinjuang/lesstruct/modules/plugingen/domain"
	"github.com/go-chi/chi/v5"
)

const (
	// maxBriefChars caps the generation brief at 5,000 runes.
	maxBriefChars = 5000
	// maxGenerateBodyBytes caps the generate request body at 32 KiB.
	maxGenerateBodyBytes = 32 << 10
	// defaultGenerationBudget bounds one plugin generation end to end when
	// neither a host override nor the generation service reports a budget:
	// four rounds (the generation, one re-ask of a malformed response, and
	// two repairs), each a first attempt plus a doubled-budget retry, each
	// call windowed by its token budget at the default 100 tokens/second
	// (65536 tokens → 655s, 131072 → 1310s; 4 × (655 + 1310) = 7860s).
	defaultGenerationBudget = 7860 * time.Second
	// defaultReviseBudget bounds one plugin revision end to end when
	// neither a host override nor the generation service reports a
	// revision budget: five rounds (one more than generation, for the
	// revise path's malformed-response re-ask on top of the same
	// first-call-plus-repairs shape), each a first attempt plus a
	// doubled-budget retry, each call windowed as above
	// (5 × (655 + 1310) = 9825s).
	defaultReviseBudget = 9825 * time.Second
	// maxConcurrentGenerations bounds server-wide parallel generations.
	maxConcurrentGenerations = 2
	// buildTimeout bounds one server-side plugin build end to end: TinyGo
	// cold compiles can run past a minute, so the budget carries headroom.
	buildTimeout = 5 * time.Minute
	// maxConcurrentBuilds bounds server-wide parallel builds to one: a
	// compiler saturates a core, and builds are rare admin operations.
	maxConcurrentBuilds = 1
	// maxQueuedGenerations bounds generation jobs waiting for a free slot.
	maxQueuedGenerations = 8
	// maxQueuedBuilds bounds build jobs waiting for the build slot.
	maxQueuedBuilds = 4
	// jobKindGenerate is the jobs kind for plugin generations.
	jobKindGenerate = "plugin_generate"
	// jobKindRevise is the jobs kind for plugin revisions.
	jobKindRevise = "plugin_revise"
	// maxReviseBodyBytes caps the revise request body at 64 KiB: the
	// feedback contract (20 items × 500 runes) needs headroom for
	// multi-byte runes plus JSON overhead.
	maxReviseBodyBytes = 64 << 10
	// jobKindBuild is the jobs kind for plugin builds.
	jobKindBuild = "plugin_build"
	// asyncByDefault selects the 202 answer without a Prefer header. It is
	// false in v1.12 so existing clients keep today's behaviour; Prefer:
	// respond-async opts in, Prefer: wait always waits.
	asyncByDefault = false
)

var (
	// generateSemaphore bounds parallel AI generations server-wide so one
	// curious admin cannot torch the AI quota.
	generateSemaphore = make(chan struct{}, maxConcurrentGenerations)
	// buildSemaphore bounds parallel server-side builds server-wide.
	buildSemaphore = make(chan struct{}, maxConcurrentBuilds)
)

// generateRequest is the JSON body for the generate endpoint.
type generateRequest struct {
	Description  string   `json:"description"`
	Language     string   `json:"language"`
	Hooks        []string `json:"hooks"`
	Capabilities []string `json:"capabilities"`
}

// reviseRequest is the JSON body for the revise endpoint.
type reviseRequest struct {
	Feedback []string `json:"feedback"`
}

// projectResponse is the JSON projection of a generated project.
type projectResponse struct {
	Name          string            `json:"name"`
	Language      string            `json:"language"`
	Hooks         []string          `json:"hooks"`
	Capabilities  []string          `json:"capabilities"`
	HTTPPatterns  []string          `json:"httpPatterns,omitempty"`
	DBPermissions []string          `json:"dbPermissions,omitempty"`
	Rationale     string            `json:"rationale"`
	Files         map[string]string `json:"files"`
}

// findingResponse is the JSON projection of a validation finding.
type findingResponse struct {
	Rule     string `json:"rule"`
	Severity string `json:"severity"`
	Message  string `json:"message"`
}

// validationResponse is the JSON projection of a validation report.
type validationResponse struct {
	Valid    bool              `json:"valid"`
	Findings []findingResponse `json:"findings"`
}

// queueResponse is the JSON projection of a queue snapshot.
type queueResponse struct {
	Running int `json:"running"`
	Waiting int `json:"waiting"`
}

// installedProjectResponse is the JSON projection of an installed project.
type installedProjectResponse struct {
	Name      string   `json:"name"`
	Language  string   `json:"language"`
	Hooks     []string `json:"hooks"`
	CreatedAt string   `json:"createdAt"`
	Source    string   `json:"source"`
	Revision  int      `json:"revision"`
	RevisedAt string   `json:"revisedAt,omitempty"`
}

// generationErrorDetails is the error.details payload for a failed
// generation: the final validation report plus the run's token usage.
type generationErrorDetails struct {
	Valid    bool              `json:"valid"`
	Findings []findingResponse `json:"findings"`
	Usage    *jobs.TokenUsage  `json:"usage,omitempty"`
}

func toProjectResponse(project plugingendomain.Project) projectResponse {
	return projectResponse{
		Name:          project.Name,
		Language:      project.Language,
		Hooks:         project.Hooks,
		Capabilities:  project.Capabilities,
		HTTPPatterns:  project.HTTPPatterns,
		DBPermissions: project.DBPermissions,
		Rationale:     project.Rationale,
		Files:         project.Files,
	}
}

func toValidationResponse(report plugingendomain.ValidationReport) validationResponse {
	findings := make([]findingResponse, 0, len(report.Findings))
	for _, finding := range report.Findings {
		findings = append(findings, findingResponse{
			Rule:     finding.Rule,
			Severity: finding.Severity,
			Message:  finding.Message,
		})
	}
	return validationResponse{
		Valid:    report.Valid,
		Findings: findings,
	}
}

// toGenerationErrorDetails assembles the failure details: the final report
// and, when any model call reported usage, the run's accumulated tokens.
func toGenerationErrorDetails(report plugingendomain.ValidationReport, usage jobs.TokenUsage) generationErrorDetails {
	validation := toValidationResponse(report)
	details := generationErrorDetails{
		Valid:    validation.Valid,
		Findings: validation.Findings,
	}
	if usage != (jobs.TokenUsage{}) {
		details.Usage = &usage
	}
	return details
}

func toInstalledProjectResponse(project plugingendomain.InstalledProject) installedProjectResponse {
	response := installedProjectResponse{
		Name:      project.Name,
		Language:  project.Language,
		Hooks:     project.Hooks,
		CreatedAt: project.CreatedAt.Format(time.RFC3339),
		Source:    project.Source,
		Revision:  project.Revision,
	}
	if !project.RevisedAt.IsZero() {
		response.RevisedAt = project.RevisedAt.Format(time.RFC3339)
	}
	return response
}

func mapPluginError(err error) (int, string, string) {
	switch {
	case errors.Is(err, plugingendomain.ErrInvalidFeedback):
		return http.StatusUnprocessableEntity, "invalid_feedback", "Invalid feedback"
	case errors.Is(err, plugingendomain.ErrInvalidBrief):
		return http.StatusBadRequest, "invalid_brief", "Invalid brief"
	case errors.Is(err, plugingendomain.ErrInvalidHooks):
		return http.StatusBadRequest, "invalid_hooks", "Invalid hooks"
	case errors.Is(err, plugingendomain.ErrInvalidCapabilities):
		return http.StatusBadRequest, "invalid_capabilities", "Invalid capabilities"
	case errors.Is(err, plugingendomain.ErrInvalidProjectName):
		return http.StatusBadRequest, "invalid_project_name", "Invalid project name"
	case errors.Is(err, plugingendomain.ErrPathNotAllowed):
		return http.StatusBadRequest, "invalid_project", "Project contains disallowed paths"
	case errors.Is(err, plugingendomain.ErrSizeLimitExceeded):
		return http.StatusBadRequest, "project_too_large", "Project exceeds size limits"
	case errors.Is(err, plugingendomain.ErrProjectExists):
		return http.StatusConflict, "project_exists", "Project already exists"
	case errors.Is(err, plugingendomain.ErrProjectNotFound):
		return http.StatusNotFound, "project_not_found", "Project not found"
	case errors.Is(err, plugingendomain.ErrPluginInstalled):
		return http.StatusConflict, "plugin_exists", "Plugin is already installed"
	case errors.Is(err, plugingendomain.ErrBuildUnavailable):
		return http.StatusServiceUnavailable, "build_unavailable", "Plugin builds are not configured"
	case errors.Is(err, plugingendomain.ErrBuildFailed):
		return http.StatusInternalServerError, "build_failed", "Failed to build plugin"
	case errors.Is(err, plugingendomain.ErrGenerationUnavailable):
		return http.StatusServiceUnavailable, "generation_unavailable", "Plugin generation is not configured"
	case errors.Is(err, plugingendomain.ErrGenerationTimeout):
		return http.StatusGatewayTimeout, "generation_timeout", "The model took too long"
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout, "generation_timeout", "The model took too long"
	case errors.Is(err, plugingendomain.ErrOutputBudgetExhausted):
		return http.StatusInternalServerError, "output_budget_exhausted", "The model used its output budget on reasoning"
	case errors.Is(err, plugingendomain.ErrReviseTooLarge):
		return http.StatusUnprocessableEntity, "revise_too_large", "Previous files are too large to revise"
	case errors.Is(err, plugingendomain.ErrReviseGrantsChanged):
		return http.StatusUnprocessableEntity, "revise_grants_changed", "A revision keeps its hooks and capabilities; generate a new plugin instead"
	case errors.Is(err, plugingendomain.ErrProjectNotGenerated):
		return http.StatusUnprocessableEntity, "project_not_generated", "Only generated plugins can be revised"
	case errors.Is(err, plugingendomain.ErrGenerationFailed):
		return http.StatusInternalServerError, "generation_failed", "Failed to generate plugin"
	default:
		return http.StatusInternalServerError, "generation_failed", "Failed to generate plugin"
	}
}

// PluginService is the generation orchestration seam the handler drives. It
// mirrors the domain Service's persistence-facing methods so mocks stay
// narrow.
type PluginService interface {
	Generate(ctx context.Context, brief plugingendomain.Brief) (plugingendomain.Project, plugingendomain.ValidationReport, error)
	Revise(ctx context.Context, name string, feedback []string) (plugingendomain.Project, plugingendomain.ValidationReport, plugingendomain.Revision, error)
	Build(ctx context.Context, name string) (plugingendomain.BuildResult, error)
	List(ctx context.Context) ([]plugingendomain.InstalledProject, error)
	Get(ctx context.Context, name string) (plugingendomain.Project, error)
	Delete(ctx context.Context, name string) error
	Zip(ctx context.Context, name string) ([]byte, error)
}

// PluginStatusReader exposes loaded-plugin inspection for the read-only
// status endpoint. It is satisfied by the edition over the plugin system.
type PluginStatusReader interface {
	LoadedPlugins(ctx context.Context) []PluginStatus
}

// PluginStatus is one loaded plugin for the status projection.
type PluginStatus struct {
	Name   string   `json:"name"`
	Status string   `json:"status"`
	Hooks  []string `json:"hooks"`
}

// RoleCapabilities is the narrow role-registry seam this handler depends on.
// Core satisfies it with an adapter over *role.Service (which cannot be
// imported here); the users module implements it natively when it lands.
type RoleCapabilities interface {
	CanPublish(name string) bool
	IsAdmin(name string) bool
}

// PluginGenHandlerOption configures a PluginGenHandler. A role service makes
// the publish and admin capabilities config-driven; without one every
// authenticated user may call every endpoint (the legacy behavior).
type PluginGenHandlerOption func(*PluginGenHandler)

// WithRoleService attaches the config-driven role registry so generation and
// build are gated by CanPublish and management by IsAdmin.
func WithRoleService(rs RoleCapabilities) PluginGenHandlerOption {
	return func(h *PluginGenHandler) {
		h.roleService = rs
	}
}

// WithJobStore supplies the store generation and build jobs are recorded
// in. Without one the handler keeps an in-memory store.
func WithJobStore(store jobs.Store) PluginGenHandlerOption {
	return func(h *PluginGenHandler) {
		h.jobStore = store
	}
}

// WithJobObserver installs a callback invoked exactly once when a
// generation or build job ends, with the finished job.
func WithJobObserver(observe func(jobs.Job)) PluginGenHandlerOption {
	return func(h *PluginGenHandler) {
		h.observer = observe
	}
}

// WithGenerateTimeout sets the total time budget for one generation,
// replacing the budget derived from the per-call windows on both the job
// and wait paths. Builds keep their own budget. Non-positive values
// select the derived budget.
func WithGenerateTimeout(timeout time.Duration) PluginGenHandlerOption {
	return func(h *PluginGenHandler) {
		h.generateTimeout = timeout
	}
}

// PluginGenHandler serves the AI plugin generator surface: generate, list,
// download, delete, and status.
type PluginGenHandler struct {
	service         PluginService
	status          PluginStatusReader
	logger          kernel.Logger
	generateTimeout time.Duration
	buildTimeout    time.Duration
	roleService     RoleCapabilities
	jobStore        jobs.Store
	observer        func(jobs.Job)
	genRunner       *jobs.Runner
	buildRunner     *jobs.Runner
}

// publishAllowed reports whether the caller's role may generate or build.
// Without a role service every authenticated user may, matching the legacy
// behavior.
func (h *PluginGenHandler) publishAllowed(r *http.Request) bool {
	if h.roleService == nil {
		return true
	}
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok {
		return false
	}
	return slices.ContainsFunc(principal.Roles, func(role string) bool {
		return h.roleService.CanPublish(role)
	})
}

// adminAllowed reports whether the caller's role may manage projects. Without
// a role service every authenticated user may, matching the legacy behavior.
func (h *PluginGenHandler) adminAllowed(r *http.Request) bool {
	if h.roleService == nil {
		return true
	}
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok {
		return false
	}
	return slices.ContainsFunc(principal.Roles, func(role string) bool {
		return h.roleService.IsAdmin(role)
	})
}

func (h *PluginGenHandler) requirePrincipal(w http.ResponseWriter, r *http.Request) bool {
	if _, ok := kernel.PrincipalFromContext(r.Context()); !ok {
		sendErrorResponse(w, http.StatusUnauthorized, "unauthorized", "User not authenticated", nil)
		return false
	}
	return true
}

// generateTimeoutOrDefault resolves the total generation budget: the host
// override when set, else the budget the generation service reports (the
// sum of its per-call windows), else the derived default.
func (h *PluginGenHandler) generateTimeoutOrDefault() time.Duration {
	if h.generateTimeout > 0 {
		return h.generateTimeout
	}
	if provider, ok := h.service.(interface{ GenerationBudget() time.Duration }); ok {
		if budget := provider.GenerationBudget(); budget > 0 {
			return budget
		}
	}
	return defaultGenerationBudget
}

// generationBudgetSeconds converts the resolved budget to whole job
// budget seconds, rounding up so a positive sub-second budget never
// truncates to 0 (which the job runner reads as "no deadline").
func (h *PluginGenHandler) generationBudgetSeconds() int {
	budget := h.generateTimeoutOrDefault()
	if budget <= 0 {
		return 0
	}
	return int((budget + time.Second - 1) / time.Second)
}

// reviseTimeoutOrDefault resolves the total revision budget: the host
// override when set, else the budget the generation service reports
// for a revision (the sum of its per-call windows), else its
// generation budget, else the derived default.
func (h *PluginGenHandler) reviseTimeoutOrDefault() time.Duration {
	if h.generateTimeout > 0 {
		return h.generateTimeout
	}
	if provider, ok := h.service.(interface{ ReviseBudget() time.Duration }); ok {
		if budget := provider.ReviseBudget(); budget > 0 {
			return budget
		}
	}
	if provider, ok := h.service.(interface{ GenerationBudget() time.Duration }); ok {
		if budget := provider.GenerationBudget(); budget > 0 {
			return budget
		}
	}
	return defaultReviseBudget
}

// reviseBudgetSeconds converts the resolved revision budget to whole
// job budget seconds, rounding up like generationBudgetSeconds.
func (h *PluginGenHandler) reviseBudgetSeconds() int {
	budget := h.reviseTimeoutOrDefault()
	if budget <= 0 {
		return 0
	}
	return int((budget + time.Second - 1) / time.Second)
}

// queueSnapshot returns the queue depths of runner.
func (h *PluginGenHandler) queueSnapshot(runner *jobs.Runner) queueResponse {
	running, waiting := runner.Stats()
	return queueResponse{Running: running, Waiting: waiting}
}

// generationData is today's 200 data object for a generated project, plus
// the run's token usage when any model call reported it.
func (h *PluginGenHandler) generationData(project plugingendomain.Project, report plugingendomain.ValidationReport, usage jobs.TokenUsage) map[string]any {
	data := map[string]any{
		"project":    toProjectResponse(project),
		"validation": toValidationResponse(report),
	}
	if usage != (jobs.TokenUsage{}) {
		data["usage"] = usage
	}
	return data
}

// buildData is today's 200 data object for a plugin build.
func (h *PluginGenHandler) buildData(result plugingendomain.BuildResult) map[string]any {
	return map[string]any{
		"installed":       result.Installed,
		"requiresRestart": result.RequiresRestart,
	}
}

// runGeneration executes one generation job and maps its outcome.
func (h *PluginGenHandler) runGeneration(ctx context.Context, brief plugingendomain.Brief) (json.RawMessage, *jobs.JobError) {
	recorder := jobs.NewUsageRecorder()
	ctx = jobs.WithUsageRecorder(ctx, recorder)
	project, report, err := h.service.Generate(ctx, brief)
	usage := recorder.Usage()
	if err != nil {
		status, code, message := mapPluginError(err)
		h.logger.Error("Failed to generate plugin: %v", err)
		if errors.Is(err, plugingendomain.ErrGenerationTimeout) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, plugingendomain.ErrOutputBudgetExhausted) {
			// A timed-out or budget-exhausted repair must not surface the
			// previous draft's stale validation findings as the failure.
			report = plugingendomain.ValidationReport{}
		}
		details, _ := json.Marshal(toGenerationErrorDetails(report, usage))
		return nil, &jobs.JobError{Status: status, Code: code, Message: message, Details: details}
	}
	data, err := json.Marshal(h.generationData(project, report, usage))
	if err != nil {
		h.logger.Error("Failed to encode generated plugin: %v", err)
		return nil, &jobs.JobError{Status: http.StatusInternalServerError, Code: "generation_failed", Message: "Failed to generate plugin"}
	}
	return data, nil
}

// runBuild executes one build job and maps its outcome.
func (h *PluginGenHandler) runBuild(ctx context.Context, name string) (json.RawMessage, *jobs.JobError) {
	result, err := h.service.Build(ctx, name)
	if err != nil {
		status, code, message := mapPluginError(err)
		h.logger.Error("Failed to build plugin: %v", err)
		return nil, &jobs.JobError{Status: status, Code: code, Message: message}
	}
	data, err := json.Marshal(h.buildData(result))
	if err != nil {
		h.logger.Error("Failed to encode plugin build result: %v", err)
		return nil, &jobs.JobError{Status: http.StatusInternalServerError, Code: "build_failed", Message: "Failed to build plugin"}
	}
	return data, nil
}

// prefersAsyncFor reports whether this request takes the async answer.
func (h *PluginGenHandler) prefersAsyncFor(r *http.Request) bool {
	return jobs.PrefersAsync(r) || (asyncByDefault && !jobs.PrefersWait(r))
}

// generateAsync starts a generation job and answers 202 at once.
func (h *PluginGenHandler) generateAsync(w http.ResponseWriter, r *http.Request, brief plugingendomain.Brief) {
	job, err := h.genRunner.Enqueue(r.Context(), jobs.Job{
		Kind:          jobKindGenerate,
		BudgetSeconds: h.generationBudgetSeconds(),
	}, func(ctx context.Context) (json.RawMessage, *jobs.JobError) {
		return h.runGeneration(ctx, brief)
	})
	if errors.Is(err, jobs.ErrQueueFull) {
		sendErrorResponse(w, http.StatusTooManyRequests, "generation_queue_full", "Plugin generation queue is full", nil)
		return
	}
	if err != nil {
		h.logger.Error("Failed to enqueue plugin generation: %v", err)
		sendErrorResponse(w, http.StatusInternalServerError, "generation_failed", "Failed to generate plugin", nil)
		return
	}
	sendSuccessResponse(w, http.StatusAccepted, map[string]any{
		"jobId": job.ID,
		"state": string(job.State),
		"queue": h.queueSnapshot(h.genRunner),
	})
}

// generateAndWait runs one generation in the request, as before jobs.
func (h *PluginGenHandler) generateAndWait(w http.ResponseWriter, r *http.Request, brief plugingendomain.Brief) {
	select {
	case generateSemaphore <- struct{}{}:
		defer func() { <-generateSemaphore }()
	default:
		sendErrorResponse(w, http.StatusTooManyRequests, "generation_busy", "Plugin generation is busy", nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.generateTimeoutOrDefault())
	defer cancel()
	recorder := jobs.NewUsageRecorder()
	ctx = jobs.WithUsageRecorder(ctx, recorder)
	project, report, err := h.service.Generate(ctx, brief)
	usage := recorder.Usage()
	if err != nil {
		status, code, message := mapPluginError(err)
		h.logger.Error("Failed to generate plugin: %v", err)
		if errors.Is(err, plugingendomain.ErrGenerationTimeout) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, plugingendomain.ErrOutputBudgetExhausted) {
			report = plugingendomain.ValidationReport{}
		}
		sendErrorResponse(w, status, code, message, toGenerationErrorDetails(report, usage))
		return
	}
	sendSuccessResponse(w, http.StatusOK, h.generationData(project, report, usage))
}

// reviseData is the 200 data object for a revised project: the
// generation shape plus the new revision number.
func (h *PluginGenHandler) reviseData(project plugingendomain.Project, report plugingendomain.ValidationReport, revision plugingendomain.Revision, usage jobs.TokenUsage) map[string]any {
	data := h.generationData(project, report, usage)
	data["revision"] = revision.Number
	return data
}

// runRevision executes one revision job and maps its outcome.
func (h *PluginGenHandler) runRevision(ctx context.Context, name string, feedback []string) (json.RawMessage, *jobs.JobError) {
	recorder := jobs.NewUsageRecorder()
	ctx = jobs.WithUsageRecorder(ctx, recorder)
	project, report, revision, err := h.service.Revise(ctx, name, feedback)
	usage := recorder.Usage()
	if err != nil {
		status, code, message := mapPluginError(err)
		h.logger.Error("Failed to revise plugin: %v", err)
		if errors.Is(err, plugingendomain.ErrGenerationTimeout) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, plugingendomain.ErrOutputBudgetExhausted) {
			report = plugingendomain.ValidationReport{}
		}
		details, _ := json.Marshal(toGenerationErrorDetails(report, usage))
		return nil, &jobs.JobError{Status: status, Code: code, Message: message, Details: details}
	}
	data, err := json.Marshal(h.reviseData(project, report, revision, usage))
	if err != nil {
		h.logger.Error("Failed to encode revised plugin: %v", err)
		return nil, &jobs.JobError{Status: http.StatusInternalServerError, Code: "generation_failed", Message: "Failed to revise plugin"}
	}
	return data, nil
}

// reviseAsync starts a revision job and answers 202 at once.
func (h *PluginGenHandler) reviseAsync(w http.ResponseWriter, r *http.Request, name string, feedback []string) {
	job, err := h.genRunner.Enqueue(r.Context(), jobs.Job{
		Kind:          jobKindRevise,
		BudgetSeconds: h.reviseBudgetSeconds(),
	}, func(ctx context.Context) (json.RawMessage, *jobs.JobError) {
		return h.runRevision(ctx, name, feedback)
	})
	if errors.Is(err, jobs.ErrQueueFull) {
		sendErrorResponse(w, http.StatusTooManyRequests, "generation_queue_full", "Plugin generation queue is full", nil)
		return
	}
	if err != nil {
		h.logger.Error("Failed to enqueue plugin revision: %v", err)
		sendErrorResponse(w, http.StatusInternalServerError, "generation_failed", "Failed to revise plugin", nil)
		return
	}
	sendSuccessResponse(w, http.StatusAccepted, map[string]any{
		"jobId": job.ID,
		"state": string(job.State),
		"queue": h.queueSnapshot(h.genRunner),
	})
}

// reviseAndWait runs one revision in the request.
func (h *PluginGenHandler) reviseAndWait(w http.ResponseWriter, r *http.Request, name string, feedback []string) {
	select {
	case generateSemaphore <- struct{}{}:
		defer func() { <-generateSemaphore }()
	default:
		sendErrorResponse(w, http.StatusTooManyRequests, "generation_busy", "Plugin generation is busy", nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.reviseTimeoutOrDefault())
	defer cancel()
	recorder := jobs.NewUsageRecorder()
	ctx = jobs.WithUsageRecorder(ctx, recorder)
	project, report, revision, err := h.service.Revise(ctx, name, feedback)
	usage := recorder.Usage()
	if err != nil {
		status, code, message := mapPluginError(err)
		h.logger.Error("Failed to revise plugin: %v", err)
		if errors.Is(err, plugingendomain.ErrGenerationTimeout) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, plugingendomain.ErrOutputBudgetExhausted) {
			report = plugingendomain.ValidationReport{}
		}
		sendErrorResponse(w, status, code, message, toGenerationErrorDetails(report, usage))
		return
	}
	sendSuccessResponse(w, http.StatusOK, h.reviseData(project, report, revision, usage))
}

// buildAsync starts a build job and answers 202 at once.
func (h *PluginGenHandler) buildAsync(w http.ResponseWriter, r *http.Request, name string) {
	job, err := h.buildRunner.Enqueue(r.Context(), jobs.Job{
		Kind:          jobKindBuild,
		BudgetSeconds: int(h.buildTimeoutOrDefault().Seconds()),
	}, func(ctx context.Context) (json.RawMessage, *jobs.JobError) {
		return h.runBuild(ctx, name)
	})
	if errors.Is(err, jobs.ErrQueueFull) {
		sendErrorResponse(w, http.StatusTooManyRequests, "build_queue_full", "Plugin build queue is full", nil)
		return
	}
	if err != nil {
		h.logger.Error("Failed to enqueue plugin build: %v", err)
		sendErrorResponse(w, http.StatusInternalServerError, "build_failed", "Failed to build plugin", nil)
		return
	}
	sendSuccessResponse(w, http.StatusAccepted, map[string]any{
		"jobId": job.ID,
		"state": string(job.State),
		"queue": h.queueSnapshot(h.buildRunner),
	})
}

// buildAndWait runs one build in the request, as before jobs.
func (h *PluginGenHandler) buildAndWait(w http.ResponseWriter, r *http.Request, name string) {
	select {
	case buildSemaphore <- struct{}{}:
		defer func() { <-buildSemaphore }()
	default:
		sendErrorResponse(w, http.StatusTooManyRequests, "build_busy", "Plugin build is busy", nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.buildTimeoutOrDefault())
	defer cancel()
	result, err := h.service.Build(ctx, name)
	if err != nil {
		status, code, message := mapPluginError(err)
		h.logger.Error("Failed to build plugin: %v", err)
		sendErrorResponse(w, status, code, message, nil)
		return
	}
	sendSuccessResponse(w, http.StatusOK, h.buildData(result))
}

// sendJobStatus answers for one job of any of kinds, or the newest
// across kinds when allowLatest and no id is given.
func (h *PluginGenHandler) sendJobStatus(w http.ResponseWriter, r *http.Request, kinds []string, runner *jobs.Runner, allowLatest bool, failCode, failMessage string) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.publishAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Plugin generation is not configured", nil)
		return
	}
	jobID := strings.TrimSpace(chi.URLParam(r, "jobId"))
	var (
		job jobs.Job
		err error
	)
	if jobID == "" && allowLatest {
		found := false
		for _, kind := range kinds {
			latest, latestErr := h.jobStore.Latest(r.Context(), kind)
			if latestErr != nil {
				if !found {
					err = latestErr
				}
				continue
			}
			if !found || latest.CreatedAt.After(job.CreatedAt) {
				job, found, err = latest, true, nil
			}
		}
	} else if jobID != "" {
		job, err = h.jobStore.Get(r.Context(), jobID)
		if err == nil && !slices.Contains(kinds, job.Kind) {
			err = jobs.ErrNotFound
		}
	} else {
		err = jobs.ErrNotFound
	}
	if errors.Is(err, jobs.ErrNotFound) {
		sendErrorResponse(w, http.StatusNotFound, "not_found", "Generation job not found", nil)
		return
	}
	if err != nil {
		h.logger.Error("Failed to read plugin job: %v", err)
		sendErrorResponse(w, http.StatusInternalServerError, failCode, failMessage, nil)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	sendSuccessResponse(w, http.StatusOK, map[string]any{
		"jobId": job.ID,
		"job":   job,
		"queue": h.queueSnapshot(runner),
	})
}

// Generate creates a plugin project from a natural-language brief, validates
// it, and installs it as a source project. With Prefer: respond-async it
// starts a job and answers 202; otherwise it waits, as before.
func (h *PluginGenHandler) Generate(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.publishAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Plugin generation is not configured", nil)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxGenerateBodyBytes)
	var req generateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_request", "Invalid request body", nil)
		return
	}
	description := strings.TrimSpace(req.Description)
	if description == "" {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_brief", "Description is required", nil)
		return
	}
	if utf8.RuneCountInString(description) > maxBriefChars {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_brief", "Description is too long", nil)
		return
	}
	language := strings.TrimSpace(req.Language)
	if language == "" {
		language = "go"
	}
	brief := plugingendomain.NewBrief(description, language, req.Hooks, req.Capabilities)
	if h.prefersAsyncFor(r) {
		h.generateAsync(w, r, brief)
		return
	}
	h.generateAndWait(w, r, brief)
}

// Revise creates a new revision of an installed plugin project from the
// owner's feedback list, keeping everything the feedback does not touch.
// Same job flow as generate: 202 with Prefer: respond-async, Prefer: wait
// always waits; invalid feedback answers 422 at once.
func (h *PluginGenHandler) Revise(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.publishAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Plugin generation is not configured", nil)
		return
	}
	name := strings.TrimSpace(chi.URLParam(r, "name"))
	if name == "" {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_project_name", "Project name is required", nil)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxReviseBodyBytes)
	var req reviseRequest
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_request", "Invalid request body", nil)
		return
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_request", "Invalid request body", nil)
		return
	}
	feedback, err := plugingendomain.ValidateFeedback(req.Feedback)
	if err != nil {
		sendErrorResponse(w, http.StatusUnprocessableEntity, "invalid_feedback", "Invalid feedback", nil)
		return
	}
	if h.prefersAsyncFor(r) {
		h.reviseAsync(w, r, name, feedback)
		return
	}
	h.reviseAndWait(w, r, name, feedback)
}

// GenerateStatus reports one plugin generation or revision job by id, or
// the newest when no id is given.
func (h *PluginGenHandler) GenerateStatus(w http.ResponseWriter, r *http.Request) {
	h.sendJobStatus(w, r, []string{jobKindGenerate, jobKindRevise}, h.genRunner, true, "generation_failed", "Failed to generate plugin")
}

// List returns the installed plugin projects.
func (h *PluginGenHandler) List(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.adminAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Plugin generation is not configured", nil)
		return
	}
	projects, err := h.service.List(r.Context())
	if err != nil {
		status, code, message := mapPluginError(err)
		sendErrorResponse(w, status, code, message, nil)
		return
	}
	items := make([]installedProjectResponse, 0, len(projects))
	for _, project := range projects {
		items = append(items, toInstalledProjectResponse(project))
	}
	sendSuccessResponse(w, http.StatusOK, map[string]any{
		"projects": items,
	})
}

// Download streams the project zip.
func (h *PluginGenHandler) Download(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.adminAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Plugin generation is not configured", nil)
		return
	}
	name := chi.URLParam(r, "name")
	data, err := h.service.Zip(r.Context(), strings.TrimSpace(name))
	if err != nil {
		status, code, message := mapPluginError(err)
		sendErrorResponse(w, status, code, message, nil)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", "attachment; filename=\""+name+".zip\"")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// Build compiles an installed project to WASM and installs the .wasm plus
// the synthesized manifest into plugins/. In DEV_MODE the watcher
// hot-reloads it; otherwise the response asks for a restart.
func (h *PluginGenHandler) Build(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.publishAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Plugin generation is not configured", nil)
		return
	}
	name := strings.TrimSpace(chi.URLParam(r, "name"))
	if h.prefersAsyncFor(r) {
		h.buildAsync(w, r, name)
		return
	}
	h.buildAndWait(w, r, name)
}

// BuildStatus reports one plugin build job by id; the project name in the
// path is ignored, the job id identifies the build.
func (h *PluginGenHandler) BuildStatus(w http.ResponseWriter, r *http.Request) {
	h.sendJobStatus(w, r, []string{jobKindBuild}, h.buildRunner, false, "build_failed", "Failed to build plugin")
}

// Delete removes an installed project.
func (h *PluginGenHandler) Delete(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.adminAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Plugin generation is not configured", nil)
		return
	}
	name := strings.TrimSpace(chi.URLParam(r, "name"))
	if err := h.service.Delete(r.Context(), name); err != nil {
		status, code, message := mapPluginError(err)
		sendErrorResponse(w, status, code, message, nil)
		return
	}
	sendSuccessResponse(w, http.StatusOK, map[string]any{
		"deleted": true,
	})
}

// Status returns loaded-plugin inspection: the .wasm files the host sees.
func (h *PluginGenHandler) Status(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.adminAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.status == nil {
		sendSuccessResponse(w, http.StatusOK, map[string]any{
			"plugins": []any{},
		})
		return
	}
	plugins := h.status.LoadedPlugins(r.Context())
	sendSuccessResponse(w, http.StatusOK, map[string]any{
		"plugins": plugins,
	})
}

func (h *PluginGenHandler) buildTimeoutOrDefault() time.Duration {
	if h.buildTimeout > 0 {
		return h.buildTimeout
	}
	return buildTimeout
}

// NewPluginGenHandler builds the plugin generator handler. A non-positive
// buildTimeout selects the default server-side build budget.
func NewPluginGenHandler(service PluginService, status PluginStatusReader, logger kernel.Logger, buildTimeout time.Duration, opts ...PluginGenHandlerOption) *PluginGenHandler {
	runnerLogger := logger
	if logger == nil {
		logger = kernel.DefaultLogger()
	}
	h := &PluginGenHandler{
		service:      service,
		status:       status,
		logger:       logger,
		buildTimeout: buildTimeout,
	}
	for _, opt := range opts {
		opt(h)
	}
	if h.jobStore == nil {
		h.jobStore = jobs.NewMemoryStore()
	}
	baseOpts := []jobs.RunnerOption{jobs.WithQueueCap(maxQueuedGenerations)}
	if runnerLogger != nil {
		baseOpts = append(baseOpts, jobs.WithLogger(runnerLogger))
	}
	if h.observer != nil {
		baseOpts = append(baseOpts, jobs.WithObserver(h.observer))
	}
	h.genRunner = jobs.NewRunner(h.jobStore, append([]jobs.RunnerOption{jobs.WithSlots(generateSemaphore)}, baseOpts...)...)
	buildOpts := []jobs.RunnerOption{jobs.WithSlots(buildSemaphore), jobs.WithQueueCap(maxQueuedBuilds)}
	if runnerLogger != nil {
		buildOpts = append(buildOpts, jobs.WithLogger(runnerLogger))
	}
	if h.observer != nil {
		buildOpts = append(buildOpts, jobs.WithObserver(h.observer))
	}
	h.buildRunner = jobs.NewRunner(h.jobStore, buildOpts...)
	return h
}
