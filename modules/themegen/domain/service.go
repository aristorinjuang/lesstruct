package themegen

import (
	"context"
	"crypto/rand"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aristorinjuang/lesstruct/kernel/jobs"
)

const (
	// maxRepairAttempts caps how many times a failing theme is sent back to
	// the model with its validation findings before generation gives up.
	maxRepairAttempts = 2
	// maxReviseFileRunes caps one previous file echoed into a revise
	// prompt, mirroring the infrastructure prompt builder: a cut file
	// would be revised from a copy the model cannot see whole.
	maxReviseFileRunes = 16000
	// maxRevisePromptRunes caps the previous files echoed into a revise
	// prompt in total, mirroring the module generator's budget: past
	// it the prompt would outgrow the model window and fail at the
	// provider instead of here.
	maxRevisePromptRunes = 200000
	// revisePromptOverheadRunes reserves the prompt builder's header
	// (instruction, theme name) on top of the echoed files and
	// feedback, so a files-only total under the budget cannot still
	// push the prompt past it.
	revisePromptOverheadRunes = 1000
	// sourceGenerated is the provenance value the store stamps on
	// AI-generated themes (its exported SourceGenerated), restated
	// here because the store imports this package, not vice versa.
	sourceGenerated = "generated"
)

var (
	briefWordPattern = regexp.MustCompile(`[a-z0-9]+`)
)

// slugifyBrief derives a theme slug from the brief keywords plus a random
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
		base = "theme"
	}
	var suffix [3]byte
	_, _ = rand.Read(suffix[:])
	extra := fmt.Sprintf("%02x%02x%02x", suffix[0], suffix[1], suffix[2])
	candidate := strings.Trim(base+"-"+extra, "-")
	if len(candidate) > maxThemeNameRunes {
		candidate = candidate[:maxThemeNameRunes]
	}
	if err := ValidateThemeName(candidate); err != nil {
		return "theme-" + extra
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
// from the owner's feedback. Template overrides ride along when the
// installed theme ships templates, so the revision keeps its contract.
func reviseBrief(previous Theme, feedback []string) Brief {
	description := strings.TrimSpace(previous.Rationale)
	if description == "" {
		description = "Revise " + previous.Name + ": " + strings.Join(feedback, "; ")
	}
	brief := NewBrief(description, "", false)
	brief.Name = previous.Name
	for path := range previous.Files {
		if strings.HasPrefix(path, "templates/") {
			brief.TemplateOverrides = true
			break
		}
	}
	return brief
}

// validateReviseFiles refuses a revision whose previous files the
// prompt builder would truncate: the model would revise a cut copy and
// either install the cut (forgiving content) or fail validation after
// paid repairs (forgiving content that is not). Failing here costs no
// model call.
func validateReviseFiles(files map[string]string, feedback []string) error {
	total := revisePromptOverheadRunes
	for _, item := range feedback {
		total += utf8.RuneCountInString(item) + 2
	}
	for path, content := range files {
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

// Service orchestrates theme generation: brief validation, AI generation,
// validation gate with a bounded repair loop, and auto-install as inactive.
type Service struct {
	generation ThemeGenerationService
	validator  ThemeValidator
	store      ThemeStore
	sources    func(ctx context.Context, edition Edition) ThemeSources
	edition    Edition
}

func (s *Service) themeSources(ctx context.Context, edition Edition) ThemeSources {
	if s.sources == nil {
		return ThemeSources{}
	}
	return s.sources(ctx, edition)
}

// validateGenerated runs the composed validator plus the generated-content
// scan. It is generation-only: manual operator themes are trusted and pass
// through boot, reload, and activation with structural validation alone.
// When the validator already includes the scan (NewStrictValidator), the
// scan is skipped so files are tokenized once per attempt.
func (s *Service) validateGenerated(ctx context.Context, theme Theme) ValidationReport {
	if _, ok := s.validator.(strictValidator); ok {
		return s.validator.Validate(ctx, theme)
	}
	report := s.validator.Validate(ctx, theme)
	return mergeScanFindings(report, ScanGeneratedThemeFiles(theme.Files))
}

// Generate validates the brief, asks the model, validates the result, and
// installs it as inactive. A failing result is sent back to the model up to
// maxRepairAttempts times with its findings; a still-failing theme is
// refused. The final report is returned alongside the theme even on success
// so the UI can surface warnings.
func (s *Service) Generate(
	ctx context.Context,
	brief Brief,
	edition Edition,
) (Theme, ValidationReport, error) {
	if err := ValidateBrief(brief); err != nil {
		return Theme{}, ValidationReport{}, err
	}
	if s.generation == nil {
		return Theme{}, ValidationReport{}, ErrGenerationUnavailable
	}
	sources := s.themeSources(ctx, edition)
	jobs.Report(ctx, jobs.StageDrafting, 0)
	theme, err := s.generation.GenerateTheme(ctx, brief, edition, sources)
	if err != nil {
		return Theme{}, ValidationReport{}, err
	}
	if theme.Edition == "" {
		theme.Edition = edition
	}
	if brief.Name != "" {
		theme.Name = brief.Name
	} else if err := ValidateThemeName(theme.Name); err != nil {
		theme.Name = slugifyBrief(brief.Description)
	}
	jobs.Report(ctx, jobs.StageValidating, 0)
	report := s.validateGenerated(ctx, theme)
	attempts := 0
	for !report.Valid && attempts < maxRepairAttempts {
		jobs.Report(ctx, jobs.StageRepairing, attempts+1)
		repaired, err := s.generation.RepairTheme(ctx, brief, sources, theme, errorProblems(report))
		if err != nil {
			return Theme{}, report, err
		}
		if repaired.Edition == "" {
			repaired.Edition = theme.Edition
		}
		if brief.Name != "" {
			repaired.Name = brief.Name
		} else if err := ValidateThemeName(repaired.Name); err != nil {
			repaired.Name = theme.Name
		}
		theme = repaired
		attempts++
		jobs.Report(ctx, jobs.StageValidating, attempts)
		report = s.validateGenerated(ctx, theme)
	}
	if !report.Valid {
		return Theme{}, report, fmt.Errorf("%w: theme failed validation after %d repair attempts", ErrGenerationFailed, maxRepairAttempts)
	}
	if s.store != nil {
		jobs.Report(ctx, jobs.StageInstalling, attempts)
		if err := s.store.Install(ctx, theme); err != nil {
			return Theme{}, report, err
		}
	}
	return theme, report, nil
}

// Revise loads an installed theme, asks the model to apply the owner's
// feedback while keeping everything else, runs the same validation gate
// and bounded repair loop as Generate (the repair problems carry the
// owner's feedback alongside the findings), and installs the result as a
// new revision. The returned report is the final validation outcome.
func (s *Service) Revise(
	ctx context.Context,
	name string,
	feedback []string,
	edition Edition,
) (Theme, ValidationReport, Revision, error) {
	feedback, err := ValidateFeedback(feedback)
	if err != nil {
		return Theme{}, ValidationReport{}, Revision{}, err
	}
	if s.store == nil {
		return Theme{}, ValidationReport{}, Revision{}, ErrThemeNotFound
	}
	previous, err := s.store.Get(ctx, name)
	if err != nil {
		return Theme{}, ValidationReport{}, Revision{}, err
	}
	if s.generation == nil {
		return Theme{}, ValidationReport{}, Revision{}, ErrGenerationUnavailable
	}
	installed, err := s.store.List(ctx)
	if err != nil {
		return Theme{}, ValidationReport{}, Revision{}, err
	}
	for _, theme := range installed {
		if theme.Name != name {
			continue
		}
		if theme.Active {
			return Theme{}, ValidationReport{}, Revision{}, ErrThemeActive
		}
		// Only generated themes are revised: a manual or uploaded theme
		// can carry binary assets and trusted inline scripts the model
		// round trip (and the generated-content scan) cannot preserve.
		// An empty source is a pre-provenance manifest, which the store
		// reads as generated.
		if theme.Source != "" && theme.Source != sourceGenerated {
			return Theme{}, ValidationReport{}, Revision{}, fmt.Errorf("%w: only generated themes can be revised", ErrThemeNotGenerated)
		}
	}
	if err := validateReviseFiles(previous.Files, feedback); err != nil {
		return Theme{}, ValidationReport{}, Revision{}, err
	}
	if previous.Edition == "" {
		previous.Edition = edition
	}
	sources := s.themeSources(ctx, previous.Edition)
	brief := reviseBrief(previous, feedback)
	jobs.Report(ctx, jobs.StageDrafting, 0)
	theme, err := s.generation.ReviseTheme(ctx, brief, sources, previous, feedback)
	if err != nil {
		return Theme{}, ValidationReport{}, Revision{}, err
	}
	theme.Name = previous.Name
	if theme.Edition == "" {
		theme.Edition = previous.Edition
	}
	jobs.Report(ctx, jobs.StageValidating, 0)
	report := s.validateGenerated(ctx, theme)
	attempts := 0
	for !report.Valid && attempts < maxRepairAttempts {
		jobs.Report(ctx, jobs.StageRepairing, attempts+1)
		problems := append(errorProblems(report), feedback...)
		repaired, err := s.generation.RepairTheme(ctx, brief, sources, theme, problems)
		if err != nil {
			return Theme{}, report, Revision{}, err
		}
		repaired.Name = previous.Name
		if repaired.Edition == "" {
			repaired.Edition = theme.Edition
		}
		theme = repaired
		attempts++
		jobs.Report(ctx, jobs.StageValidating, attempts)
		report = s.validateGenerated(ctx, theme)
	}
	if !report.Valid {
		return Theme{}, report, Revision{}, fmt.Errorf("%w: theme failed validation after %d repair attempts", ErrGenerationFailed, maxRepairAttempts)
	}
	jobs.Report(ctx, jobs.StageInstalling, attempts)
	revision, err := s.store.Revise(ctx, theme, feedback)
	if err != nil {
		return Theme{}, report, Revision{}, err
	}
	theme.Revision = revision.Number
	theme.RevisedAt = revision.RevisedAt
	return theme, report, revision, nil
}

// Revisions returns the kept earlier revisions of one installed theme,
// oldest first.
func (s *Service) Revisions(ctx context.Context, name string) ([]Revision, error) {
	if s.store == nil {
		return nil, ErrThemeNotFound
	}
	return s.store.Revisions(ctx, name)
}

// RestoreRevision brings a kept earlier revision back as the installed
// theme (as a new revision, so the displaced current one stays
// restorable) and returns the new revision record.
func (s *Service) RestoreRevision(ctx context.Context, name string, number int) (Revision, error) {
	if s.store == nil {
		return Revision{}, ErrThemeNotFound
	}
	return s.store.RestoreRevision(ctx, name, number)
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

// List returns the installed-theme projections.
func (s *Service) List(ctx context.Context) ([]InstalledTheme, error) {
	if s.store == nil {
		return nil, ErrThemeNotFound
	}
	return s.store.List(ctx)
}

// Validate runs the validation gate without persisting.
func (s *Service) Validate(ctx context.Context, theme Theme) ValidationReport {
	return s.validator.Validate(ctx, theme)
}

// Get returns one installed theme by name.
func (s *Service) Get(ctx context.Context, name string) (Theme, error) {
	if s.store == nil {
		return Theme{}, ErrThemeNotFound
	}
	return s.store.Get(ctx, name)
}

// Delete removes an installed theme.
func (s *Service) Delete(ctx context.Context, name string) error {
	if s.store == nil {
		return ErrThemeNotFound
	}
	return s.store.Delete(ctx, name)
}

// Zip builds the download archive for one installed theme.
func (s *Service) Zip(ctx context.Context, name string) ([]byte, error) {
	if s.store == nil {
		return nil, ErrThemeNotFound
	}
	return s.store.Zip(ctx, name)
}

// NewService builds the orchestration service. A nil store disables
// persistence (generation still validates); a nil sources func generates
// from the distilled contract alone.
func NewService(
	generation ThemeGenerationService,
	validator ThemeValidator,
	store ThemeStore,
	sources func(ctx context.Context, edition Edition) ThemeSources,
	edition Edition,
) *Service {
	if validator == nil {
		validator = NewValidator()
	}
	return &Service{
		generation: generation,
		validator:  validator,
		store:      store,
		sources:    sources,
		edition:    edition,
	}
}
