package plugingen

import (
	"context"
	"crypto/rand"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aristorinjuang/lesstruct/kernel/jobs"
)

const (
	// maxRepairAttempts caps how many times a failing project is sent back to
	// the model with its validation findings before generation gives up.
	maxRepairAttempts = 2
	// maxReviseFileRunes caps one previous file echoed into a revise
	// prompt, mirroring the infrastructure prompt builder: a cut Go
	// file would fail validation only after paid repair calls.
	maxReviseFileRunes = 16000
	// maxRevisePromptRunes caps a revise prompt in total: the previous
	// files it echoes, the feedback, and the previous-declarations
	// block. The prompt builder echoes every file (it truncates each
	// one individually, but never omits one), so past this cap the
	// prompt would grow past the intended budget unbounded.
	maxRevisePromptRunes = 200000
	// revisePromptOverheadRunes reserves the prompt builder's fixed
	// header (language hint, instruction, plugin name) on top of the
	// echoed files, the feedback, and the previous-declarations
	// block, which validateReviseFiles counts at its actual length.
	revisePromptOverheadRunes = 1000
	// ruleProjectHooks is the validation rule for declared hooks.
	ruleProjectHooks = "project-hooks"
	// ruleProjectCapabilities is the validation rule for capabilities.
	ruleProjectCapabilities = "project-capabilities"
	// ruleProjectHTTPPattern is the validation rule for HTTP patterns.
	ruleProjectHTTPPattern = "project-http-pattern"
	// ruleProjectDBPermission is the validation rule for DB permissions.
	ruleProjectDBPermission = "project-db-permission"
)

var (
	briefWordPattern = regexp.MustCompile(`[a-z0-9]+`)
)

// slugifyBrief derives a project slug from the brief keywords plus a random
// suffix. It is the fallback when the model returns an unusable name.
func slugifyBrief(description string) string {
	lowered := strings.ToLower(description)
	words := briefWordPattern.FindAllString(lowered, -1)
	kept := make([]string, 0, 3)
	for _, word := range words {
		if len(word) < 3 {
			continue
		}
		kept = append(kept, word)
		if len(kept) == 3 {
			break
		}
	}
	base := strings.Join(kept, "-")
	if base == "" {
		base = "plugin"
	}
	var suffix [3]byte
	_, _ = rand.Read(suffix[:])
	extra := fmt.Sprintf("%02x%02x%02x", suffix[0], suffix[1], suffix[2])
	candidate := strings.Trim(base+"-"+extra, "-")
	if len(candidate) > maxProjectNameRunes {
		candidate = candidate[:maxProjectNameRunes]
	}
	return candidate
}

// errorProblems extracts error-severity findings as repair instructions:
// "<rule>: <message>" when a rule is present, the message alone otherwise.
// Warnings are guidance, not blockers, and never reach the repair prompt.
func errorProblems(report ValidationReport) []string {
	problems := make([]string, 0, len(report.Findings))
	for _, finding := range report.Findings {
		if finding.Severity != FindingSeverityError {
			continue
		}
		if finding.Rule != "" {
			problems = append(problems, finding.Rule+": "+finding.Message)
			continue
		}
		problems = append(problems, finding.Message)
	}
	return problems
}

// reviseBrief derives the generation brief for a revision: the stored
// rationale when the artifact carries one, otherwise a short text built
// from the owner's feedback. Language, hooks, and capabilities ride
// along from the installed project so validation compares against the
// same request the original generation used.
func reviseBrief(previous Project, feedback []string) Brief {
	description := strings.TrimSpace(previous.Rationale)
	if description == "" {
		description = "Revise " + previous.Name + ": " + strings.Join(feedback, "; ")
	}
	language := previous.Language
	if language == "" {
		language = "go"
	}
	return NewBrief(description, language, slices.Clone(previous.Hooks), slices.Clone(previous.Capabilities))
}

// validateReviseFiles refuses a revision whose previous files the
// prompt builder would truncate: the model would revise a cut copy
// and fail validation after paid repair calls. Failing here costs no
// model call. The previous-declarations block the builder restates
// (hooks, capabilities, HTTP patterns, DB permissions) counts at its
// actual length, since the HTTP and DB lists are free-form.
func validateReviseFiles(previous Project, feedback []string) error {
	var declarations strings.Builder
	declarations.WriteString("\n\nPrevious declarations:\nHooks: ")
	declarations.WriteString(strings.Join(previous.Hooks, ", "))
	if len(previous.Capabilities) > 0 {
		declarations.WriteString("\nCapabilities: ")
		declarations.WriteString(strings.Join(previous.Capabilities, ", "))
	}
	if len(previous.HTTPPatterns) > 0 {
		declarations.WriteString("\nHTTP patterns: ")
		declarations.WriteString(strings.Join(previous.HTTPPatterns, ", "))
	}
	if len(previous.DBPermissions) > 0 {
		declarations.WriteString("\nDB permissions: ")
		declarations.WriteString(strings.Join(previous.DBPermissions, ", "))
	}
	total := revisePromptOverheadRunes + utf8.RuneCountInString(declarations.String())
	for _, item := range feedback {
		total += utf8.RuneCountInString(item) + 2
	}
	for path, content := range previous.Files {
		runes := utf8.RuneCountInString(content)
		if runes > maxReviseFileRunes {
			return fmt.Errorf("%w: %w: previous file %q exceeds %d runes and cannot be revised whole", ErrReviseTooLarge, ErrGenerationFailed, path, maxReviseFileRunes)
		}
		// The builder frames each file as "--- <path> ---\n<content>\n".
		total += runes + utf8.RuneCountInString(path) + 10
	}
	if total > maxRevisePromptRunes {
		return fmt.Errorf("%w: %w: previous files exceed %d runes in total and cannot be revised whole", ErrReviseTooLarge, ErrGenerationFailed, maxRevisePromptRunes)
	}
	return nil
}

// sameGrantList reports whether two grant lists hold the same entries,
// regardless of order.
func sameGrantList(a, b []string) bool {
	left := slices.Clone(a)
	right := slices.Clone(b)
	slices.Sort(left)
	slices.Sort(right)
	return slices.Equal(left, right)
}

// grantFindings reports every grant list a revision changed from the
// previous revision: hooks, capabilities, HTTP patterns, and DB
// permissions must stay exactly as they were. An envelope that omits a
// list or empties it with [] reads the same here — both differ from a
// non-empty previous list — so neither silently drops or adds a grant;
// the findings keep the revision from installing, and when they are
// the only errors a revision refuses before repair spend.
func grantFindings(previous, project Project) []Finding {
	grants := []struct {
		rule     string
		label    string
		previous []string
		current  []string
	}{
		{ruleProjectHooks, "hooks", previous.Hooks, project.Hooks},
		{ruleProjectCapabilities, "capabilities", previous.Capabilities, project.Capabilities},
		{ruleProjectHTTPPattern, "httpPatterns", previous.HTTPPatterns, project.HTTPPatterns},
		{ruleProjectDBPermission, "dbPermissions", previous.DBPermissions, project.DBPermissions},
	}
	findings := make([]Finding, 0, len(grants))
	for _, grant := range grants {
		if sameGrantList(grant.previous, grant.current) {
			continue
		}
		expected := strings.Join(grant.previous, ", ")
		if expected == "" {
			expected = "empty"
		}
		findings = append(findings, NewFinding(grant.rule, FindingSeverityError, fmt.Sprintf("%s must stay exactly as the previous revision (%s); a revision cannot add, remove or change grants", grant.label, expected)))
	}
	return findings
}

// onlyGrantFindings reports whether every error finding in report is a
// grant freeze finding (and at least one is present): the envelope is
// otherwise valid, so the revision only asked to change grants —
// repair rounds would burn model calls asking it to take them back.
func onlyGrantFindings(report ValidationReport) bool {
	found := false
	for _, finding := range report.Findings {
		if finding.Severity != FindingSeverityError {
			continue
		}
		switch finding.Rule {
		case ruleProjectHooks, ruleProjectCapabilities, ruleProjectHTTPPattern, ruleProjectDBPermission:
			found = true
		default:
			return false
		}
	}
	return found
}

// Service orchestrates plugin generation: brief validation, AI generation,
// validation gate with a bounded repair loop, and install as a source
// project. Build compiles an installed project to WASM through the builder
// seam (nil builder disables builds).
type Service struct {
	generation PluginGenerationService
	validator  ProjectValidator
	store      ProjectStore
	builder    Builder
	sources    func(ctx context.Context) PluginSources
}

func (s *Service) pluginSources(ctx context.Context) PluginSources {
	if s.sources == nil {
		return PluginSources{}
	}
	return s.sources(ctx)
}

// validateGenerated runs the composed validator plus the generated-content
// scan. It is generation-only: manual operator projects are trusted. Hooks
// and capabilities the brief never requested surface as warnings so the
// admin sees what the model added beyond the brief.
func (s *Service) validateGenerated(ctx context.Context, brief Brief, project Project) ValidationReport {
	report := s.validator.Validate(ctx, project)
	if scanned := ScanGeneratedProjectFiles(project.Files); len(scanned) > 0 {
		report = NewFindingsReport(append(report.Findings, scanned...))
	}
	var unrequested []Finding
	for _, hook := range project.Hooks {
		if !slices.Contains(brief.Hooks, strings.TrimSpace(hook)) {
			unrequested = append(unrequested, NewFinding(ruleProjectHooks, FindingSeverityWarning, fmt.Sprintf("hook %q was not requested in the brief", hook)))
		}
	}
	for _, capability := range project.Capabilities {
		if !slices.Contains(brief.Capabilities, strings.TrimSpace(capability)) {
			unrequested = append(unrequested, NewFinding(ruleProjectCapabilities, FindingSeverityWarning, fmt.Sprintf("capability %q was not requested in the brief", capability)))
		}
	}
	if len(unrequested) > 0 {
		report = NewFindingsReport(append(report.Findings, unrequested...))
	}
	return report
}

// Generate validates the brief, asks the model, validates the result, and
// installs it as a source project. A failing result is sent back to the model
// up to maxRepairAttempts times with its findings; a still-failing project is
// refused. The final report is returned alongside the project even on success
// so the UI can surface warnings.
func (s *Service) Generate(
	ctx context.Context,
	brief Brief,
) (Project, ValidationReport, error) {
	if err := ValidateBrief(brief); err != nil {
		return Project{}, ValidationReport{}, err
	}
	if s.generation == nil {
		return Project{}, ValidationReport{}, ErrGenerationUnavailable
	}
	sources := s.pluginSources(ctx)
	jobs.Report(ctx, jobs.StageDrafting, 0)
	project, err := s.generation.GenerateProject(ctx, brief, sources)
	if err != nil {
		return Project{}, ValidationReport{}, err
	}
	if err := ValidateProjectName(project.Name); err != nil {
		project.Name = slugifyBrief(brief.Description)
	}
	if project.Language == "" {
		project.Language = "go"
	}
	if len(project.Hooks) == 0 {
		project.Hooks = brief.Hooks
	}
	jobs.Report(ctx, jobs.StageValidating, 0)
	report := s.validateGenerated(ctx, brief, project)
	attempts := 0
	for !report.Valid && attempts < maxRepairAttempts {
		jobs.Report(ctx, jobs.StageRepairing, attempts+1)
		repaired, err := s.generation.RepairProject(ctx, brief, sources, project, errorProblems(report))
		if err != nil {
			return Project{}, report, err
		}
		if err := ValidateProjectName(repaired.Name); err != nil {
			repaired.Name = project.Name
		}
		if repaired.Language == "" {
			repaired.Language = project.Language
		}
		project = repaired
		attempts++
		jobs.Report(ctx, jobs.StageValidating, attempts)
		report = s.validateGenerated(ctx, brief, project)
	}
	if !report.Valid {
		return Project{}, report, fmt.Errorf("%w: project failed validation after %d repair attempts", ErrGenerationFailed, maxRepairAttempts)
	}
	if s.store != nil {
		jobs.Report(ctx, jobs.StageInstalling, attempts)
		if err := s.store.Install(ctx, project); err != nil {
			return Project{}, report, err
		}
	}
	return project, report, nil
}

// Revise loads an installed project, asks the model to apply the owner's
// feedback while keeping everything else, runs the same validation gate
// and bounded repair loop as Generate (the repair problems carry the
// owner's feedback alongside the findings), and installs the result as a
// new revision.
func (s *Service) Revise(
	ctx context.Context,
	name string,
	feedback []string,
) (Project, ValidationReport, Revision, error) {
	feedback, err := ValidateFeedback(feedback)
	if err != nil {
		return Project{}, ValidationReport{}, Revision{}, err
	}
	if s.store == nil {
		return Project{}, ValidationReport{}, Revision{}, ErrProjectNotFound
	}
	previous, err := s.store.Get(ctx, name)
	if err != nil {
		return Project{}, ValidationReport{}, Revision{}, err
	}
	// A hand-placed tree with no manifest was never generated here:
	// refuse it like the theme generator refuses manual themes,
	// instead of revising it and inventing a manifest on install.
	if previous.ManifestMissing {
		return Project{}, ValidationReport{}, Revision{}, fmt.Errorf("%w: only generated plugins can be revised", ErrProjectNotGenerated)
	}
	if s.generation == nil {
		return Project{}, ValidationReport{}, Revision{}, ErrGenerationUnavailable
	}
	if err := validateReviseFiles(previous, feedback); err != nil {
		return Project{}, ValidationReport{}, Revision{}, err
	}
	sources := s.pluginSources(ctx)
	brief := reviseBrief(previous, feedback)
	jobs.Report(ctx, jobs.StageDrafting, 0)
	project, err := s.generation.ReviseProject(ctx, brief, sources, previous, feedback)
	if err != nil {
		return Project{}, ValidationReport{}, Revision{}, err
	}
	project.Name = previous.Name
	if project.Language == "" {
		project.Language = previous.Language
	}
	jobs.Report(ctx, jobs.StageValidating, 0)
	report := s.validateGenerated(ctx, brief, project)
	report = NewFindingsReport(append(report.Findings, grantFindings(previous, project)...))
	attempts := 0
	for !report.Valid {
		if onlyGrantFindings(report) {
			return Project{}, report, Revision{}, fmt.Errorf("%w: %w: a revision keeps its hooks, capabilities, HTTP patterns and DB permissions; generate a new plugin instead", ErrReviseGrantsChanged, ErrGenerationFailed)
		}
		if attempts >= maxRepairAttempts {
			break
		}
		jobs.Report(ctx, jobs.StageRepairing, attempts+1)
		problems := append(errorProblems(report), feedback...)
		repaired, err := s.generation.RepairProject(ctx, brief, sources, project, problems)
		if err != nil {
			return Project{}, report, Revision{}, err
		}
		repaired.Name = previous.Name
		if repaired.Language == "" {
			repaired.Language = project.Language
		}
		project = repaired
		attempts++
		jobs.Report(ctx, jobs.StageValidating, attempts)
		report = s.validateGenerated(ctx, brief, project)
		report = NewFindingsReport(append(report.Findings, grantFindings(previous, project)...))
	}
	if !report.Valid {
		return Project{}, report, Revision{}, fmt.Errorf("%w: project failed validation after %d repair attempts", ErrGenerationFailed, maxRepairAttempts)
	}
	// The grant check passed as a set; install the previous lists
	// themselves so a revision keeps its grants byte-for-byte.
	project.Hooks = slices.Clone(previous.Hooks)
	project.Capabilities = slices.Clone(previous.Capabilities)
	project.HTTPPatterns = slices.Clone(previous.HTTPPatterns)
	project.DBPermissions = slices.Clone(previous.DBPermissions)
	jobs.Report(ctx, jobs.StageInstalling, attempts)
	revision, err := s.store.Revise(ctx, project, feedback)
	if err != nil {
		return Project{}, report, Revision{}, err
	}
	project.Revision = revision.Number
	project.RevisedAt = revision.RevisedAt
	return project, report, revision, nil
}

// Revisions returns the kept earlier revisions of one installed project,
// oldest first.
func (s *Service) Revisions(ctx context.Context, name string) ([]Revision, error) {
	if s.store == nil {
		return nil, ErrProjectNotFound
	}
	return s.store.Revisions(ctx, name)
}

// RestoreRevision brings a kept earlier revision back as the installed
// project (as a new revision, so the displaced current one stays
// restorable) and returns the new revision record.
func (s *Service) RestoreRevision(ctx context.Context, name string, number int) (Revision, error) {
	if s.store == nil {
		return Revision{}, ErrProjectNotFound
	}
	return s.store.RestoreRevision(ctx, name, number)
}

// Build compiles one installed project to WASM and installs the .wasm plus
// the synthesized capability manifest into the host's plugins directory.
// The resolved name hides nothing: an unknown or malformed name reads as
// not-found, like Get.
func (s *Service) Build(ctx context.Context, name string) (BuildResult, error) {
	trimmed := strings.TrimSpace(name)
	if err := ValidateProjectName(trimmed); err != nil {
		return BuildResult{}, ErrProjectNotFound
	}
	if s.builder == nil {
		return BuildResult{}, ErrBuildUnavailable
	}
	if s.store == nil {
		return BuildResult{}, ErrProjectNotFound
	}
	project, err := s.store.Get(ctx, trimmed)
	if err != nil {
		return BuildResult{}, err
	}
	return s.builder.Build(ctx, project)
}

// GenerationBudget returns the total time budget for one generation as
// reported by the generation backend (the sum of its per-call windows), or
// 0 when the backend does not report one.
func (s *Service) GenerationBudget() time.Duration {
	provider, ok := s.generation.(interface{ GenerationBudget() time.Duration })
	if !ok {
		return 0
	}
	return provider.GenerationBudget()
}

// ReviseBudget returns the total time budget for one revision as
// reported by the generation backend (the sum of its per-call windows),
// or 0 when the backend does not report one.
func (s *Service) ReviseBudget() time.Duration {
	provider, ok := s.generation.(interface{ ReviseBudget() time.Duration })
	if !ok {
		return 0
	}
	return provider.ReviseBudget()
}

// List returns the installed-project projections.
func (s *Service) List(ctx context.Context) ([]InstalledProject, error) {
	if s.store == nil {
		return nil, ErrProjectNotFound
	}
	return s.store.List(ctx)
}

// Validate runs the validation gate without persisting.
func (s *Service) Validate(ctx context.Context, project Project) ValidationReport {
	return s.validator.Validate(ctx, project)
}

// Get returns one installed project by name.
func (s *Service) Get(ctx context.Context, name string) (Project, error) {
	if s.store == nil {
		return Project{}, ErrProjectNotFound
	}
	return s.store.Get(ctx, name)
}

// Built reports whether a built .wasm artifact for name is installed in
// the host's plugins directory: deleting the source project would cascade
// into it, so callers refuse that delete while a build lives. Stores
// without artifact knowledge report false.
func (s *Service) Built(ctx context.Context, name string) (bool, error) {
	if s.store == nil {
		return false, ErrProjectNotFound
	}
	provider, ok := s.store.(interface {
		Built(ctx context.Context, name string) (bool, error)
	})
	if !ok {
		return false, nil
	}
	return provider.Built(ctx, name)
}

// Delete removes an installed project.
func (s *Service) Delete(ctx context.Context, name string) error {
	if s.store == nil {
		return ErrProjectNotFound
	}
	return s.store.Delete(ctx, name)
}

// Zip builds the download archive for one installed project.
func (s *Service) Zip(ctx context.Context, name string) ([]byte, error) {
	if s.store == nil {
		return nil, ErrProjectNotFound
	}
	return s.store.Zip(ctx, name)
}

// NewService builds the orchestration service. A nil store disables
// persistence (generation still validates); a nil builder disables builds; a
// nil sources func generates from the distilled contract alone.
func NewService(
	generation PluginGenerationService,
	validator ProjectValidator,
	store ProjectStore,
	sources func(ctx context.Context) PluginSources,
) *Service {
	return NewServiceWithBuilder(generation, validator, store, nil, sources)
}

// NewServiceWithBuilder builds the orchestration service with a WASM build
// seam. It is the constructor the composition root uses; NewService is the
// builder-less specialization tests and minimal embeddings use.
func NewServiceWithBuilder(
	generation PluginGenerationService,
	validator ProjectValidator,
	store ProjectStore,
	builder Builder,
	sources func(ctx context.Context) PluginSources,
) *Service {
	if validator == nil {
		validator = NewValidator()
	}
	return &Service{
		generation: generation,
		validator:  validator,
		store:      store,
		builder:    builder,
		sources:    sources,
	}
}
