// Package modgen is the AI module generator module's domain layer: the
// brief, project, and validation value types, the generation/store ports, the
// envelope parser, and the Go/module-contract validator. Provider adapters
// (the OpenAI-compatible client) live in infrastructure; the filesystem store
// lives in store; neither is imported by the domain.
package modgen

import (
	"errors"
	"time"
)

const (
	// MaxFeedbackItems caps one revision request's feedback list.
	MaxFeedbackItems = 20
	// MaxFeedbackItemRunes caps one feedback item at 500 characters.
	MaxFeedbackItemRunes = 500
	// maxBriefRunes caps the natural-language brief at 5,000 characters.
	maxBriefRunes = 5000
	// maxProjectNameRunes bounds the module name length (2–44 runes).
	// 44 keeps schema_migrations_<name> within the 63-byte portable
	// identifier limit the migration runner enforces.
	maxProjectNameRunes = 44
	// minProjectNameRunes is the minimum module name length.
	minProjectNameRunes = 2
	// maxFileBytes caps a single project file at 512 KiB.
	maxFileBytes = 512 << 10
	// maxTotalBytes caps a project at 4 MiB total (modules carry more source
	// and migrations than plugins).
	maxTotalBytes = 4 << 20
	// maxFileCount caps the number of files in one generated module.
	maxFileCount = 64
)

var (
	// ErrInvalidBrief reports an empty or over-long generation brief.
	ErrInvalidBrief = errors.New("invalid brief")
	// ErrInvalidProjectName reports a module name outside the slug grammar.
	ErrInvalidProjectName = errors.New("invalid module name")
	// ErrPathNotAllowed reports a project file path outside the allowlist.
	ErrPathNotAllowed = errors.New("path not allowed")
	// ErrSizeLimitExceeded reports a project file or total exceeding the caps.
	ErrSizeLimitExceeded = errors.New("size limit exceeded")
	// ErrGenerationFailed reports an AI generation or repair failure.
	ErrGenerationFailed = errors.New("generation failed")
	// ErrOutputBudgetExhausted reports a model that spent its whole output
	// budget on reasoning and returned no content, even after one retry
	// with a larger budget.
	ErrOutputBudgetExhausted = errors.New("output budget exhausted")
	// ErrGenerationTimeout reports a model call that exceeded its time
	// window (derived from its token budget) and was abandoned without a
	// retry.
	ErrGenerationTimeout = errors.New("generation timeout")
	// ErrProjectExists reports an install colliding with an existing project.
	ErrProjectExists = errors.New("project exists")
	// ErrProjectNotFound reports a lookup for a missing project.
	ErrProjectNotFound = errors.New("project not found")
	// ErrProjectNotGenerated reports a revision of a project dir with
	// no project.json manifest: only a generated (manifested) project
	// can be revised.
	ErrProjectNotGenerated = errors.New("project not generated")
	// ErrGenerationUnavailable reports generation without an AI key.
	ErrGenerationUnavailable = errors.New("generation unavailable")
	// ErrInvalidSurfaces reports an unknown surface declaration.
	ErrInvalidSurfaces = errors.New("invalid surfaces")
	// ErrApplyUnavailable reports an apply without an enabled applier: the
	// feature flag is off, no Go toolchain is on PATH, or the server does
	// not run from a source checkout.
	ErrApplyUnavailable = errors.New("apply unavailable")
	// ErrAlreadyApplied reports an apply for a module already present in
	// the checkout's modules tree.
	ErrAlreadyApplied = errors.New("already applied")
	// ErrTreeDirty reports an apply refused because a shared registry file
	// carries uncommitted operator changes, or a machine-owned path holds
	// hand-written files without the generated marker.
	ErrTreeDirty = errors.New("tree dirty")
	// ErrNotCheckout reports an apply outside a Lesstruct source checkout.
	ErrNotCheckout = errors.New("not a checkout")
	// ErrNotApplied reports an unapply for a module the checkout registry
	// does not hold. Only applied trees may be removed.
	ErrNotApplied = errors.New("not applied")
	// ErrConfirmationRequired reports a destructive call without its
	// explicit confirmation.
	ErrConfirmationRequired = errors.New("confirmation required")
	// ErrApplyFailed reports an apply whose writes or verification failed.
	ErrApplyFailed = errors.New("apply failed")
	// ErrInvalidFeedback reports an empty, oversized, or over-long
	// revision feedback list.
	ErrInvalidFeedback = errors.New("invalid feedback")
	// ErrRevisionNotFound reports a restore of a revision that was
	// pruned or never existed.
	ErrRevisionNotFound = errors.New("revision not found")
	// ErrReviseTooLarge reports previous files too large to revise
	// whole within the prompt budget.
	ErrReviseTooLarge = errors.New("previous files too large to revise")
	// ErrReviseSurfacesChanged reports a revision whose envelope changed
	// the declared surfaces from the previous revision: a revision keeps
	// its declared surfaces, so the change is refused before repair spend
	// when it is the only problem.
	ErrReviseSurfacesChanged = errors.New("revision changes declared surfaces")
)

// ModuleSources is the prompt grounding: the distilled kernel contract, the
// module grammar (file layout and style rules), one exemplar module's
// sources, and the host versions the generated go.mod must pin.
type ModuleSources struct {
	Contract      string
	Grammar       string
	Examples      string
	KernelVersion string
}

// NewModuleSources assembles the prompt grounding material.
func NewModuleSources(
	contract, grammar, examples, kernelVersion string,
) ModuleSources {
	return ModuleSources{
		Contract:      contract,
		Grammar:       grammar,
		Examples:      examples,
		KernelVersion: kernelVersion,
	}
}

// Brief is the natural-language module request from the admin UI. Surfaces
// selects the kernel capability interfaces the module should implement; an
// empty list lets the model infer them from the description.
type Brief struct {
	Description string
	Surfaces    []string
}

// NewBrief assembles a generation brief from its parts.
func NewBrief(description string, surfaces []string) Brief {
	return Brief{
		Description: description,
		Surfaces:    surfaces,
	}
}

// Project is a validated generated module project: an installable name, the
// kernel surfaces it implements, the relative-path → content file map the
// store persists, and the model's design rationale.
type Project struct {
	Name      string
	Surfaces  []string
	Files     map[string]string
	Rationale string
	// Revision is the installed revision number (1 for a fresh
	// install); RevisedAt is when that revision was installed.
	Revision  int
	RevisedAt time.Time
	// ManifestMissing marks a project dir the store read with no
	// project.json manifest (a hand-placed tree). A revision must
	// refuse it rather than invent a manifest for it; the zero value
	// (a generated project, or one a store built in memory) reads as
	// manifested.
	ManifestMissing bool
}

// NewProject assembles a project from its validated parts.
func NewProject(
	name string,
	surfaces []string,
	files map[string]string,
	rationale string,
) Project {
	return Project{
		Name:      name,
		Surfaces:  surfaces,
		Files:     files,
		Rationale: rationale,
	}
}

// InstalledProject is the manifest projection the list endpoint serves:
// identity, declared surfaces, file count, creation time, provenance, and
// whether the project is applied to the checkout's modules tree.
type InstalledProject struct {
	Name      string
	Surfaces  []string
	FileCount int
	CreatedAt time.Time
	Source    string
	Applied   bool
	// Revision is the installed revision number (1 for a fresh
	// install or a pre-revision manifest); RevisedAt is when that
	// revision was installed (zero for a fresh install).
	Revision  int
	RevisedAt time.Time
}

// NewInstalledProject assembles an installed-project projection.
func NewInstalledProject(
	name string,
	surfaces []string,
	fileCount int,
	createdAt time.Time,
	source string,
	applied bool,
) InstalledProject {
	return InstalledProject{
		Name:      name,
		Surfaces:  surfaces,
		FileCount: fileCount,
		CreatedAt: createdAt,
		Source:    source,
		Applied:   applied,
	}
}

// Revision is one kept version of an installed project: its number, when
// it became current, and the feedback that produced it (empty for the
// original install).
type Revision struct {
	Number    int
	RevisedAt time.Time
	Feedback  []string
}

// NewRevision assembles a revision record.
func NewRevision(number int, revisedAt time.Time, feedback []string) Revision {
	return Revision{
		Number:    number,
		RevisedAt: revisedAt,
		Feedback:  feedback,
	}
}

// ProjectManifest is the on-disk project.json metadata: identity, declared
// surfaces, the kernel version the generated go.mod pins, and provenance.
type ProjectManifest struct {
	Name          string    `json:"name"`
	Surfaces      []string  `json:"surfaces"`
	KernelVersion string    `json:"kernelVersion"`
	Generator     string    `json:"generator"`
	CreatedAt     time.Time `json:"createdAt"`
	Source        string    `json:"source"`
	// Revision, RevisedAt, and Feedback describe the installed
	// revision. Older manifests omit them and read as revision 1.
	Revision  int       `json:"revision,omitempty"`
	RevisedAt time.Time `json:"revisedAt"`
	Feedback  []string  `json:"feedback,omitempty"`
}

// EffectiveRevision returns the manifest's revision number, reading a
// missing or non-positive value as the original install (1).
func (m ProjectManifest) EffectiveRevision() int {
	if m.Revision < 1 {
		return 1
	}
	return m.Revision
}

// NewProjectManifest assembles a manifest for an installed project.
func NewProjectManifest(
	name string,
	surfaces []string,
	kernelVersion, generator string,
	createdAt time.Time,
	source string,
) ProjectManifest {
	return ProjectManifest{
		Name:          name,
		Surfaces:      surfaces,
		KernelVersion: kernelVersion,
		Generator:     generator,
		CreatedAt:     createdAt,
		Source:        source,
	}
}

// ApplyStep is one verification outcome of an apply: the step name, whether
// it passed (or was skipped), and the failure-signaling output tail.
type ApplyStep struct {
	Name    string
	Passed  bool
	Skipped bool
	Output  string
}

// NewApplyStep assembles an apply verification step outcome.
func NewApplyStep(name string, passed, skipped bool, output string) ApplyStep {
	return ApplyStep{
		Name:    name,
		Passed:  passed,
		Skipped: skipped,
		Output:  output,
	}
}

// ApplyResult is the outcome of applying a staged project to a source
// checkout: whether the tree was written, whether verification passed, the
// per-step outcomes, and every module the custom edition now carries.
type ApplyResult struct {
	Applied         bool
	Verified        bool
	Steps           []ApplyStep
	AppliedModules  []string
	RequiresRestart bool
}

// NewApplyResult assembles an apply result.
func NewApplyResult(
	applied, verified bool,
	steps []ApplyStep,
	appliedModules []string,
	requiresRestart bool,
) ApplyResult {
	return ApplyResult{
		Applied:         applied,
		Verified:        verified,
		Steps:           steps,
		AppliedModules:  appliedModules,
		RequiresRestart: requiresRestart,
	}
}

// UnapplyResult is the outcome of removing an applied module from a source
// checkout: whether anything was removed, whether the post-removal build
// passed, the per-step outcomes, the remaining edition modules, and whether
// the module tree itself was deleted (false when it was already gone).
type UnapplyResult struct {
	Removed          bool
	Verified         bool
	Steps            []ApplyStep
	AppliedModules   []string
	ModuleDirRemoved bool
}

// NewUnapplyResult assembles an unapply result.
func NewUnapplyResult(
	removed, verified bool,
	steps []ApplyStep,
	appliedModules []string,
	moduleDirRemoved bool,
) UnapplyResult {
	return UnapplyResult{
		Removed:          removed,
		Verified:         verified,
		Steps:            steps,
		AppliedModules:   appliedModules,
		ModuleDirRemoved: moduleDirRemoved,
	}
}
