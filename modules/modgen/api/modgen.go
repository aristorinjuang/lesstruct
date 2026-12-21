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
	modgendomain "github.com/aristorinjuang/lesstruct/modules/modgen/domain"
	"github.com/go-chi/chi/v5"
)

const (
	// maxBriefChars caps the generation brief at 5,000 runes.
	maxBriefChars = 5000
	// maxGenerateBodyBytes caps the generate request body at 32 KiB.
	maxGenerateBodyBytes = 32 << 10
	// defaultGenerationBudget bounds one module generation end to end when
	// neither a host override nor the generation service reports a budget:
	// seven rounds in the worst case (a malformed generation re-asks
	// through RepairProject, which itself re-asks malformed output once,
	// and each of the two repairs can do the same), each a first attempt
	// plus a doubled-budget retry, each call windowed by its token budget
	// at the default 100 tokens/second (65536 tokens → 655s, 131072 →
	// 1310s; 7 × (655 + 1310) = 13755s).
	defaultGenerationBudget = 13755 * time.Second
	// defaultReviseBudget bounds one module revision end to end when
	// neither a host override nor the generation service reports a
	// revision budget: eight rounds (one more than generation, for
	// the revise path's malformed-response re-ask on top of the same
	// first-call-plus-repairs shape), each a first attempt plus a
	// doubled-budget retry, each call windowed as above
	// (8 × (655 + 1310) = 15720s).
	defaultReviseBudget = 15720 * time.Second
	// applyTimeout bounds one module apply end to end: module tests in both
	// workspaces plus the custom-binary build share it, so the budget
	// carries headroom over the applier's own verification deadline.
	applyTimeout = 15 * time.Minute
	// maxConcurrentGenerations bounds server-wide parallel generations.
	maxConcurrentGenerations = 2
	// maxConcurrentApplies bounds server-wide parallel applies to one: a
	// compiler saturates a core, and applies are rare admin operations that
	// all edit the same shared tree.
	maxConcurrentApplies = 1
	// maxQueuedGenerations bounds jobs waiting for a free generation slot.
	maxQueuedGenerations = 8
	// maxStoredGenerations bounds finished generation jobs kept in memory.
	// Module results are large (up to 4 MiB of text), so the cap is low.
	maxStoredGenerations = 8
	// jobKindGenerate is the jobs kind for module generations.
	jobKindGenerate = "module_generate"
	// jobKindRevise is the jobs kind for module revisions.
	jobKindRevise = "module_revise"
	// maxReviseBodyBytes caps the revise request body at 64 KiB: the
	// feedback contract (20 items × 500 runes) needs headroom for
	// multi-byte runes plus JSON overhead.
	maxReviseBodyBytes = 64 << 10
	// asyncByDefault selects the 202 answer without a Prefer header. It is
	// false in v1.12 so existing clients keep today's behaviour; Prefer:
	// respond-async opts in, Prefer: wait always waits.
	asyncByDefault = false
)

var (
	// generateSemaphore bounds parallel AI generations server-wide so one
	// curious admin cannot torch the AI quota.
	generateSemaphore = make(chan struct{}, maxConcurrentGenerations)
	// applySemaphore bounds parallel applies server-wide.
	applySemaphore = make(chan struct{}, maxConcurrentApplies)
)

// generateRequest is the JSON body for the generate endpoint.
type generateRequest struct {
	Description string   `json:"description"`
	Surfaces    []string `json:"surfaces"`
}

// reviseRequest is the JSON body for the revise endpoint.
type reviseRequest struct {
	Feedback []string `json:"feedback"`
}

// projectResponse is the JSON projection of a generated module.
type projectResponse struct {
	Name      string            `json:"name"`
	Surfaces  []string          `json:"surfaces"`
	Rationale string            `json:"rationale"`
	Files     map[string]string `json:"files"`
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

// queueResponse is the JSON projection of the generation queue snapshot.
type queueResponse struct {
	Running int `json:"running"`
	Waiting int `json:"waiting"`
}

// installedProjectResponse is the JSON projection of an installed project.
type installedProjectResponse struct {
	Name      string   `json:"name"`
	Surfaces  []string `json:"surfaces"`
	FileCount int      `json:"fileCount"`
	CreatedAt string   `json:"createdAt"`
	Source    string   `json:"source"`
	Applied   bool     `json:"applied"`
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

func toProjectResponse(project modgendomain.Project) projectResponse {
	return projectResponse{
		Name:      project.Name,
		Surfaces:  project.Surfaces,
		Rationale: project.Rationale,
		Files:     project.Files,
	}
}

func toValidationResponse(report modgendomain.ValidationReport) validationResponse {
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
func toGenerationErrorDetails(report modgendomain.ValidationReport, usage jobs.TokenUsage) generationErrorDetails {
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

func toInstalledProjectResponse(project modgendomain.InstalledProject) installedProjectResponse {
	response := installedProjectResponse{
		Name:      project.Name,
		Surfaces:  project.Surfaces,
		FileCount: project.FileCount,
		CreatedAt: project.CreatedAt.Format(time.RFC3339),
		Source:    project.Source,
		Applied:   project.Applied,
		Revision:  project.Revision,
	}
	if !project.RevisedAt.IsZero() {
		response.RevisedAt = project.RevisedAt.Format(time.RFC3339)
	}
	return response
}

// applyStepResponse is the JSON projection of one verification step.
type applyStepResponse struct {
	Name    string `json:"name"`
	Passed  bool   `json:"passed"`
	Skipped bool   `json:"skipped"`
	Output  string `json:"output,omitempty"`
}

// applyResultResponse is the JSON projection of an apply outcome.
type applyResultResponse struct {
	Applied         bool                `json:"applied"`
	Verified        bool                `json:"verified"`
	Steps           []applyStepResponse `json:"steps"`
	AppliedModules  []string            `json:"appliedModules"`
	RequiresRestart bool                `json:"requiresRestart"`
}

func toApplyResultResponse(result modgendomain.ApplyResult) applyResultResponse {
	steps := make([]applyStepResponse, 0, len(result.Steps))
	for _, step := range result.Steps {
		steps = append(steps, applyStepResponse{
			Name:    step.Name,
			Passed:  step.Passed,
			Skipped: step.Skipped,
			Output:  step.Output,
		})
	}
	return applyResultResponse{
		Applied:         result.Applied,
		Verified:        result.Verified,
		Steps:           steps,
		AppliedModules:  result.AppliedModules,
		RequiresRestart: result.RequiresRestart,
	}
}

// unapplyResultResponse is the JSON projection of an unapply outcome.
type unapplyResultResponse struct {
	Removed          bool                `json:"removed"`
	Verified         bool                `json:"verified"`
	Steps            []applyStepResponse `json:"steps"`
	AppliedModules   []string            `json:"appliedModules"`
	ModuleDirRemoved bool                `json:"moduleDirRemoved"`
}

func toUnapplyResultResponse(result modgendomain.UnapplyResult) unapplyResultResponse {
	steps := make([]applyStepResponse, 0, len(result.Steps))
	for _, step := range result.Steps {
		steps = append(steps, applyStepResponse{
			Name:    step.Name,
			Passed:  step.Passed,
			Skipped: step.Skipped,
			Output:  step.Output,
		})
	}
	return unapplyResultResponse{
		Removed:          result.Removed,
		Verified:         result.Verified,
		Steps:            steps,
		AppliedModules:   result.AppliedModules,
		ModuleDirRemoved: result.ModuleDirRemoved,
	}
}

func mapModuleError(err error) (int, string, string) {
	switch {
	case errors.Is(err, modgendomain.ErrInvalidFeedback):
		return http.StatusUnprocessableEntity, "invalid_feedback", "Invalid feedback"
	case errors.Is(err, modgendomain.ErrInvalidBrief):
		return http.StatusBadRequest, "invalid_brief", "Invalid brief"
	case errors.Is(err, modgendomain.ErrInvalidSurfaces):
		return http.StatusBadRequest, "invalid_surfaces", "Invalid surfaces"
	case errors.Is(err, modgendomain.ErrInvalidProjectName):
		return http.StatusBadRequest, "invalid_module_name", "Invalid module name"
	case errors.Is(err, modgendomain.ErrPathNotAllowed):
		return http.StatusBadRequest, "invalid_module", "Module contains disallowed paths"
	case errors.Is(err, modgendomain.ErrSizeLimitExceeded):
		return http.StatusBadRequest, "module_too_large", "Module exceeds size limits"
	case errors.Is(err, modgendomain.ErrProjectExists):
		return http.StatusConflict, "module_exists", "Module project already exists"
	case errors.Is(err, modgendomain.ErrProjectNotFound):
		return http.StatusNotFound, "module_not_found", "Module project not found"
	case errors.Is(err, modgendomain.ErrGenerationUnavailable):
		return http.StatusServiceUnavailable, "generation_unavailable", "Module generation is not configured"
	case errors.Is(err, modgendomain.ErrGenerationTimeout):
		return http.StatusGatewayTimeout, "generation_timeout", "The model took too long"
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout, "generation_timeout", "The model took too long"
	case errors.Is(err, modgendomain.ErrOutputBudgetExhausted):
		return http.StatusInternalServerError, "output_budget_exhausted", "The model used its output budget on reasoning"
	case errors.Is(err, modgendomain.ErrReviseTooLarge):
		return http.StatusUnprocessableEntity, "revise_too_large", "Previous files are too large to revise"
	case errors.Is(err, modgendomain.ErrReviseSurfacesChanged):
		return http.StatusUnprocessableEntity, "revise_surfaces_changed", "A revision keeps its declared surfaces; generate a new module instead"
	case errors.Is(err, modgendomain.ErrProjectNotGenerated):
		return http.StatusUnprocessableEntity, "project_not_generated", "Only generated modules can be revised"
	case errors.Is(err, modgendomain.ErrGenerationFailed):
		return http.StatusInternalServerError, "generation_failed", "Failed to generate module"
	case errors.Is(err, modgendomain.ErrApplyUnavailable):
		return http.StatusServiceUnavailable, "apply_unavailable", "Module apply is not configured"
	case errors.Is(err, modgendomain.ErrNotCheckout):
		return http.StatusServiceUnavailable, "apply_not_checkout", "Server does not run from a source checkout"
	case errors.Is(err, modgendomain.ErrNotApplied):
		return http.StatusNotFound, "module_not_applied", "Module is not applied in the checkout"
	case errors.Is(err, modgendomain.ErrConfirmationRequired):
		return http.StatusBadRequest, "confirmation_required", "Confirmation is required"
	case errors.Is(err, modgendomain.ErrAlreadyApplied):
		return http.StatusConflict, "module_applied", "Module is already applied"
	case errors.Is(err, modgendomain.ErrTreeDirty):
		return http.StatusConflict, "tree_dirty", "Checkout tree carries uncommitted changes"
	case errors.Is(err, modgendomain.ErrApplyFailed):
		return http.StatusInternalServerError, "apply_failed", "Failed to apply module"
	default:
		return http.StatusInternalServerError, "generation_failed", "Failed to generate module"
	}
}

// ModuleService is the generation orchestration seam the handler drives. It
// mirrors the domain Service's persistence-facing methods so mocks stay
// narrow.
type ModuleService interface {
	Generate(ctx context.Context, brief modgendomain.Brief) (modgendomain.Project, modgendomain.ValidationReport, error)
	Revise(ctx context.Context, name string, feedback []string) (modgendomain.Project, modgendomain.ValidationReport, modgendomain.Revision, error)
	Apply(ctx context.Context, name string, replace, confirm bool) (modgendomain.Project, modgendomain.ApplyResult, error)
	Unapply(ctx context.Context, name string, confirm bool) (modgendomain.UnapplyResult, error)
	List(ctx context.Context) ([]modgendomain.InstalledProject, error)
	Get(ctx context.Context, name string) (modgendomain.Project, error)
	Delete(ctx context.Context, name string) (bool, error)
	Zip(ctx context.Context, name string) ([]byte, error)
}

// applyRequest is the optional JSON body for the apply endpoint: replace
// with confirm restages over an applied tree the registry owns.
type applyRequest struct {
	Replace bool `json:"replace"`
	Confirm bool `json:"confirm"`
}

// unapplyRequest is the JSON body for the unapply endpoint: removal of an
// applied module tree always requires explicit confirmation.
type unapplyRequest struct {
	Confirm bool `json:"confirm"`
}

// RoleCapabilities is the narrow role-registry seam this handler depends on.
// Core satisfies it with an adapter over *role.Service (which cannot be
// imported here); the users module implements it natively when it lands.
type RoleCapabilities interface {
	CanPublish(name string) bool
	IsAdmin(name string) bool
}

// ModuleGenHandlerOption configures a ModuleGenHandler. A role service makes
// the publish and admin capabilities config-driven; without one every
// authenticated user may call every endpoint (the legacy behavior).
type ModuleGenHandlerOption func(*ModuleGenHandler)

// WithRoleService attaches the config-driven role registry so generation is
// gated by CanPublish and management by IsAdmin.
func WithRoleService(rs RoleCapabilities) ModuleGenHandlerOption {
	return func(h *ModuleGenHandler) {
		h.roleService = rs
	}
}

// WithJobStore supplies the store generation jobs are recorded in. A host
// running several instances can share one store across them; without one
// the handler keeps an in-memory store.
func WithJobStore(store jobs.Store) ModuleGenHandlerOption {
	return func(h *ModuleGenHandler) {
		h.jobStore = store
	}
}

// WithJobObserver installs a callback invoked exactly once when a
// generation job ends, with the finished job (metering hosts use it
// instead of measuring responses).
func WithJobObserver(observe func(jobs.Job)) ModuleGenHandlerOption {
	return func(h *ModuleGenHandler) {
		h.observer = observe
	}
}

// WithGenerateTimeout sets the total time budget for one generation,
// replacing the budget derived from the per-call windows on both the job
// and wait paths. Non-positive values select the derived budget.
func WithGenerateTimeout(timeout time.Duration) ModuleGenHandlerOption {
	return func(h *ModuleGenHandler) {
		h.generateTimeout = timeout
	}
}

// ModuleGenHandler serves the AI module generator surface: generate,
// apply, unapply, list, download, and delete.
type ModuleGenHandler struct {
	service         ModuleService
	logger          kernel.Logger
	generateTimeout time.Duration
	applyTimeout    time.Duration
	roleService     RoleCapabilities
	jobStore        jobs.Store
	observer        func(jobs.Job)
	runner          *jobs.Runner
}

// publishAllowed reports whether the caller's role may generate. Without a
// role service every authenticated user may, matching the legacy behavior.
func (h *ModuleGenHandler) publishAllowed(r *http.Request) bool {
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
func (h *ModuleGenHandler) adminAllowed(r *http.Request) bool {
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

func (h *ModuleGenHandler) requirePrincipal(w http.ResponseWriter, r *http.Request) bool {
	if _, ok := kernel.PrincipalFromContext(r.Context()); !ok {
		sendErrorResponse(w, http.StatusUnauthorized, "unauthorized", "User not authenticated", nil)
		return false
	}
	return true
}

// generateTimeoutOrDefault resolves the total generation budget: the host
// override when set, else the budget the generation service reports (the
// sum of its per-call windows), else the derived default.
func (h *ModuleGenHandler) generateTimeoutOrDefault() time.Duration {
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
func (h *ModuleGenHandler) generationBudgetSeconds() int {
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
func (h *ModuleGenHandler) reviseTimeoutOrDefault() time.Duration {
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
func (h *ModuleGenHandler) reviseBudgetSeconds() int {
	budget := h.reviseTimeoutOrDefault()
	if budget <= 0 {
		return 0
	}
	return int((budget + time.Second - 1) / time.Second)
}

// queueSnapshot returns the current generation queue depths.
func (h *ModuleGenHandler) queueSnapshot() queueResponse {
	running, waiting := h.runner.Stats()
	return queueResponse{Running: running, Waiting: waiting}
}

// generationData is today's 200 data object for a generated module, plus
// the run's token usage when any model call reported it.
func (h *ModuleGenHandler) generationData(project modgendomain.Project, report modgendomain.ValidationReport, usage jobs.TokenUsage) map[string]any {
	data := map[string]any{
		"project":    toProjectResponse(project),
		"validation": toValidationResponse(report),
	}
	if usage != (jobs.TokenUsage{}) {
		data["usage"] = usage
	}
	return data
}

// runGeneration executes one generation job and maps its outcome to the
// job result or job error. It logs a failure once, as the wait path does.
func (h *ModuleGenHandler) runGeneration(ctx context.Context, brief modgendomain.Brief) (json.RawMessage, *jobs.JobError) {
	recorder := jobs.NewUsageRecorder()
	ctx = jobs.WithUsageRecorder(ctx, recorder)
	project, report, err := h.service.Generate(ctx, brief)
	usage := recorder.Usage()
	if err != nil {
		status, code, message := mapModuleError(err)
		h.logger.Error("Failed to generate module: %v", err)
		if errors.Is(err, modgendomain.ErrGenerationTimeout) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, modgendomain.ErrOutputBudgetExhausted) {
			// A timed-out or budget-exhausted repair must not surface the
			// previous draft's stale validation findings as the failure.
			report = modgendomain.ValidationReport{}
		}
		details, _ := json.Marshal(toGenerationErrorDetails(report, usage))
		return nil, &jobs.JobError{Status: status, Code: code, Message: message, Details: details}
	}
	data, err := json.Marshal(h.generationData(project, report, usage))
	if err != nil {
		h.logger.Error("Failed to encode generated module: %v", err)
		return nil, &jobs.JobError{Status: http.StatusInternalServerError, Code: "generation_failed", Message: "Failed to generate module"}
	}
	return data, nil
}

// generateAsync starts a generation job and answers 202 at once.
func (h *ModuleGenHandler) generateAsync(w http.ResponseWriter, r *http.Request, brief modgendomain.Brief) {
	job, err := h.runner.Enqueue(r.Context(), jobs.Job{
		Kind:          jobKindGenerate,
		BudgetSeconds: h.generationBudgetSeconds(),
	}, func(ctx context.Context) (json.RawMessage, *jobs.JobError) {
		return h.runGeneration(ctx, brief)
	})
	if errors.Is(err, jobs.ErrQueueFull) {
		sendErrorResponse(w, http.StatusTooManyRequests, "generation_queue_full", "Module generation queue is full", nil)
		return
	}
	if err != nil {
		h.logger.Error("Failed to enqueue module generation: %v", err)
		sendErrorResponse(w, http.StatusInternalServerError, "generation_failed", "Failed to generate module", nil)
		return
	}
	sendSuccessResponse(w, http.StatusAccepted, map[string]any{
		"jobId": job.ID,
		"state": string(job.State),
		"queue": h.queueSnapshot(),
	})
}

// generateAndWait runs one generation in the request, as before jobs.
func (h *ModuleGenHandler) generateAndWait(w http.ResponseWriter, r *http.Request, brief modgendomain.Brief) {
	select {
	case generateSemaphore <- struct{}{}:
		defer func() { <-generateSemaphore }()
	default:
		sendErrorResponse(w, http.StatusTooManyRequests, "generation_busy", "Module generation is busy", nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.generateTimeoutOrDefault())
	defer cancel()
	recorder := jobs.NewUsageRecorder()
	ctx = jobs.WithUsageRecorder(ctx, recorder)
	project, report, err := h.service.Generate(ctx, brief)
	usage := recorder.Usage()
	if err != nil {
		status, code, message := mapModuleError(err)
		h.logger.Error("Failed to generate module: %v", err)
		if errors.Is(err, modgendomain.ErrGenerationTimeout) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, modgendomain.ErrOutputBudgetExhausted) {
			report = modgendomain.ValidationReport{}
		}
		sendErrorResponse(w, status, code, message, toGenerationErrorDetails(report, usage))
		return
	}
	sendSuccessResponse(w, http.StatusOK, h.generationData(project, report, usage))
}

// reviseData is the 200 data object for a revised project: the
// generation shape plus the new revision number.
func (h *ModuleGenHandler) reviseData(project modgendomain.Project, report modgendomain.ValidationReport, revision modgendomain.Revision, usage jobs.TokenUsage) map[string]any {
	data := h.generationData(project, report, usage)
	data["revision"] = revision.Number
	return data
}

// runRevision executes one revision job and maps its outcome.
func (h *ModuleGenHandler) runRevision(ctx context.Context, name string, feedback []string) (json.RawMessage, *jobs.JobError) {
	recorder := jobs.NewUsageRecorder()
	ctx = jobs.WithUsageRecorder(ctx, recorder)
	project, report, revision, err := h.service.Revise(ctx, name, feedback)
	usage := recorder.Usage()
	if err != nil {
		status, code, message := mapModuleError(err)
		h.logger.Error("Failed to revise module: %v", err)
		if errors.Is(err, modgendomain.ErrGenerationTimeout) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, modgendomain.ErrOutputBudgetExhausted) {
			report = modgendomain.ValidationReport{}
		}
		details, _ := json.Marshal(toGenerationErrorDetails(report, usage))
		return nil, &jobs.JobError{Status: status, Code: code, Message: message, Details: details}
	}
	data, err := json.Marshal(h.reviseData(project, report, revision, usage))
	if err != nil {
		h.logger.Error("Failed to encode revised module: %v", err)
		return nil, &jobs.JobError{Status: http.StatusInternalServerError, Code: "generation_failed", Message: "Failed to revise module"}
	}
	return data, nil
}

// reviseAsync starts a revision job and answers 202 at once.
func (h *ModuleGenHandler) reviseAsync(w http.ResponseWriter, r *http.Request, name string, feedback []string) {
	job, err := h.runner.Enqueue(r.Context(), jobs.Job{
		Kind:          jobKindRevise,
		BudgetSeconds: h.reviseBudgetSeconds(),
	}, func(ctx context.Context) (json.RawMessage, *jobs.JobError) {
		return h.runRevision(ctx, name, feedback)
	})
	if errors.Is(err, jobs.ErrQueueFull) {
		sendErrorResponse(w, http.StatusTooManyRequests, "generation_queue_full", "Module generation queue is full", nil)
		return
	}
	if err != nil {
		h.logger.Error("Failed to enqueue module revision: %v", err)
		sendErrorResponse(w, http.StatusInternalServerError, "generation_failed", "Failed to revise module", nil)
		return
	}
	sendSuccessResponse(w, http.StatusAccepted, map[string]any{
		"jobId": job.ID,
		"state": string(job.State),
		"queue": h.queueSnapshot(),
	})
}

// reviseAndWait runs one revision in the request.
func (h *ModuleGenHandler) reviseAndWait(w http.ResponseWriter, r *http.Request, name string, feedback []string) {
	select {
	case generateSemaphore <- struct{}{}:
		defer func() { <-generateSemaphore }()
	default:
		sendErrorResponse(w, http.StatusTooManyRequests, "generation_busy", "Module generation is busy", nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.reviseTimeoutOrDefault())
	defer cancel()
	recorder := jobs.NewUsageRecorder()
	ctx = jobs.WithUsageRecorder(ctx, recorder)
	project, report, revision, err := h.service.Revise(ctx, name, feedback)
	usage := recorder.Usage()
	if err != nil {
		status, code, message := mapModuleError(err)
		h.logger.Error("Failed to revise module: %v", err)
		if errors.Is(err, modgendomain.ErrGenerationTimeout) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, modgendomain.ErrOutputBudgetExhausted) {
			report = modgendomain.ValidationReport{}
		}
		sendErrorResponse(w, status, code, message, toGenerationErrorDetails(report, usage))
		return
	}
	sendSuccessResponse(w, http.StatusOK, h.reviseData(project, report, revision, usage))
}

// latestGenerationJob returns the newest job across the generation and
// revision kinds, for the no-id status answer.
func (h *ModuleGenHandler) latestGenerationJob(ctx context.Context) (jobs.Job, error) {
	generated, genErr := h.jobStore.Latest(ctx, jobKindGenerate)
	revised, revErr := h.jobStore.Latest(ctx, jobKindRevise)
	switch {
	case genErr == nil && revErr == nil && revised.CreatedAt.After(generated.CreatedAt):
		return revised, nil
	case genErr == nil:
		return generated, nil
	case revErr == nil:
		return revised, nil
	default:
		return jobs.Job{}, genErr
	}
}

// Generate creates a module project from a natural-language brief, validates
// it, and installs it as an inert source project. With Prefer:
// respond-async (or asyncByDefault) it starts a job and answers 202;
// otherwise it waits and answers with the result, as before.
func (h *ModuleGenHandler) Generate(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.publishAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Module generation is not configured", nil)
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
	brief := modgendomain.NewBrief(description, req.Surfaces)
	if jobs.PrefersAsync(r) || (asyncByDefault && !jobs.PrefersWait(r)) {
		h.generateAsync(w, r, brief)
		return
	}
	h.generateAndWait(w, r, brief)
}

// Revise creates a new revision of an installed module project from the
// owner's feedback list, keeping everything the feedback does not touch.
// Same job flow as generate: 202 with Prefer: respond-async, Prefer: wait
// always waits; invalid feedback answers 422 at once.
func (h *ModuleGenHandler) Revise(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.publishAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Module generation is not configured", nil)
		return
	}
	name := strings.TrimSpace(chi.URLParam(r, "name"))
	if name == "" {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_module_name", "Module name is required", nil)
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
	feedback, err := modgendomain.ValidateFeedback(req.Feedback)
	if err != nil {
		sendErrorResponse(w, http.StatusUnprocessableEntity, "invalid_feedback", "Invalid feedback", nil)
		return
	}
	if jobs.PrefersAsync(r) || (asyncByDefault && !jobs.PrefersWait(r)) {
		h.reviseAsync(w, r, name, feedback)
		return
	}
	h.reviseAndWait(w, r, name, feedback)
}

// GenerateStatus reports one generation or revision job by id, or the
// newest module generation job when no id is given.
func (h *ModuleGenHandler) GenerateStatus(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.publishAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Module generation is not configured", nil)
		return
	}
	jobID := strings.TrimSpace(chi.URLParam(r, "jobId"))
	var (
		job jobs.Job
		err error
	)
	if jobID == "" {
		job, err = h.latestGenerationJob(r.Context())
	} else {
		job, err = h.jobStore.Get(r.Context(), jobID)
		if err == nil && job.Kind != jobKindGenerate && job.Kind != jobKindRevise {
			err = jobs.ErrNotFound
		}
	}
	if errors.Is(err, jobs.ErrNotFound) {
		sendErrorResponse(w, http.StatusNotFound, "not_found", "Generation job not found", nil)
		return
	}
	if err != nil {
		h.logger.Error("Failed to read module generation job: %v", err)
		sendErrorResponse(w, http.StatusInternalServerError, "generation_failed", "Failed to generate module", nil)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	sendSuccessResponse(w, http.StatusOK, map[string]any{
		"jobId": job.ID,
		"job":   job,
		"queue": h.queueSnapshot(),
	})
}

// List returns the installed module projects.
// Apply stages an installed module project into the source checkout:
// tree, registries, regenerated custom edition, and verification. The
// handler serializes applies server-wide and bounds the whole call; the
// applier's own verification deadline applies inside.
func (h *ModuleGenHandler) Apply(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.adminAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Module generation is not configured", nil)
		return
	}
	select {
	case applySemaphore <- struct{}{}:
		defer func() { <-applySemaphore }()
	default:
		sendErrorResponse(w, http.StatusTooManyRequests, "apply_busy", "Module apply is busy", nil)
		return
	}
	var req applyRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.applyTimeoutOrDefault())
	defer cancel()
	project, result, err := h.service.Apply(ctx, strings.TrimSpace(chi.URLParam(r, "name")), req.Replace, req.Confirm)
	if err != nil {
		status, code, message := mapModuleError(err)
		h.logger.Error("Failed to apply module: %v", err)
		sendErrorResponse(w, status, code, message, toApplyResultResponse(result))
		return
	}
	sendSuccessResponse(w, http.StatusOK, map[string]any{
		"project": toProjectResponse(project),
		"apply":   toApplyResultResponse(result),
	})
}

// Unapply removes an applied module from the source checkout: registry,
// custom edition, and tree. Without explicit confirmation the call is
// refused before touching anything.
func (h *ModuleGenHandler) Unapply(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.adminAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Module generation is not configured", nil)
		return
	}
	var req unapplyRequest
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&req)
	}
	select {
	case applySemaphore <- struct{}{}:
		defer func() { <-applySemaphore }()
	default:
		sendErrorResponse(w, http.StatusTooManyRequests, "apply_busy", "Module apply is busy", nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.applyTimeoutOrDefault())
	defer cancel()
	result, err := h.service.Unapply(ctx, strings.TrimSpace(chi.URLParam(r, "name")), req.Confirm)
	if err != nil {
		status, code, message := mapModuleError(err)
		h.logger.Error("Failed to unapply module: %v", err)
		sendErrorResponse(w, status, code, message, toUnapplyResultResponse(result))
		return
	}
	sendSuccessResponse(w, http.StatusOK, map[string]any{
		"unapply": toUnapplyResultResponse(result),
	})
}

// List returns the installed module projects.
func (h *ModuleGenHandler) List(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.adminAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Module generation is not configured", nil)
		return
	}
	projects, err := h.service.List(r.Context())
	if err != nil {
		status, code, message := mapModuleError(err)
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
func (h *ModuleGenHandler) Download(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.adminAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Module generation is not configured", nil)
		return
	}
	name := chi.URLParam(r, "name")
	data, err := h.service.Zip(r.Context(), strings.TrimSpace(name))
	if err != nil {
		status, code, message := mapModuleError(err)
		sendErrorResponse(w, status, code, message, nil)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", "attachment; filename=\""+name+".zip\"")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// Delete removes an installed project. The response reports whether the
// module stays applied in the checkout: staged and applied have independent
// lifecycles, so deleting the former must warn about the latter.
func (h *ModuleGenHandler) Delete(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.adminAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Module generation is not configured", nil)
		return
	}
	name := strings.TrimSpace(chi.URLParam(r, "name"))
	applied, err := h.service.Delete(r.Context(), name)
	if err != nil {
		status, code, message := mapModuleError(err)
		sendErrorResponse(w, status, code, message, nil)
		return
	}
	sendSuccessResponse(w, http.StatusOK, map[string]any{
		"deleted":           true,
		"appliedInCheckout": applied,
	})
}

func (h *ModuleGenHandler) applyTimeoutOrDefault() time.Duration {
	if h.applyTimeout > 0 {
		return h.applyTimeout
	}
	return applyTimeout
}

// NewModuleGenHandler builds the module generator handler. A non-positive
// applyTimeout selects the default server-side apply budget.
func NewModuleGenHandler(service ModuleService, logger kernel.Logger, applyTimeout time.Duration, opts ...ModuleGenHandlerOption) *ModuleGenHandler {
	runnerLogger := logger
	if logger == nil {
		logger = kernel.DefaultLogger()
	}
	h := &ModuleGenHandler{
		service:      service,
		logger:       logger,
		applyTimeout: applyTimeout,
	}
	for _, opt := range opts {
		opt(h)
	}
	if h.jobStore == nil {
		h.jobStore = jobs.NewMemoryStore(jobs.WithMaxFinished(maxStoredGenerations))
	}
	runnerOpts := []jobs.RunnerOption{
		jobs.WithSlots(generateSemaphore),
		jobs.WithQueueCap(maxQueuedGenerations),
	}
	if runnerLogger != nil {
		runnerOpts = append(runnerOpts, jobs.WithLogger(runnerLogger))
	}
	if h.observer != nil {
		runnerOpts = append(runnerOpts, jobs.WithObserver(h.observer))
	}
	h.runner = jobs.NewRunner(h.jobStore, runnerOpts...)
	return h
}
