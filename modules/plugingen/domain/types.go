// Package plugingen is the AI plugin generator module's domain layer: the
// brief, project, and validation value types, the generation/store ports, and
// the envelope parser that validates the model's JSON output. Provider
// adapters (the OpenAI-compatible client) live in infrastructure; the
// filesystem store lives in store; neither is imported by the domain.
package plugingen

import (
	"time"
)

const (
	// maxBriefRunes caps the natural-language brief at 5,000 characters.
	maxBriefRunes = 5000
)

// PluginSources is the prompt grounding: the distilled SDK contract plus the
// hook payload example the generator derives from.
type PluginSources struct {
	Contract string
	Examples string
}

// NewPluginSources assembles the prompt grounding material.
func NewPluginSources(contract, examples string) PluginSources {
	return PluginSources{
		Contract: contract,
		Examples: examples,
	}
}

// Brief is the natural-language plugin request from the admin UI.
type Brief struct {
	Description  string
	Language     string
	Hooks        []string
	Capabilities []string
}

// NewBrief assembles a generation brief from its parts.
func NewBrief(
	description, language string,
	hooks []string,
	capabilities []string,
) Brief {
	return Brief{
		Description:  description,
		Language:     language,
		Hooks:        hooks,
		Capabilities: capabilities,
	}
}

// Project is a validated generated plugin project: an installable slug plus
// the relative-path → content file map the store persists. HTTPPatterns and
// DBPermissions carry the capability manifest's URL and database grants; the
// envelope parser fills them, and the build step synthesizes the TOML
// sidecar from them.
type Project struct {
	Name          string
	Language      string
	Hooks         []string
	Capabilities  []string
	HTTPPatterns  []string
	DBPermissions []string
	Files         map[string]string
	Rationale     string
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
	name, language string,
	hooks []string,
	capabilities []string,
	files map[string]string,
	rationale string,
) Project {
	return Project{
		Name:         name,
		Language:     language,
		Hooks:        hooks,
		Capabilities: capabilities,
		Files:        files,
		Rationale:    rationale,
	}
}

// InstalledProject is the manifest projection the list endpoint serves:
// identity, language, hooks, creation time, and provenance.
type InstalledProject struct {
	Name      string
	Language  string
	Hooks     []string
	CreatedAt time.Time
	Source    string
	// Revision is the installed revision number (1 for a fresh
	// install or a pre-revision manifest); RevisedAt is when that
	// revision was installed (zero for a fresh install).
	Revision  int
	RevisedAt time.Time
}

// NewInstalledProject assembles an installed-project projection.
func NewInstalledProject(
	name, language string,
	hooks []string,
	createdAt time.Time,
	source string,
) InstalledProject {
	return InstalledProject{
		Name:      name,
		Language:  language,
		Hooks:     hooks,
		CreatedAt: createdAt,
		Source:    source,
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
