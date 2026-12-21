// Package store persists generated plugin projects on disk: one directory per
// project under plugins/src, a project.json metadata file, the synthesized
// capability manifest sidecar, and stdlib zip archives for download and
// manual installs.
package store

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	plugingendomain "github.com/aristorinjuang/lesstruct/modules/plugingen/domain"
)

const (
	// manifestFilename is the on-disk metadata file per installed project.
	manifestFilename = "project.json"
	// sourceGenerated marks AI-generated projects.
	sourceGenerated = "generated"
	// generatorName is the project.json generator tag.
	generatorName = "plugingen@0.1.0"
	// revisionsDirName is the store-root directory holding kept earlier
	// revisions, one subdirectory per project and revision number.
	revisionsDirName = ".revisions"
	// maxRevisions caps the kept earlier revisions per project; older
	// snapshots are pruned on every revise and restore.
	maxRevisions = 10
)

// capabilitySidecarName is the synthesized host capability manifest shipped
// inside every project directory: a manual install copies it next to the
// .wasm so the loader can provide the host functions the plugin imports.
func capabilitySidecarName(name string) string {
	return name + ".manifest"
}

// readManifestDir reads and unmarshals the project.json inside dir.
func readManifestDir(dir string) (plugingendomain.ProjectManifest, bool) {
	data, err := os.ReadFile(filepath.Join(dir, manifestFilename))
	if err != nil {
		return plugingendomain.ProjectManifest{}, false
	}
	var manifest plugingendomain.ProjectManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return plugingendomain.ProjectManifest{}, false
	}
	return manifest, true
}

// writeProjectFilesTo writes files under dir with zip-slip protection,
// mirroring Install's checks. Failures leave cleanup to the caller.
func writeProjectFilesTo(dir string, files map[string]string) error {
	for name, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if !strings.HasPrefix(full, dir+string(os.PathSeparator)) {
			return plugingendomain.ErrPathNotAllowed
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return fmt.Errorf("failed to create project subdir: %w", err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			return fmt.Errorf("failed to write project file: %w", err)
		}
	}
	return nil
}

// copyProjectDir copies one project tree from src to dst (which must not
// exist yet). Only regular files travel; snapshots are store-written.
func copyProjectDir(src, dst string) error {
	return filepath.WalkDir(src, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

// snapshotNumbers returns the sorted revision numbers kept for name
// under the given revisions root (empty when none are kept).
func snapshotNumbers(revisionsRoot, name string) ([]int, error) {
	entries, err := os.ReadDir(filepath.Join(revisionsRoot, name))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to list revisions: %w", err)
	}
	numbers := make([]int, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		number, err := strconv.Atoi(entry.Name())
		if err != nil || number < 1 {
			continue
		}
		numbers = append(numbers, number)
	}
	slices.Sort(numbers)
	return numbers, nil
}

// Store is the filesystem ProjectStore: root holds one directory per
// project under plugins/src, and artifactsDir is the host's plugins/
// directory receiving the built .wasm plus the synthesized manifest.
type Store struct {
	root         string
	artifactsDir string
	mu           sync.Mutex
}

func (s *Store) projectDir(name string) string {
	return filepath.Join(s.root, name)
}

func (s *Store) manifestPath(name string) string {
	return filepath.Join(s.projectDir(name), manifestFilename)
}

func (s *Store) readManifest(name string) (plugingendomain.ProjectManifest, bool) {
	data, err := os.ReadFile(s.manifestPath(name))
	if err != nil {
		return plugingendomain.ProjectManifest{}, false
	}
	var manifest plugingendomain.ProjectManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return plugingendomain.ProjectManifest{}, false
	}
	return manifest, true
}

func (s *Store) revisionsRoot() string {
	return filepath.Join(s.root, revisionsDirName)
}

func (s *Store) projectRevisionsDir(name string) string {
	return filepath.Join(s.revisionsRoot(), name)
}

// pruneRevisions deletes the oldest kept snapshots of name beyond
// maxRevisions. Failures are best-effort: a leftover snapshot costs disk,
// not correctness.
func (s *Store) pruneRevisions(name string) {
	numbers, err := snapshotNumbers(s.revisionsRoot(), name)
	if err != nil {
		return
	}
	for len(numbers) > maxRevisions {
		_ = os.RemoveAll(filepath.Join(s.projectRevisionsDir(name), strconv.Itoa(numbers[0])))
		numbers = numbers[1:]
	}
}

// get reads one installed project back into a Project value. The caller
// holds s.mu so a concurrent revision swap cannot strand the read
// between its directory renames.
func (s *Store) get(name string) (plugingendomain.Project, error) {
	if err := plugingendomain.ValidateProjectName(name); err != nil {
		return plugingendomain.Project{}, plugingendomain.ErrProjectNotFound
	}
	dir := s.projectDir(name)
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return plugingendomain.Project{}, plugingendomain.ErrProjectNotFound
	}
	language := "go"
	var hooks []string
	var capabilities []string
	var httpPatterns []string
	var dbPermissions []string
	revision := 1
	var revisedAt time.Time
	manifestMissing := true
	if manifest, ok := s.readManifest(name); ok {
		manifestMissing = false
		language = manifest.Language
		hooks = manifest.Hooks
		capabilities = manifest.Capabilities
		httpPatterns = manifest.HTTPPatterns
		dbPermissions = manifest.DBPermissions
		revision = manifest.EffectiveRevision()
		revisedAt = manifest.RevisedAt
	}
	files := make(map[string]string)
	err = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if rel == manifestFilename {
			return nil
		}
		// The capability sidecar travels with the project but is not a
		// build input: the builder synthesizes it fresh from metadata.
		if rel == capabilitySidecarName(name) {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[rel] = string(data)
		return nil
	})
	if err != nil {
		return plugingendomain.Project{}, fmt.Errorf("failed to read project: %w", err)
	}
	if len(files) == 0 {
		return plugingendomain.Project{}, plugingendomain.ErrProjectNotFound
	}
	project := plugingendomain.NewProject(name, language, hooks, capabilities, files, "")
	project.HTTPPatterns = httpPatterns
	project.DBPermissions = dbPermissions
	project.Revision = revision
	project.RevisedAt = revisedAt
	project.ManifestMissing = manifestMissing
	return project, nil
}

// Install persists a validated project. It validates the name and files again
// (defense in depth), claims the project directory exclusively — a
// concurrent generation resolving the same name gets ErrProjectExists
// instead of interleaving files — enforces zip-slip protection via the
// allowlist, and writes project.json last.
func (s *Store) Install(_ context.Context, project plugingendomain.Project) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := plugingendomain.ValidateProjectName(project.Name); err != nil {
		return err
	}
	if err := plugingendomain.ValidateProjectFiles(project.Files); err != nil {
		return err
	}
	dir := s.projectDir(project.Name)
	if err := os.MkdirAll(s.root, 0o755); err != nil {
		return fmt.Errorf("failed to create project root: %w", err)
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		if os.IsExist(err) {
			return plugingendomain.ErrProjectExists
		}
		return fmt.Errorf("failed to create project dir: %w", err)
	}
	for path, content := range project.Files {
		full := filepath.Join(dir, filepath.FromSlash(path))
		if !strings.HasPrefix(full, dir+string(os.PathSeparator)) {
			_ = os.RemoveAll(dir)
			return plugingendomain.ErrPathNotAllowed
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			_ = os.RemoveAll(dir)
			return fmt.Errorf("failed to create project subdir: %w", err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			_ = os.RemoveAll(dir)
			return fmt.Errorf("failed to write project file: %w", err)
		}
	}
	manifest := plugingendomain.NewProjectManifest(project.Name, project.Language, project.Hooks, project.Capabilities, project.HTTPPatterns, project.DBPermissions, generatorName, time.Now().UTC(), sourceGenerated)
	manifest.Revision = 1
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		_ = os.RemoveAll(dir)
		return fmt.Errorf("failed to marshal project manifest: %w", err)
	}
	if err := os.WriteFile(s.manifestPath(project.Name), data, 0o644); err != nil {
		_ = os.RemoveAll(dir)
		return fmt.Errorf("failed to write project manifest: %w", err)
	}
	// Ship the synthesized capability manifest as a sidecar: a manual
	// install (unzip, build, copy) needs this exact file next to the
	// .wasm, or the loader provides no host functions.
	sidecar, err := plugingendomain.SynthesizeManifest(project)
	if err != nil {
		_ = os.RemoveAll(dir)
		return fmt.Errorf("failed to synthesize capability manifest: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, capabilitySidecarName(project.Name)), []byte(sidecar), 0o644); err != nil {
		_ = os.RemoveAll(dir)
		return fmt.Errorf("failed to write capability manifest: %w", err)
	}
	return nil
}

// List returns every installed project.
func (s *Store) List(_ context.Context) ([]plugingendomain.InstalledProject, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.root)
	if err != nil {
		if os.IsNotExist(err) {
			return []plugingendomain.InstalledProject{}, nil
		}
		return nil, fmt.Errorf("failed to list projects: %w", err)
	}
	result := make([]plugingendomain.InstalledProject, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if err := plugingendomain.ValidateProjectName(name); err != nil {
			continue
		}
		createdAt := time.Time{}
		if info, statErr := entry.Info(); statErr == nil {
			createdAt = info.ModTime()
		}
		language := "go"
		var hooks []string
		source := sourceGenerated
		revision := 1
		var revisedAt time.Time
		if manifest, ok := s.readManifest(name); ok {
			language = manifest.Language
			hooks = manifest.Hooks
			source = manifest.Source
			revision = manifest.EffectiveRevision()
			revisedAt = manifest.RevisedAt
			if !manifest.CreatedAt.IsZero() {
				createdAt = manifest.CreatedAt
			}
		}
		installed := plugingendomain.NewInstalledProject(name, language, hooks, createdAt, source)
		installed.Revision = revision
		installed.RevisedAt = revisedAt
		result = append(result, installed)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Name < result[j].Name
	})
	return result, nil
}

// Get reads one installed project back into a Project value.
func (s *Store) Get(_ context.Context, name string) (plugingendomain.Project, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.get(name)
}

// Built reports whether a built .wasm artifact for name exists in the
// host's plugins directory (the artifact Delete would cascade into).
func (s *Store) Built(_ context.Context, name string) (bool, error) {
	if err := plugingendomain.ValidateProjectName(name); err != nil {
		return false, plugingendomain.ErrProjectNotFound
	}
	if s.artifactsDir == "" || s.artifactsDir == s.root {
		return false, nil
	}
	info, err := os.Stat(filepath.Join(s.artifactsDir, name+".wasm"))
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("failed to stat installed artifact %s: %w", name+".wasm", err)
	}
	return !info.IsDir(), nil
}

// Delete removes an installed project and, when the store knows the host's
// plugins directory, the compiled artifacts a previous build installed:
// without the cascade the .wasm would keep executing with its capabilities
// after its source is gone.
func (s *Store) Delete(_ context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := plugingendomain.ValidateProjectName(name); err != nil {
		return plugingendomain.ErrProjectNotFound
	}
	dir := s.projectDir(name)
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return plugingendomain.ErrProjectNotFound
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("failed to delete project: %w", err)
	}
	_ = os.RemoveAll(s.projectRevisionsDir(name))
	for _, artifact := range []string{name + ".wasm", name + ".manifest"} {
		if s.artifactsDir == "" || s.artifactsDir == s.root {
			continue
		}
		if err := os.Remove(filepath.Join(s.artifactsDir, artifact)); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("failed to delete installed artifact %s: %w", artifact, err)
		}
	}
	return nil
}

// Revise installs project as the next revision of an installed project:
// the new files are written to a temporary directory beside the target,
// the current directory moves to .revisions/<name>/<current>/, and the
// new tree swaps in with a directory rename (the atomic step). The last
// maxRevisions snapshots are kept.
func (s *Store) Revise(_ context.Context, project plugingendomain.Project, feedback []string) (plugingendomain.Revision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := plugingendomain.ValidateProjectName(project.Name); err != nil {
		return plugingendomain.Revision{}, err
	}
	if err := plugingendomain.ValidateProjectFiles(project.Files); err != nil {
		return plugingendomain.Revision{}, err
	}
	dir := s.projectDir(project.Name)
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return plugingendomain.Revision{}, plugingendomain.ErrProjectNotFound
	}
	oldManifest, hasManifest := s.readManifest(project.Name)
	current := 1
	createdAt := time.Now().UTC()
	language := project.Language
	source := sourceGenerated
	if hasManifest {
		current = oldManifest.EffectiveRevision()
		if !oldManifest.CreatedAt.IsZero() {
			createdAt = oldManifest.CreatedAt
		}
		if language == "" {
			language = oldManifest.Language
		}
		if oldManifest.Source != "" {
			source = oldManifest.Source
		}
	}
	if language == "" {
		language = "go"
	}
	next := current + 1
	now := time.Now().UTC()
	tmp, err := os.MkdirTemp(s.root, ".revise-*")
	if err != nil {
		return plugingendomain.Revision{}, fmt.Errorf("failed to create revision staging dir: %w", err)
	}
	staged := true
	defer func() {
		if staged {
			_ = os.RemoveAll(tmp)
		}
	}()
	// MkdirTemp makes 0700; the installed dir must stay readable like
	// Install's 0755 (e.g. by a static proxy running as another user).
	if err := os.Chmod(tmp, 0o755); err != nil {
		return plugingendomain.Revision{}, fmt.Errorf("failed to chmod revision staging dir: %w", err)
	}
	if err := writeProjectFilesTo(tmp, project.Files); err != nil {
		return plugingendomain.Revision{}, err
	}
	manifestProject := project
	manifestProject.Language = language
	manifest := plugingendomain.NewProjectManifest(
		project.Name,
		language,
		project.Hooks,
		project.Capabilities,
		project.HTTPPatterns,
		project.DBPermissions,
		generatorName,
		createdAt,
		source,
	)
	manifest.Revision = next
	manifest.RevisedAt = now
	manifest.Feedback = slices.Clone(feedback)
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return plugingendomain.Revision{}, fmt.Errorf("failed to marshal project manifest: %w", err)
	}
	if err := os.WriteFile(filepath.Join(tmp, manifestFilename), data, 0o644); err != nil {
		return plugingendomain.Revision{}, fmt.Errorf("failed to write project manifest: %w", err)
	}
	sidecar, err := plugingendomain.SynthesizeManifest(manifestProject)
	if err != nil {
		return plugingendomain.Revision{}, fmt.Errorf("failed to synthesize capability manifest: %w", err)
	}
	if err := os.WriteFile(filepath.Join(tmp, capabilitySidecarName(project.Name)), []byte(sidecar), 0o644); err != nil {
		return plugingendomain.Revision{}, fmt.Errorf("failed to write capability manifest: %w", err)
	}
	if err := os.MkdirAll(s.projectRevisionsDir(project.Name), 0o755); err != nil {
		return plugingendomain.Revision{}, fmt.Errorf("failed to create revisions dir: %w", err)
	}
	snapshot := filepath.Join(s.projectRevisionsDir(project.Name), strconv.Itoa(current))
	if err := os.RemoveAll(snapshot); err != nil {
		return plugingendomain.Revision{}, fmt.Errorf("failed to clear revision snapshot: %w", err)
	}
	if err := os.Rename(dir, snapshot); err != nil {
		return plugingendomain.Revision{}, fmt.Errorf("failed to snapshot current project revision: %w", err)
	}
	if err := os.Rename(tmp, dir); err != nil {
		if rollbackErr := os.Rename(snapshot, dir); rollbackErr != nil {
			return plugingendomain.Revision{}, fmt.Errorf("failed to install revised project: %w; rollback failed: %w (previous revision preserved at %s)", err, rollbackErr, snapshot)
		}
		return plugingendomain.Revision{}, fmt.Errorf("failed to install revised project: %w", err)
	}
	staged = false
	s.pruneRevisions(project.Name)
	return plugingendomain.NewRevision(next, now, slices.Clone(feedback)), nil
}

// Revisions returns the kept earlier revisions of one project, oldest
// first. The currently installed revision is not listed: it needs no
// restore.
func (s *Store) Revisions(_ context.Context, name string) ([]plugingendomain.Revision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := plugingendomain.ValidateProjectName(name); err != nil {
		return nil, plugingendomain.ErrProjectNotFound
	}
	if info, err := os.Stat(s.projectDir(name)); err != nil || !info.IsDir() {
		return nil, plugingendomain.ErrProjectNotFound
	}
	numbers, err := snapshotNumbers(s.revisionsRoot(), name)
	if err != nil {
		return nil, err
	}
	revisions := make([]plugingendomain.Revision, 0, len(numbers))
	for _, number := range numbers {
		revision := plugingendomain.NewRevision(number, time.Time{}, nil)
		if manifest, ok := readManifestDir(filepath.Join(s.projectRevisionsDir(name), strconv.Itoa(number))); ok {
			revision.RevisedAt = manifest.RevisedAt
			if revision.RevisedAt.IsZero() {
				revision.RevisedAt = manifest.CreatedAt
			}
			revision.Feedback = slices.Clone(manifest.Feedback)
		}
		revisions = append(revisions, revision)
	}
	return revisions, nil
}

// RestoreRevision brings a kept snapshot back as a new revision: the
// current tree is snapshotted under its own number and the restored
// files install as revision current+1, so the displaced revision stays
// restorable in turn.
func (s *Store) RestoreRevision(_ context.Context, name string, number int) (plugingendomain.Revision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := plugingendomain.ValidateProjectName(name); err != nil || number < 1 {
		return plugingendomain.Revision{}, plugingendomain.ErrRevisionNotFound
	}
	dir := s.projectDir(name)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return plugingendomain.Revision{}, plugingendomain.ErrProjectNotFound
	}
	snapshot := filepath.Join(s.projectRevisionsDir(name), strconv.Itoa(number))
	if info, err := os.Stat(snapshot); err != nil || !info.IsDir() {
		return plugingendomain.Revision{}, plugingendomain.ErrRevisionNotFound
	}
	oldManifest, hasManifest := s.readManifest(name)
	current := 1
	if hasManifest {
		current = oldManifest.EffectiveRevision()
	}
	next := current + 1
	now := time.Now().UTC()
	tmp, err := os.MkdirTemp(s.root, ".restore-*")
	if err != nil {
		return plugingendomain.Revision{}, fmt.Errorf("failed to create restore staging dir: %w", err)
	}
	staged := true
	defer func() {
		if staged {
			_ = os.RemoveAll(tmp)
		}
	}()
	if err := os.Chmod(tmp, 0o755); err != nil {
		return plugingendomain.Revision{}, fmt.Errorf("failed to chmod restore staging dir: %w", err)
	}
	if err := copyProjectDir(snapshot, tmp); err != nil {
		return plugingendomain.Revision{}, fmt.Errorf("failed to stage restored revision: %w", err)
	}
	manifest, ok := readManifestDir(tmp)
	if !ok {
		manifest = plugingendomain.NewProjectManifest(name, "go", nil, nil, nil, nil, generatorName, now, sourceGenerated)
	}
	manifest.Revision = next
	manifest.RevisedAt = now
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return plugingendomain.Revision{}, fmt.Errorf("failed to marshal project manifest: %w", err)
	}
	if err := os.WriteFile(filepath.Join(tmp, manifestFilename), data, 0o644); err != nil {
		return plugingendomain.Revision{}, fmt.Errorf("failed to write project manifest: %w", err)
	}
	if err := os.MkdirAll(s.projectRevisionsDir(name), 0o755); err != nil {
		return plugingendomain.Revision{}, fmt.Errorf("failed to create revisions dir: %w", err)
	}
	currentSnapshot := filepath.Join(s.projectRevisionsDir(name), strconv.Itoa(current))
	if err := os.RemoveAll(currentSnapshot); err != nil {
		return plugingendomain.Revision{}, fmt.Errorf("failed to clear revision snapshot: %w", err)
	}
	if err := os.Rename(dir, currentSnapshot); err != nil {
		return plugingendomain.Revision{}, fmt.Errorf("failed to snapshot current project revision: %w", err)
	}
	if err := os.Rename(tmp, dir); err != nil {
		if rollbackErr := os.Rename(currentSnapshot, dir); rollbackErr != nil {
			return plugingendomain.Revision{}, fmt.Errorf("failed to install restored revision: %w; rollback failed: %w (previous revision preserved at %s)", err, rollbackErr, currentSnapshot)
		}
		return plugingendomain.Revision{}, fmt.Errorf("failed to install restored revision: %w", err)
	}
	staged = false
	s.pruneRevisions(name)
	return plugingendomain.NewRevision(next, now, slices.Clone(manifest.Feedback)), nil
}

// Zip builds the download archive: the project dir at the archive root plus
// the capability manifest sidecar and a generated README with the build
// install steps. Projects installed before the sidecar shipped synthesize
// it from stored metadata instead.
func (s *Store) Zip(_ context.Context, name string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	project, err := s.get(name)
	if err != nil {
		return nil, err
	}
	sidecar, err := os.ReadFile(filepath.Join(s.projectDir(name), capabilitySidecarName(name)))
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, fmt.Errorf("failed to read capability manifest: %w", err)
		}
		rendered, synthErr := plugingendomain.SynthesizeManifest(project)
		if synthErr != nil {
			return nil, synthErr
		}
		sidecar = []byte(rendered)
	}
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	paths := make([]string, 0, len(project.Files))
	for path := range project.Files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		entry, err := writer.Create(name + "/" + path)
		if err != nil {
			_ = writer.Close()
			return nil, fmt.Errorf("failed to create zip entry: %w", err)
		}
		if _, err := entry.Write([]byte(project.Files[path])); err != nil {
			_ = writer.Close()
			return nil, fmt.Errorf("failed to write zip entry: %w", err)
		}
	}
	readme, err := writer.Create(name + "/INSTALL.md")
	if err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("failed to create zip readme: %w", err)
	}
	_, _ = readme.Write([]byte("Build with TinyGo and install:\n\n1. Unzip this archive.\n2. cd " + name + " && tinygo build -o " + name + ".wasm -target=wasi main.go\n3. cp " + name + ".wasm " + name + ".manifest <lesstruct-project>/plugins/\n4. Restart the server (the DEV_MODE watcher hot-reloads it instead).\n"))
	sidecarEntry, err := writer.Create(name + "/" + name + ".manifest")
	if err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("failed to create zip manifest: %w", err)
	}
	if _, err := sidecarEntry.Write(sidecar); err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("failed to write zip manifest: %w", err)
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("failed to close zip: %w", err)
	}
	return buf.Bytes(), nil
}

// NewStore builds the filesystem store rooted at root (plugins/src).
// artifactsDir is the host's plugins/ directory receiving built artifacts;
// Delete cascades into it. An empty artifactsDir disables the cascade
// (tests, minimal embeddings).
func NewStore(root, artifactsDir string) *Store {
	return &Store{
		root:         root,
		artifactsDir: artifactsDir,
	}
}
