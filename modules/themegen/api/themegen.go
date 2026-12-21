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
	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	"github.com/go-chi/chi/v5"
)

const (
	// maxBriefChars caps the generation brief at 5,000 runes.
	maxBriefChars = 5000
	// maxGenerateBodyBytes caps the generate request body at 32 KiB.
	maxGenerateBodyBytes = 32 << 10
	// defaultGenerationBudget bounds one theme generation end to end when
	// neither a host override nor the generation service reports a budget:
	// three rounds (the generation and two repairs; theme generation has
	// no malformed-response re-ask), each a first attempt plus a
	// doubled-budget retry, each call windowed by its token budget at the
	// default 100 tokens/second (65536 tokens → 655s, 131072 → 1310s;
	// 3 × (655 + 1310) = 5895s).
	defaultGenerationBudget = 5895 * time.Second
	// defaultReviseBudget bounds one theme revision end to end when
	// neither a host override nor the generation service reports a
	// revision budget: four rounds (the revise call, its one
	// malformed-response re-ask, and two repairs), each a first attempt
	// plus a doubled-budget retry, each call windowed as above
	// (4 × (655 + 1310) = 7860s).
	defaultReviseBudget = 7860 * time.Second
	// maxConcurrentGenerations bounds server-wide parallel generations.
	maxConcurrentGenerations = 2
	// maxQueuedGenerations bounds jobs waiting for a free generation slot.
	maxQueuedGenerations = 8
	// jobKindGenerate is the jobs kind for theme generations.
	jobKindGenerate = "theme_generate"
	// jobKindRevise is the jobs kind for theme revisions.
	jobKindRevise = "theme_revise"
	// maxReviseBodyBytes caps the revise request body at 64 KiB: the
	// feedback contract (20 items × 500 runes) needs headroom for
	// multi-byte runes plus JSON overhead.
	maxReviseBodyBytes = 64 << 10
	// asyncByDefault selects the 202 answer without a Prefer header. It is
	// false in v1.12 so existing clients keep today's behaviour; Prefer:
	// respond-async opts in, Prefer: wait always waits.
	asyncByDefault = false

	// snapshotCacheControl bounds snapshot freshness: installed theme files
	// carry no content hash, so a short private TTL keeps a re-installed
	// theme from serving a stale frame.
	snapshotCacheControl = "private, max-age=300"

	// snapshotFrameOptions lets the admin panel frame the snapshot. The root
	// security middleware stamps every response DENY, so the handler must
	// override it — and the inherited frame-ancestors 'none' — before the
	// headers are written.
	snapshotFrameOptions = "SAMEORIGIN"

	// snapshotCSP replaces the global content policy for the snapshot document.
	// frame-ancestors 'self' is the actual unlock (the admin panel is
	// same-origin); script-src 'none' keeps a model-injected script in a
	// generated template from ever executing; style-src preserves the CDN
	// stylesheets the embedded layouts carry, and font-src their KaTeX
	// webfonts (same host — the stylesheet already trusts it).
	snapshotCSP = "default-src 'none'; style-src 'unsafe-inline' https://cdn.jsdelivr.net; " +
		"img-src 'self' data:; font-src 'self' https://cdn.jsdelivr.net; frame-ancestors 'self'; " +
		"base-uri 'none'; form-action 'none'; script-src 'none'"

	// snapshotPlaceholder is the degraded snapshot document: a visual
	// affordance must never break the themes listing, so an unknown or
	// broken theme renders this instead of an error.
	snapshotPlaceholder = `<!DOCTYPE html>
<html lang="en">
<head><meta charset="UTF-8"><title>Snapshot unavailable</title></head>
<body><p>Theme snapshot unavailable.</p></body>
</html>`
)

var (
	// generateSemaphore bounds parallel AI generations server-wide so one
	// curious admin cannot torch the AI quota.
	generateSemaphore = make(chan struct{}, maxConcurrentGenerations)
)

// generateRequest is the JSON body for the generate endpoint.
type generateRequest struct {
	Description       string `json:"description"`
	Style             string `json:"style"`
	TemplateOverrides bool   `json:"templateOverrides"`
	Edition           string `json:"edition"`
}

// reviseRequest is the JSON body for the revise endpoint.
type reviseRequest struct {
	Feedback []string `json:"feedback"`
}

// themeResponse is the JSON projection of a generated theme.
type themeResponse struct {
	Name      string            `json:"name"`
	Edition   string            `json:"edition"`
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

// installedThemeResponse is the JSON projection of an installed theme.
type installedThemeResponse struct {
	Name      string `json:"name"`
	Edition   string `json:"edition"`
	CreatedAt string `json:"createdAt"`
	Active    bool   `json:"active"`
	Source    string `json:"source"`
	Revision  int    `json:"revision"`
	RevisedAt string `json:"revisedAt,omitempty"`
}

// generationErrorDetails is the error.details payload for a failed
// generation: the final validation report plus the run's token usage.
type generationErrorDetails struct {
	Valid    bool              `json:"valid"`
	Findings []findingResponse `json:"findings"`
	Usage    *jobs.TokenUsage  `json:"usage,omitempty"`
}

func toThemeResponse(theme themegendomain.Theme) themeResponse {
	return themeResponse{
		Name:      theme.Name,
		Edition:   string(theme.Edition),
		Rationale: theme.Rationale,
		Files:     theme.Files,
	}
}

func toValidationResponse(report themegendomain.ValidationReport) validationResponse {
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
func toGenerationErrorDetails(report themegendomain.ValidationReport, usage jobs.TokenUsage) generationErrorDetails {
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

func toInstalledThemeResponse(theme themegendomain.InstalledTheme) installedThemeResponse {
	response := installedThemeResponse{
		Name:      theme.Name,
		Edition:   string(theme.Edition),
		CreatedAt: theme.CreatedAt.Format(time.RFC3339),
		Active:    theme.Active,
		Source:    theme.Source,
		Revision:  theme.Revision,
	}
	if !theme.RevisedAt.IsZero() {
		response.RevisedAt = theme.RevisedAt.Format(time.RFC3339)
	}
	return response
}

func mapThemeError(err error) (int, string, string) {
	switch {
	case errors.Is(err, themegendomain.ErrInvalidFeedback):
		return http.StatusUnprocessableEntity, "invalid_feedback", "Invalid feedback"
	case errors.Is(err, themegendomain.ErrInvalidBrief):
		return http.StatusBadRequest, "invalid_brief", "Invalid brief"
	case errors.Is(err, themegendomain.ErrInvalidThemeName):
		return http.StatusBadRequest, "invalid_theme_name", "Invalid theme name"
	case errors.Is(err, themegendomain.ErrPathNotAllowed):
		return http.StatusBadRequest, "invalid_theme", "Theme contains disallowed paths"
	case errors.Is(err, themegendomain.ErrSizeLimitExceeded):
		return http.StatusBadRequest, "theme_too_large", "Theme exceeds size limits"
	case errors.Is(err, themegendomain.ErrThemeExists):
		return http.StatusConflict, "theme_exists", "Theme already exists"
	case errors.Is(err, themegendomain.ErrThemeNotFound):
		return http.StatusNotFound, "theme_not_found", "Theme not found"
	case errors.Is(err, themegendomain.ErrThemeActive):
		return http.StatusConflict, "theme_active", "Theme is active"
	case errors.Is(err, themegendomain.ErrActivationFailed):
		return http.StatusInternalServerError, "activation_failed", "Failed to activate theme"
	case errors.Is(err, themegendomain.ErrGenerationUnavailable):
		return http.StatusServiceUnavailable, "generation_unavailable", "Theme generation is not configured"
	case errors.Is(err, themegendomain.ErrGenerationTimeout):
		return http.StatusGatewayTimeout, "generation_timeout", "The model took too long"
	case errors.Is(err, context.DeadlineExceeded):
		return http.StatusGatewayTimeout, "generation_timeout", "The model took too long"
	case errors.Is(err, themegendomain.ErrOutputBudgetExhausted):
		return http.StatusInternalServerError, "output_budget_exhausted", "The model used its output budget on reasoning"
	case errors.Is(err, themegendomain.ErrReviseTooLarge):
		return http.StatusUnprocessableEntity, "revise_too_large", "Previous files are too large to revise"
	case errors.Is(err, themegendomain.ErrThemeNotGenerated):
		return http.StatusUnprocessableEntity, "theme_not_generated", "Only generated themes can be revised"
	case errors.Is(err, themegendomain.ErrGenerationFailed):
		return http.StatusInternalServerError, "generation_failed", "Failed to generate theme"
	default:
		return http.StatusInternalServerError, "generation_failed", "Failed to generate theme"
	}
}

// ThemeService is the generation orchestration seam the handler drives. It
// mirrors the domain Service's persistence-facing methods so mocks stay
// narrow.
type ThemeService interface {
	Generate(ctx context.Context, brief themegendomain.Brief, edition themegendomain.Edition) (themegendomain.Theme, themegendomain.ValidationReport, error)
	Revise(ctx context.Context, name string, feedback []string, edition themegendomain.Edition) (themegendomain.Theme, themegendomain.ValidationReport, themegendomain.Revision, error)
	Validate(ctx context.Context, theme themegendomain.Theme) themegendomain.ValidationReport
	List(ctx context.Context) ([]themegendomain.InstalledTheme, error)
	Get(ctx context.Context, name string) (themegendomain.Theme, error)
	Delete(ctx context.Context, name string) error
	Zip(ctx context.Context, name string) ([]byte, error)
}

// ThemeActivationStore persists the active installed theme: the [theme]
// active value the edition composes over the embedded default.
type ThemeActivationStore interface {
	ActiveTheme(ctx context.Context) string
	SaveActive(ctx context.Context, name string) error
	ClearActive(ctx context.Context) error
}

// ThemeReloader swaps the live content-site surfaces to the active theme
// without a restart. It is satisfied by the edition; a nil reloader keeps
// the restart-hint behavior.
type ThemeReloader interface {
	Reload(ctx context.Context) error
}

// ThemeSnapshotter renders an installed theme's homepage to a standalone
// HTML document for admin snapshots. It is satisfied by the edition; a nil
// snapshotter keeps the snapshot endpoint unavailable.
type ThemeSnapshotter interface {
	SnapshotTheme(name string) (string, error)
}

// RoleCapabilities is the narrow role-registry seam this handler depends on.
// Core satisfies it with an adapter over *role.Service (which cannot be
// imported here); the users module implements it natively when it lands.
type RoleCapabilities interface {
	CanPublish(name string) bool
	IsAdmin(name string) bool
}

// ThemGenHandlerOption configures a ThemGenHandler. A role service makes the
// publish and admin capabilities config-driven; without one every
// authenticated user may call every endpoint (the legacy behavior).
type ThemGenHandlerOption func(*ThemGenHandler)

// WithRoleService attaches the config-driven role registry so generation is
// gated by CanPublish and management by IsAdmin.
func WithRoleService(rs RoleCapabilities) ThemGenHandlerOption {
	return func(h *ThemGenHandler) {
		h.roleService = rs
	}
}

// WithJobStore supplies the store generation jobs are recorded in. Without
// one the handler keeps an in-memory store.
func WithJobStore(store jobs.Store) ThemGenHandlerOption {
	return func(h *ThemGenHandler) {
		h.jobStore = store
	}
}

// WithJobObserver installs a callback invoked exactly once when a
// generation job ends, with the finished job.
func WithJobObserver(observe func(jobs.Job)) ThemGenHandlerOption {
	return func(h *ThemGenHandler) {
		h.observer = observe
	}
}

// WithGenerateTimeout sets the total time budget for one generation,
// replacing the budget derived from the per-call windows on both the job
// and wait paths. Non-positive values select the derived budget.
func WithGenerateTimeout(timeout time.Duration) ThemGenHandlerOption {
	return func(h *ThemGenHandler) {
		h.generateTimeout = timeout
	}
}

// ThemGenHandler serves the AI theme generator surface: generate, list,
// download, activate, deactivate, delete, preview, preview status, and
// snapshot.
type ThemGenHandler struct {
	service         ThemeService
	activations     ThemeActivationStore
	reloader        ThemeReloader
	previewKey      []byte
	previewSecure   bool
	snapshotter     ThemeSnapshotter
	logger          kernel.Logger
	generateTimeout time.Duration
	defaultEdition  themegendomain.Edition
	roleService     RoleCapabilities
	jobStore        jobs.Store
	observer        func(jobs.Job)
	runner          *jobs.Runner
}

// publishAllowed reports whether the caller's role may generate. Without a
// role service every authenticated user may, matching the legacy behavior.
func (h *ThemGenHandler) publishAllowed(r *http.Request) bool {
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

// adminAllowed reports whether the caller's role may manage themes. Without a
// role service every authenticated user may, matching the legacy behavior.
func (h *ThemGenHandler) adminAllowed(r *http.Request) bool {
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

func (h *ThemGenHandler) requirePrincipal(w http.ResponseWriter, r *http.Request) bool {
	if _, ok := kernel.PrincipalFromContext(r.Context()); !ok {
		sendErrorResponse(w, http.StatusUnauthorized, "unauthorized", "User not authenticated", nil)
		return false
	}
	return true
}

// generateTimeoutOrDefault resolves the total generation budget: the host
// override when set, else the budget the generation service reports (the
// sum of its per-call windows), else the derived default.
func (h *ThemGenHandler) generateTimeoutOrDefault() time.Duration {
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
func (h *ThemGenHandler) generationBudgetSeconds() int {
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
func (h *ThemGenHandler) reviseTimeoutOrDefault() time.Duration {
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
func (h *ThemGenHandler) reviseBudgetSeconds() int {
	budget := h.reviseTimeoutOrDefault()
	if budget <= 0 {
		return 0
	}
	return int((budget + time.Second - 1) / time.Second)
}

// queueSnapshot returns the current generation queue depths.
func (h *ThemGenHandler) queueSnapshot() queueResponse {
	running, waiting := h.runner.Stats()
	return queueResponse{Running: running, Waiting: waiting}
}

// generationData is today's 200 data object for a generated theme, plus
// the run's token usage when any model call reported it.
func (h *ThemGenHandler) generationData(theme themegendomain.Theme, report themegendomain.ValidationReport, usage jobs.TokenUsage) map[string]any {
	data := map[string]any{
		"theme":      toThemeResponse(theme),
		"validation": toValidationResponse(report),
	}
	if usage != (jobs.TokenUsage{}) {
		data["usage"] = usage
	}
	return data
}

// runGeneration executes one generation job and maps its outcome to the
// job result or job error. It logs a failure once, as the wait path does.
func (h *ThemGenHandler) runGeneration(ctx context.Context, brief themegendomain.Brief, edition themegendomain.Edition) (json.RawMessage, *jobs.JobError) {
	recorder := jobs.NewUsageRecorder()
	ctx = jobs.WithUsageRecorder(ctx, recorder)
	theme, report, err := h.service.Generate(ctx, brief, edition)
	usage := recorder.Usage()
	if err != nil {
		status, code, message := mapThemeError(err)
		h.logger.Error("Failed to generate theme: %v", err)
		if errors.Is(err, themegendomain.ErrGenerationTimeout) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, themegendomain.ErrOutputBudgetExhausted) {
			// A timed-out or budget-exhausted repair must not surface the
			// previous draft's stale validation findings as the failure.
			report = themegendomain.ValidationReport{}
		}
		details, _ := json.Marshal(toGenerationErrorDetails(report, usage))
		return nil, &jobs.JobError{Status: status, Code: code, Message: message, Details: details}
	}
	data, err := json.Marshal(h.generationData(theme, report, usage))
	if err != nil {
		h.logger.Error("Failed to encode generated theme: %v", err)
		return nil, &jobs.JobError{Status: http.StatusInternalServerError, Code: "generation_failed", Message: "Failed to generate theme"}
	}
	return data, nil
}

// generateAsync starts a generation job and answers 202 at once.
func (h *ThemGenHandler) generateAsync(w http.ResponseWriter, r *http.Request, brief themegendomain.Brief, edition themegendomain.Edition) {
	job, err := h.runner.Enqueue(r.Context(), jobs.Job{
		Kind:          jobKindGenerate,
		BudgetSeconds: h.generationBudgetSeconds(),
	}, func(ctx context.Context) (json.RawMessage, *jobs.JobError) {
		return h.runGeneration(ctx, brief, edition)
	})
	if errors.Is(err, jobs.ErrQueueFull) {
		sendErrorResponse(w, http.StatusTooManyRequests, "generation_queue_full", "Theme generation queue is full", nil)
		return
	}
	if err != nil {
		h.logger.Error("Failed to enqueue theme generation: %v", err)
		sendErrorResponse(w, http.StatusInternalServerError, "generation_failed", "Failed to generate theme", nil)
		return
	}
	sendSuccessResponse(w, http.StatusAccepted, map[string]any{
		"jobId": job.ID,
		"state": string(job.State),
		"queue": h.queueSnapshot(),
	})
}

// generateAndWait runs one generation in the request, as before jobs.
func (h *ThemGenHandler) generateAndWait(w http.ResponseWriter, r *http.Request, brief themegendomain.Brief, edition themegendomain.Edition) {
	select {
	case generateSemaphore <- struct{}{}:
		defer func() { <-generateSemaphore }()
	default:
		sendErrorResponse(w, http.StatusTooManyRequests, "generation_busy", "Theme generation is busy", nil)
		return
	}
	// The request context (not WithoutCancel) bounds the wait: a client
	// that disconnects releases its generation slot instead of pinning it
	// for the whole budget, matching the module and plugin handlers.
	ctx, cancel := context.WithTimeout(r.Context(), h.generateTimeoutOrDefault())
	defer cancel()
	recorder := jobs.NewUsageRecorder()
	ctx = jobs.WithUsageRecorder(ctx, recorder)
	theme, report, err := h.service.Generate(ctx, brief, edition)
	usage := recorder.Usage()
	if err != nil {
		status, code, message := mapThemeError(err)
		h.logger.Error("Failed to generate theme: %v", err)
		if errors.Is(err, themegendomain.ErrGenerationTimeout) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, themegendomain.ErrOutputBudgetExhausted) {
			report = themegendomain.ValidationReport{}
		}
		sendErrorResponse(w, status, code, message, toGenerationErrorDetails(report, usage))
		return
	}
	sendSuccessResponse(w, http.StatusOK, h.generationData(theme, report, usage))
}

// reviseData is the 200 data object for a revised theme: the generation
// shape plus the new revision number.
func (h *ThemGenHandler) reviseData(theme themegendomain.Theme, report themegendomain.ValidationReport, revision themegendomain.Revision, usage jobs.TokenUsage) map[string]any {
	data := h.generationData(theme, report, usage)
	data["revision"] = revision.Number
	return data
}

// runRevision executes one revision job and maps its outcome.
func (h *ThemGenHandler) runRevision(ctx context.Context, name string, feedback []string, edition themegendomain.Edition) (json.RawMessage, *jobs.JobError) {
	recorder := jobs.NewUsageRecorder()
	ctx = jobs.WithUsageRecorder(ctx, recorder)
	theme, report, revision, err := h.service.Revise(ctx, name, feedback, edition)
	usage := recorder.Usage()
	if err != nil {
		status, code, message := mapThemeError(err)
		h.logger.Error("Failed to revise theme: %v", err)
		if errors.Is(err, themegendomain.ErrGenerationTimeout) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, themegendomain.ErrOutputBudgetExhausted) {
			report = themegendomain.ValidationReport{}
		}
		details, _ := json.Marshal(toGenerationErrorDetails(report, usage))
		return nil, &jobs.JobError{Status: status, Code: code, Message: message, Details: details}
	}
	data, err := json.Marshal(h.reviseData(theme, report, revision, usage))
	if err != nil {
		h.logger.Error("Failed to encode revised theme: %v", err)
		return nil, &jobs.JobError{Status: http.StatusInternalServerError, Code: "generation_failed", Message: "Failed to revise theme"}
	}
	return data, nil
}

// reviseAsync starts a revision job and answers 202 at once.
func (h *ThemGenHandler) reviseAsync(w http.ResponseWriter, r *http.Request, name string, feedback []string, edition themegendomain.Edition) {
	job, err := h.runner.Enqueue(r.Context(), jobs.Job{
		Kind:          jobKindRevise,
		BudgetSeconds: h.reviseBudgetSeconds(),
	}, func(ctx context.Context) (json.RawMessage, *jobs.JobError) {
		return h.runRevision(ctx, name, feedback, edition)
	})
	if errors.Is(err, jobs.ErrQueueFull) {
		sendErrorResponse(w, http.StatusTooManyRequests, "generation_queue_full", "Theme generation queue is full", nil)
		return
	}
	if err != nil {
		h.logger.Error("Failed to enqueue theme revision: %v", err)
		sendErrorResponse(w, http.StatusInternalServerError, "generation_failed", "Failed to revise theme", nil)
		return
	}
	sendSuccessResponse(w, http.StatusAccepted, map[string]any{
		"jobId": job.ID,
		"state": string(job.State),
		"queue": h.queueSnapshot(),
	})
}

// reviseAndWait runs one revision in the request.
func (h *ThemGenHandler) reviseAndWait(w http.ResponseWriter, r *http.Request, name string, feedback []string, edition themegendomain.Edition) {
	select {
	case generateSemaphore <- struct{}{}:
		defer func() { <-generateSemaphore }()
	default:
		sendErrorResponse(w, http.StatusTooManyRequests, "generation_busy", "Theme generation is busy", nil)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), h.reviseTimeoutOrDefault())
	defer cancel()
	recorder := jobs.NewUsageRecorder()
	ctx = jobs.WithUsageRecorder(ctx, recorder)
	theme, report, revision, err := h.service.Revise(ctx, name, feedback, edition)
	usage := recorder.Usage()
	if err != nil {
		status, code, message := mapThemeError(err)
		h.logger.Error("Failed to revise theme: %v", err)
		if errors.Is(err, themegendomain.ErrGenerationTimeout) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, themegendomain.ErrOutputBudgetExhausted) {
			report = themegendomain.ValidationReport{}
		}
		sendErrorResponse(w, status, code, message, toGenerationErrorDetails(report, usage))
		return
	}
	sendSuccessResponse(w, http.StatusOK, h.reviseData(theme, report, revision, usage))
}

// latestGenerationJob returns the newest job across the generation and
// revision kinds, for the no-id status answer.
func (h *ThemGenHandler) latestGenerationJob(ctx context.Context) (jobs.Job, error) {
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

// restoreActive writes name back as the active theme, clearing to the
// embedded default when name is empty. It backs the transactional revert
// when a reload fails after the config write.
func (h *ThemGenHandler) restoreActive(ctx context.Context, name string) error {
	if name == "" {
		return h.activations.ClearActive(ctx)
	}
	return h.activations.SaveActive(ctx, name)
}

// SetPreviewKey installs the cookie-signing key for the preview endpoints.
// Without it Preview answers 503; StopPreview still clears the cookie.
func (h *ThemGenHandler) SetPreviewKey(key []byte, secure bool) {
	h.previewKey = key
	h.previewSecure = secure
}

// SetSnapshotRenderer installs the edition's snapshot closure for the
// snapshot endpoint. Without it Snapshot answers 503.
func (h *ThemGenHandler) SetSnapshotRenderer(snapshotter ThemeSnapshotter) {
	h.snapshotter = snapshotter
}

// Generate creates a theme from a natural-language brief, validates it, and
// auto-installs it as inactive.
func (h *ThemGenHandler) Generate(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.publishAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Theme generation is not configured", nil)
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
	edition := h.defaultEdition
	if trimmed := themegendomain.Edition(strings.TrimSpace(req.Edition)); trimmed != "" {
		edition = trimmed
	}
	brief := themegendomain.NewBrief(description, strings.TrimSpace(req.Style), req.TemplateOverrides)
	if jobs.PrefersAsync(r) || (asyncByDefault && !jobs.PrefersWait(r)) {
		h.generateAsync(w, r, brief, edition)
		return
	}
	h.generateAndWait(w, r, brief, edition)
}

// Revise creates a new revision of an installed theme from the owner's
// feedback list, keeping everything the feedback does not touch. Same
// job flow as generate: waits by default, 202 with Prefer:
// respond-async, Prefer: wait always waits; invalid feedback answers
// 422 at once.
func (h *ThemGenHandler) Revise(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.publishAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Theme generation is not configured", nil)
		return
	}
	name := strings.TrimSpace(chi.URLParam(r, "name"))
	if name == "" {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_theme_name", "Theme name is required", nil)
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
	feedback, err := themegendomain.ValidateFeedback(req.Feedback)
	if err != nil {
		sendErrorResponse(w, http.StatusUnprocessableEntity, "invalid_feedback", "Invalid feedback", nil)
		return
	}
	if jobs.PrefersAsync(r) || (asyncByDefault && !jobs.PrefersWait(r)) {
		h.reviseAsync(w, r, name, feedback, h.defaultEdition)
		return
	}
	h.reviseAndWait(w, r, name, feedback, h.defaultEdition)
}

// GenerateStatus reports one generation job by id, or the newest theme
// generation job when no id is given.
func (h *ThemGenHandler) GenerateStatus(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.publishAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Theme generation is not configured", nil)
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
		h.logger.Error("Failed to read theme generation job: %v", err)
		sendErrorResponse(w, http.StatusInternalServerError, "generation_failed", "Failed to generate theme", nil)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	sendSuccessResponse(w, http.StatusOK, map[string]any{
		"jobId": job.ID,
		"job":   job,
		"queue": h.queueSnapshot(),
	})
}

// List returns the installed themes with active markers.
func (h *ThemGenHandler) List(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.adminAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Theme generation is not configured", nil)
		return
	}
	themes, err := h.service.List(r.Context())
	if err != nil {
		h.logger.Error("Failed to list themes: %v", err)
		sendErrorResponse(w, http.StatusInternalServerError, "generation_failed", "Failed to list themes", nil)
		return
	}
	items := make([]installedThemeResponse, 0, len(themes))
	for _, theme := range themes {
		items = append(items, toInstalledThemeResponse(theme))
	}
	sendSuccessResponse(w, http.StatusOK, map[string]any{"themes": items})
}

// Download streams the theme zip with a THEME_DIR install README.
func (h *ThemGenHandler) Download(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.adminAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Theme generation is not configured", nil)
		return
	}
	name := strings.TrimSpace(chi.URLParam(r, "name"))
	if name == "" {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_theme_name", "Theme name is required", nil)
		return
	}
	payload, err := h.service.Zip(r.Context(), name)
	if err != nil {
		status, code, message := mapThemeError(err)
		h.logger.Error("Failed to download theme: %v", err)
		sendErrorResponse(w, status, code, message, nil)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", "attachment; filename=\""+name+".zip\"")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(payload)
}

// Activate validates the theme, writes [theme] active, and hot-reloads the
// content-site surfaces when a reloader is attached (restart to apply
// otherwise). A reload failure reverts the config write and reports an
// error so activation stays transactional.
func (h *ThemGenHandler) Activate(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.adminAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Theme generation is not configured", nil)
		return
	}
	name := strings.TrimSpace(chi.URLParam(r, "name"))
	if name == "" {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_theme_name", "Theme name is required", nil)
		return
	}
	if h.activations == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "activation_failed", "Theme activation is not configured", nil)
		return
	}
	prev := h.activations.ActiveTheme(r.Context())
	theme, err := h.service.Get(r.Context(), name)
	if err != nil {
		status, code, message := mapThemeError(err)
		sendErrorResponse(w, status, code, message, nil)
		return
	}
	report := h.service.Validate(r.Context(), theme)
	if !report.Valid {
		h.logger.Error("Theme activation refused by validation: %s", name)
		sendErrorResponse(w, http.StatusBadRequest, "activation_failed", "Theme failed validation", toValidationResponse(report))
		return
	}
	if err := h.activations.SaveActive(r.Context(), name); err != nil {
		h.logger.Error("Failed to activate theme: %v", err)
		sendErrorResponse(w, http.StatusInternalServerError, "activation_failed", "Failed to activate theme", nil)
		return
	}
	requiresRestart := true
	if h.reloader != nil {
		if err := h.reloader.Reload(r.Context()); err != nil {
			h.logger.Error("Failed to reload theme after activation: %v", err)
			if rerr := h.restoreActive(r.Context(), prev); rerr != nil {
				h.logger.Error("Failed to revert theme activation: %v", rerr)
			}
			sendErrorResponse(w, http.StatusInternalServerError, "activation_failed", "Failed to activate theme", nil)
			return
		}
		requiresRestart = false
	}
	sendSuccessResponse(w, http.StatusOK, map[string]any{"activated": true, "requiresRestart": requiresRestart})
}

// Deactivate clears [theme] active back to the embedded default and
// hot-reloads the content-site surfaces when a reloader is attached. A
// reload failure restores the previous value and reports an error.
func (h *ThemGenHandler) Deactivate(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.adminAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.activations == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "activation_failed", "Theme activation is not configured", nil)
		return
	}
	prev := h.activations.ActiveTheme(r.Context())
	if err := h.activations.ClearActive(r.Context()); err != nil {
		h.logger.Error("Failed to deactivate theme: %v", err)
		sendErrorResponse(w, http.StatusInternalServerError, "activation_failed", "Failed to deactivate theme", nil)
		return
	}
	requiresRestart := true
	if h.reloader != nil {
		if err := h.reloader.Reload(r.Context()); err != nil {
			h.logger.Error("Failed to reload theme after deactivation: %v", err)
			if rerr := h.restoreActive(r.Context(), prev); rerr != nil {
				h.logger.Error("Failed to revert theme deactivation: %v", rerr)
			}
			sendErrorResponse(w, http.StatusInternalServerError, "activation_failed", "Failed to deactivate theme", nil)
			return
		}
		requiresRestart = false
	}
	sendSuccessResponse(w, http.StatusOK, map[string]any{"activated": false, "requiresRestart": requiresRestart})
}

// Delete removes an installed theme (409 while active).
func (h *ThemGenHandler) Delete(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.adminAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "generation_unavailable", "Theme generation is not configured", nil)
		return
	}
	name := strings.TrimSpace(chi.URLParam(r, "name"))
	if name == "" {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_theme_name", "Theme name is required", nil)
		return
	}
	if err := h.service.Delete(r.Context(), name); err != nil {
		status, code, message := mapThemeError(err)
		h.logger.Error("Failed to delete theme: %v", err)
		sendErrorResponse(w, status, code, message, nil)
		return
	}
	// A deleted theme leaves a dangling preview cookie behind: clear it when
	// it names the theme just removed so the browser falls back immediately
	// instead of idling until the cookie's TTL.
	h.clearPreviewForTheme(w, r, name)
	sendSuccessResponse(w, http.StatusOK, map[string]any{"deleted": true})
}

// clearPreviewForTheme clears the preview cookie when it carries a valid
// signature for name. Forged, malformed, or other-theme cookies are left
// alone; without a key nothing is verifiable and nothing is cleared.
func (h *ThemGenHandler) clearPreviewForTheme(w http.ResponseWriter, r *http.Request, name string) {
	if h.previewKey == nil {
		return
	}
	cookie, err := r.Cookie(PreviewCookieName)
	if err != nil {
		return
	}
	previewed, ok := VerifyPreviewCookie(cookie.Value, h.previewKey)
	if !ok || previewed != name {
		return
	}
	ClearPreviewCookie(w, h.previewSecure)
}

// Preview validates the theme and sets a short-lived signed preview cookie
// so the content site renders that theme for this browser only. It changes
// nothing server-side: activation still applies the theme to everyone.
func (h *ThemGenHandler) Preview(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.publishAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.service == nil || h.previewKey == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "preview_unavailable", "Theme preview is not configured", nil)
		return
	}
	name := strings.TrimSpace(chi.URLParam(r, "name"))
	if name == "" {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_theme_name", "Theme name is required", nil)
		return
	}
	theme, err := h.service.Get(r.Context(), name)
	if err != nil {
		status, code, message := mapThemeError(err)
		sendErrorResponse(w, status, code, message, nil)
		return
	}
	report := h.service.Validate(r.Context(), theme)
	if !report.Valid {
		h.logger.Error("Theme preview refused by validation: %s", name)
		sendErrorResponse(w, http.StatusBadRequest, "activation_failed", "Theme failed validation", toValidationResponse(report))
		return
	}
	value, expiresAt := SignPreviewCookie(name, h.previewKey)
	SetPreviewCookie(w, value, expiresAt, h.previewSecure)
	sendSuccessResponse(w, http.StatusOK, map[string]any{
		"preview":   true,
		"expiresAt": expiresAt.Format(time.RFC3339),
	})
}

// StopPreview clears the preview cookie so the content site renders the
// active theme again.
func (h *ThemGenHandler) StopPreview(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.publishAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	ClearPreviewCookie(w, h.previewSecure)
	sendSuccessResponse(w, http.StatusOK, map[string]any{"preview": false})
}

// PreviewStatus reports whether this browser holds a valid preview cookie.
// The UI polls it on mount so the stop-preview affordance only renders while
// a preview is actually active; without a key every cookie is unverifiable
// and the answer is always false.
func (h *ThemGenHandler) PreviewStatus(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.publishAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.previewKey == nil {
		sendSuccessResponse(w, http.StatusOK, map[string]any{"preview": false})
		return
	}
	cookie, err := r.Cookie(PreviewCookieName)
	if err != nil {
		sendSuccessResponse(w, http.StatusOK, map[string]any{"preview": false})
		return
	}
	name, ok := VerifyPreviewCookie(cookie.Value, h.previewKey)
	if !ok {
		sendSuccessResponse(w, http.StatusOK, map[string]any{"preview": false})
		return
	}
	sendSuccessResponse(w, http.StatusOK, map[string]any{"preview": true, "theme": name})
}

// Snapshot renders the installed theme's homepage to a standalone HTML
// document for the admin panel's snapshot frames. Unknown or broken themes
// degrade to a placeholder document; without a renderer the endpoint is
// unavailable.
func (h *ThemGenHandler) Snapshot(w http.ResponseWriter, r *http.Request) {
	if !h.requirePrincipal(w, r) {
		return
	}
	if !h.adminAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}
	if h.snapshotter == nil {
		sendErrorResponse(w, http.StatusServiceUnavailable, "snapshot_unavailable", "Theme snapshots are not configured", nil)
		return
	}
	name := strings.TrimSpace(chi.URLParam(r, "name"))
	if name == "" {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_theme_name", "Theme name is required", nil)
		return
	}
	doc, err := h.snapshotter.SnapshotTheme(name)
	if err != nil {
		h.logger.Error("Failed to render theme snapshot: %v", err)
		doc = snapshotPlaceholder
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", snapshotCacheControl)
	w.Header().Set("X-Frame-Options", snapshotFrameOptions)
	// The override is mode-independent: in report-only deployments the
	// middleware's report header carries the same frame-ancestors 'none',
	// so it goes and the enforcing snapshot policy stands alone.
	w.Header().Del("Content-Security-Policy-Report-Only")
	w.Header().Set("Content-Security-Policy", snapshotCSP)
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, doc)
}

// NewThemGenHandler builds the theme generator handler. A nil logger falls
// back to the kernel's stderr logger so failures always leave a trace. A nil
// reloader keeps the restart-hint activation behavior.
func NewThemGenHandler(
	service ThemeService,
	activations ThemeActivationStore,
	logger kernel.Logger,
	defaultEdition themegendomain.Edition,
	reloader ThemeReloader,
	opts ...ThemGenHandlerOption,
) *ThemGenHandler {
	runnerLogger := logger
	if logger == nil {
		logger = kernel.DefaultLogger()
	}
	if defaultEdition == "" {
		defaultEdition = themegendomain.EditionBlog
	}
	h := &ThemGenHandler{
		service:        service,
		activations:    activations,
		reloader:       reloader,
		logger:         logger,
		defaultEdition: defaultEdition,
	}
	for _, opt := range opts {
		opt(h)
	}
	if h.jobStore == nil {
		h.jobStore = jobs.NewMemoryStore()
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
