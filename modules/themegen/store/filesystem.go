// Package store persists generated themes on disk: one directory per theme
// under THEMES_DIR, a theme.json manifest, and stdlib zip archives for
// download and manual THEME_DIR installs.
package store

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	"github.com/tdewolff/minify/v2"
	"github.com/tdewolff/minify/v2/css"
)

const (
	// manifestFilename is the on-disk metadata file per installed theme.
	manifestFilename = "theme.json"
	// sourceManual marks manually dropped theme dirs without a manifest.
	sourceManual = "manual"
	// generatorName is the theme.json generator tag.
	generatorName = "themegen@0.1.0"

	// SourceGenerated marks AI-generated themes.
	SourceGenerated = "generated"
	// SourceManual marks manually dropped theme dirs without a manifest.
	SourceManual = "manual"
	// SourceUpload marks themes installed from an uploaded archive.
	SourceUpload = "upload"

	// maxUnzipEntries caps the number of entries in an uploaded archive.
	maxUnzipEntries = 256
	// revisionsDirName is the store-root directory holding kept earlier
	// revisions, one subdirectory per theme and revision number.
	revisionsDirName = ".revisions"
	// maxRevisions caps the kept earlier revisions per theme; older
	// snapshots are pruned on every revise and restore.
	maxRevisions = 10
)

// minifyCSS minifies one CSS file; unparseable input returns the error so
// the caller keeps the original for the validator to report.
func minifyCSS(content string) (string, error) {
	m := minify.New()
	m.AddFunc("text/css", css.Minify)
	out, err := m.String("text/css", content)
	if err != nil {
		return "", err
	}
	return out, nil
}

// minifyThemeFiles minifies every .css file in the theme. A minify failure
// keeps the original so validation reports the parse problem, not a
// transport error.
func minifyThemeFiles(files map[string]string) map[string]string {
	out := make(map[string]string, len(files))
	for path, content := range files {
		if strings.HasSuffix(path, ".css") {
			if minified, err := minifyCSS(content); err == nil {
				out[path] = minified
				continue
			}
		}
		out[path] = content
	}
	return out
}

// isWindowsAbsolute reports whether name is a Windows absolute path such as
// C:/evil.css or C:evil.css. path.IsAbs covers only POSIX roots, so hosts
// running on Windows need this extra guard.
func isWindowsAbsolute(name string) bool {
	if len(name) < 2 || name[1] != ':' {
		return false
	}
	c := name[0]
	return c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}

// sharedTopPrefix returns the single top-level folder to strip, or "" to keep
// names as-is. When every nested entry shares one top folder that is not a
// reserved theme prefix (static/templates/root), it is the builder's theme
// folder and is stripped. When the shared top is reserved, it is stripped
// only when the raw names lack the stylesheet pair but the stripped names
// have it (a theme named "templates" uploaded as a nested zip); otherwise the
// names are kept and an ambiguous reserved top is rejected.
func sharedTopPrefix(raw []struct {
	name    string
	content string
}) string {
	top := ""
	shared := true
	nested := 0
	for _, entry := range raw {
		idx := strings.Index(entry.name, "/")
		if idx < 0 {
			continue
		}
		nested++
		candidate := entry.name[:idx]
		if top == "" {
			top = candidate
			continue
		}
		if candidate != top {
			shared = false
			break
		}
	}
	if nested == 0 || !shared || top == "" || top == "." || top == ".." || strings.Contains(top, "..") {
		return ""
	}
	if top != "static" && top != "templates" && top != "root" {
		return top + "/"
	}
	hasCSS := func(names []string) bool {
		for _, name := range names {
			if name == "static/base.css" || name == "static/style.css" {
				return true
			}
		}
		return false
	}
	rawNames := make([]string, 0, len(raw))
	for _, entry := range raw {
		rawNames = append(rawNames, entry.name)
	}
	if hasCSS(rawNames) {
		return ""
	}
	stripped := make([]string, 0, len(raw))
	for _, entry := range raw {
		stripped = append(stripped, strings.TrimPrefix(entry.name, top+"/"))
	}
	if hasCSS(stripped) {
		return top + "/"
	}
	return ""
}

// readManifestDir reads and unmarshals the theme.json inside dir.
func readManifestDir(dir string) (themegendomain.ThemeManifest, bool) {
	data, err := os.ReadFile(filepath.Join(dir, manifestFilename))
	if err != nil {
		return themegendomain.ThemeManifest{}, false
	}
	var manifest themegendomain.ThemeManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return themegendomain.ThemeManifest{}, false
	}
	return manifest, true
}

// writeThemeFilesTo writes files under dir with zip-slip protection,
// mirroring Install's checks. Failures leave cleanup to the caller.
func writeThemeFilesTo(dir string, files map[string]string) error {
	for name, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if !strings.HasPrefix(full, dir+string(os.PathSeparator)) {
			return themegendomain.ErrPathNotAllowed
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			return fmt.Errorf("failed to create theme subdir: %w", err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			return fmt.Errorf("failed to write theme file: %w", err)
		}
	}
	return nil
}

// copyThemeDir copies one theme tree from src to dst (which must not
// exist yet). Only regular files travel; snapshots are store-written.
func copyThemeDir(src, dst string) error {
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

// Store is the filesystem ThemeStore: root is THEMES_DIR, activeName
// resolves the [theme] active value for list markers and delete guards,
// and themeDirOverride resolves the raw THEME_DIR value so the live manual
// override target is listed active and cannot be deleted.
type Store struct {
	root             string
	activeName       func() string
	themeDirOverride func() string
	mu               sync.Mutex
}

func (s *Store) themeDir(name string) string {
	return filepath.Join(s.root, name)
}

func (s *Store) active() string {
	if s.activeName == nil {
		return ""
	}
	return s.activeName()
}

func (s *Store) manifestPath(name string) string {
	return filepath.Join(s.themeDir(name), manifestFilename)
}

// themeDirTarget returns the theme name THEME_DIR resolves to inside the
// store root (exact-directory match only), or "" when unset, outside the
// root, or not a valid theme name.
func (s *Store) themeDirTarget() string {
	if s.themeDirOverride == nil {
		return ""
	}
	raw := strings.TrimSpace(s.themeDirOverride())
	if raw == "" {
		return ""
	}
	rootAbs, err := filepath.Abs(s.root)
	if err != nil {
		return ""
	}
	targetAbs, err := filepath.Abs(raw)
	if err != nil {
		return ""
	}
	rel, err := filepath.Rel(rootAbs, targetAbs)
	if err != nil {
		return ""
	}
	if rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return ""
	}
	if strings.Contains(rel, string(os.PathSeparator)) {
		return ""
	}
	if err := themegendomain.ValidateThemeName(rel); err != nil {
		return ""
	}
	return rel
}

func (s *Store) readManifest(name string) (themegendomain.ThemeManifest, bool) {
	data, err := os.ReadFile(s.manifestPath(name))
	if err != nil {
		return themegendomain.ThemeManifest{}, false
	}
	var manifest themegendomain.ThemeManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return themegendomain.ThemeManifest{}, false
	}
	return manifest, true
}

func (s *Store) revisionsRoot() string {
	return filepath.Join(s.root, revisionsDirName)
}

func (s *Store) themeRevisionsDir(name string) string {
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
		_ = os.RemoveAll(filepath.Join(s.themeRevisionsDir(name), strconv.Itoa(numbers[0])))
		numbers = numbers[1:]
	}
}

// get reads one installed theme back into a Theme value. The caller
// holds s.mu so a concurrent revision swap cannot strand the read
// between its directory renames.
func (s *Store) get(name string) (themegendomain.Theme, error) {
	if err := themegendomain.ValidateThemeName(name); err != nil {
		return themegendomain.Theme{}, themegendomain.ErrThemeNotFound
	}
	dir := s.themeDir(name)
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return themegendomain.Theme{}, themegendomain.ErrThemeNotFound
	}
	edition := themegendomain.Edition("")
	rationale := ""
	revision := 1
	var revisedAt time.Time
	if manifest, ok := s.readManifest(name); ok {
		edition = themegendomain.Edition(manifest.Edition)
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
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[rel] = string(data)
		return nil
	})
	if err != nil {
		return themegendomain.Theme{}, fmt.Errorf("failed to read theme: %w", err)
	}
	if len(files) == 0 {
		return themegendomain.Theme{}, themegendomain.ErrThemeNotFound
	}
	theme := themegendomain.NewTheme(name, edition, files, rationale)
	theme.Revision = revision
	theme.RevisedAt = revisedAt
	return theme, nil
}

// Install persists a validated theme as inactive. It validates the name and
// files again (defense in depth), refuses collisions, minifies the CSS (a
// minify failure keeps the original for the validator to report), enforces
// zip-slip protection via the allowlist, and writes theme.json last.
func (s *Store) Install(ctx context.Context, theme themegendomain.Theme) error {
	return s.InstallWithSource(ctx, theme, SourceGenerated)
}

// InstallWithSource persists a validated theme as inactive with an explicit
// provenance source (generated, manual, upload). An empty source defaults to
// generated so hosts that accept uploads do not rewrite theme.json after
// installing. Validation, collision, minify, and zip-slip behavior match
// Install.
func (s *Store) InstallWithSource(_ context.Context, theme themegendomain.Theme, source string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := themegendomain.ValidateThemeName(theme.Name); err != nil {
		return err
	}
	if err := themegendomain.ValidateThemeFiles(theme.Files); err != nil {
		return err
	}
	trimmed := strings.TrimSpace(source)
	if trimmed == "" {
		trimmed = SourceGenerated
	}
	switch trimmed {
	case SourceGenerated, SourceManual, SourceUpload:
	default:
		return fmt.Errorf("invalid theme source %q: %w", source, themegendomain.ErrPathNotAllowed)
	}
	dir := s.themeDir(theme.Name)
	if info, err := os.Stat(dir); err == nil && info.IsDir() {
		return themegendomain.ErrThemeExists
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("failed to create theme dir: %w", err)
	}
	files := minifyThemeFiles(theme.Files)
	for path, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(path))
		if !strings.HasPrefix(full, dir+string(os.PathSeparator)) {
			_ = os.RemoveAll(dir)
			return themegendomain.ErrPathNotAllowed
		}
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			_ = os.RemoveAll(dir)
			return fmt.Errorf("failed to create theme subdir: %w", err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			_ = os.RemoveAll(dir)
			return fmt.Errorf("failed to write theme file: %w", err)
		}
	}
	manifest := themegendomain.NewThemeManifest(theme.Name, string(theme.Edition), generatorName, time.Now().UTC(), trimmed)
	manifest.Revision = 1
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		_ = os.RemoveAll(dir)
		return fmt.Errorf("failed to marshal theme manifest: %w", err)
	}
	if err := os.WriteFile(s.manifestPath(theme.Name), data, 0o644); err != nil {
		_ = os.RemoveAll(dir)
		return fmt.Errorf("failed to write theme manifest: %w", err)
	}
	return nil
}

// List returns every installed theme: generated (manifest) plus manually
// dropped dirs (no manifest → source manual, best-effort edition).
func (s *Store) List(_ context.Context) ([]themegendomain.InstalledTheme, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(s.root)
	if err != nil {
		if os.IsNotExist(err) {
			return []themegendomain.InstalledTheme{}, nil
		}
		return nil, fmt.Errorf("failed to list themes: %w", err)
	}
	active := s.active()
	target := s.themeDirTarget()
	result := make([]themegendomain.InstalledTheme, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if err := themegendomain.ValidateThemeName(name); err != nil {
			continue
		}
		isActive := name == active || name == target
		if manifest, ok := s.readManifest(name); ok {
			createdAt := manifest.CreatedAt
			if createdAt.IsZero() {
				if info, statErr := entry.Info(); statErr == nil {
					createdAt = info.ModTime()
				}
			}
			installed := themegendomain.NewInstalledTheme(name, themegendomain.Edition(manifest.Edition), createdAt, isActive, manifest.Source)
			installed.Revision = manifest.EffectiveRevision()
			installed.RevisedAt = manifest.RevisedAt
			result = append(result, installed)
			continue
		}
		createdAt := time.Time{}
		if info, statErr := entry.Info(); statErr == nil {
			createdAt = info.ModTime()
		}
		installed := themegendomain.NewInstalledTheme(name, "", createdAt, isActive, sourceManual)
		installed.Revision = 1
		result = append(result, installed)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].Name < result[j].Name
	})
	return result, nil
}

// Get reads one installed theme back into a Theme value.
func (s *Store) Get(_ context.Context, name string) (themegendomain.Theme, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.get(name)
}

// Delete removes an installed theme. The active theme and the live
// THEME_DIR target cannot be deleted; deactivate or unset first.
func (s *Store) Delete(_ context.Context, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := themegendomain.ValidateThemeName(name); err != nil {
		return themegendomain.ErrThemeNotFound
	}
	if name == s.active() || name == s.themeDirTarget() {
		return themegendomain.ErrThemeActive
	}
	dir := s.themeDir(name)
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return themegendomain.ErrThemeNotFound
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("failed to delete theme: %w", err)
	}
	_ = os.RemoveAll(s.themeRevisionsDir(name))
	return nil
}

// Revise installs theme as the next revision of an installed theme: the
// new files are written to a temporary directory beside the target, the
// current directory moves to .revisions/<name>/<current>/, and the new
// tree swaps in with a directory rename (the atomic step). The last
// maxRevisions snapshots are kept. Revising the live theme is refused:
// static files are served by path, so a swap would change the site with
// no Activate step and no reload.
func (s *Store) Revise(_ context.Context, theme themegendomain.Theme, feedback []string) (themegendomain.Revision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := themegendomain.ValidateThemeName(theme.Name); err != nil {
		return themegendomain.Revision{}, err
	}
	if err := themegendomain.ValidateThemeFiles(theme.Files); err != nil {
		return themegendomain.Revision{}, err
	}
	if theme.Name == s.active() || theme.Name == s.themeDirTarget() {
		return themegendomain.Revision{}, themegendomain.ErrThemeActive
	}
	dir := s.themeDir(theme.Name)
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return themegendomain.Revision{}, themegendomain.ErrThemeNotFound
	}
	oldManifest, hasManifest := s.readManifest(theme.Name)
	current := 1
	createdAt := time.Now().UTC()
	edition := string(theme.Edition)
	// A manifest-less theme was dropped in by hand, so its revision
	// keeps the manual source; a manifest with no source field predates
	// provenance tracking and reads as generated.
	source := SourceManual
	if hasManifest {
		source = SourceGenerated
		current = oldManifest.EffectiveRevision()
		if !oldManifest.CreatedAt.IsZero() {
			createdAt = oldManifest.CreatedAt
		}
		if edition == "" {
			edition = oldManifest.Edition
		}
		if oldManifest.Source != "" {
			source = oldManifest.Source
		}
	}
	next := current + 1
	now := time.Now().UTC()
	tmp, err := os.MkdirTemp(s.root, ".revise-*")
	if err != nil {
		return themegendomain.Revision{}, fmt.Errorf("failed to create revision staging dir: %w", err)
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
		return themegendomain.Revision{}, fmt.Errorf("failed to chmod revision staging dir: %w", err)
	}
	if err := writeThemeFilesTo(tmp, minifyThemeFiles(theme.Files)); err != nil {
		return themegendomain.Revision{}, err
	}
	manifest := themegendomain.NewThemeManifest(theme.Name, edition, generatorName, createdAt, source)
	manifest.Revision = next
	manifest.RevisedAt = now
	manifest.Feedback = slices.Clone(feedback)
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return themegendomain.Revision{}, fmt.Errorf("failed to marshal theme manifest: %w", err)
	}
	if err := os.WriteFile(filepath.Join(tmp, manifestFilename), data, 0o644); err != nil {
		return themegendomain.Revision{}, fmt.Errorf("failed to write theme manifest: %w", err)
	}
	if err := os.MkdirAll(s.themeRevisionsDir(theme.Name), 0o755); err != nil {
		return themegendomain.Revision{}, fmt.Errorf("failed to create revisions dir: %w", err)
	}
	snapshot := filepath.Join(s.themeRevisionsDir(theme.Name), strconv.Itoa(current))
	if err := os.RemoveAll(snapshot); err != nil {
		return themegendomain.Revision{}, fmt.Errorf("failed to clear revision snapshot: %w", err)
	}
	if err := os.Rename(dir, snapshot); err != nil {
		return themegendomain.Revision{}, fmt.Errorf("failed to snapshot current theme revision: %w", err)
	}
	if err := os.Rename(tmp, dir); err != nil {
		if rollbackErr := os.Rename(snapshot, dir); rollbackErr != nil {
			return themegendomain.Revision{}, fmt.Errorf("failed to install revised theme: %w; rollback failed: %w (previous revision preserved at %s)", err, rollbackErr, snapshot)
		}
		return themegendomain.Revision{}, fmt.Errorf("failed to install revised theme: %w", err)
	}
	staged = false
	s.pruneRevisions(theme.Name)
	return themegendomain.NewRevision(next, now, slices.Clone(feedback)), nil
}

// Revisions returns the kept earlier revisions of one theme, oldest
// first. The currently installed revision is not listed: it needs no
// restore.
func (s *Store) Revisions(_ context.Context, name string) ([]themegendomain.Revision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := themegendomain.ValidateThemeName(name); err != nil {
		return nil, themegendomain.ErrThemeNotFound
	}
	if info, err := os.Stat(s.themeDir(name)); err != nil || !info.IsDir() {
		return nil, themegendomain.ErrThemeNotFound
	}
	numbers, err := snapshotNumbers(s.revisionsRoot(), name)
	if err != nil {
		return nil, err
	}
	revisions := make([]themegendomain.Revision, 0, len(numbers))
	for _, number := range numbers {
		revision := themegendomain.NewRevision(number, time.Time{}, nil)
		if manifest, ok := readManifestDir(filepath.Join(s.themeRevisionsDir(name), strconv.Itoa(number))); ok {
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
// restorable in turn. Restoring over the live theme is refused, like
// Revise.
func (s *Store) RestoreRevision(_ context.Context, name string, number int) (themegendomain.Revision, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if name == s.active() || name == s.themeDirTarget() {
		return themegendomain.Revision{}, themegendomain.ErrThemeActive
	}
	if err := themegendomain.ValidateThemeName(name); err != nil || number < 1 {
		return themegendomain.Revision{}, themegendomain.ErrRevisionNotFound
	}
	dir := s.themeDir(name)
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return themegendomain.Revision{}, themegendomain.ErrThemeNotFound
	}
	snapshot := filepath.Join(s.themeRevisionsDir(name), strconv.Itoa(number))
	if info, err := os.Stat(snapshot); err != nil || !info.IsDir() {
		return themegendomain.Revision{}, themegendomain.ErrRevisionNotFound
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
		return themegendomain.Revision{}, fmt.Errorf("failed to create restore staging dir: %w", err)
	}
	staged := true
	defer func() {
		if staged {
			_ = os.RemoveAll(tmp)
		}
	}()
	if err := os.Chmod(tmp, 0o755); err != nil {
		return themegendomain.Revision{}, fmt.Errorf("failed to chmod restore staging dir: %w", err)
	}
	if err := copyThemeDir(snapshot, tmp); err != nil {
		return themegendomain.Revision{}, fmt.Errorf("failed to stage restored revision: %w", err)
	}
	manifest, ok := readManifestDir(tmp)
	if !ok {
		// The snapshot carries no manifest: it was a manually dropped
		// theme dir, so the restore keeps the manual source.
		manifest = themegendomain.NewThemeManifest(name, "", generatorName, now, SourceManual)
	}
	manifest.Revision = next
	manifest.RevisedAt = now
	data, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return themegendomain.Revision{}, fmt.Errorf("failed to marshal theme manifest: %w", err)
	}
	if err := os.WriteFile(filepath.Join(tmp, manifestFilename), data, 0o644); err != nil {
		return themegendomain.Revision{}, fmt.Errorf("failed to write theme manifest: %w", err)
	}
	if err := os.MkdirAll(s.themeRevisionsDir(name), 0o755); err != nil {
		return themegendomain.Revision{}, fmt.Errorf("failed to create revisions dir: %w", err)
	}
	currentSnapshot := filepath.Join(s.themeRevisionsDir(name), strconv.Itoa(current))
	if err := os.RemoveAll(currentSnapshot); err != nil {
		return themegendomain.Revision{}, fmt.Errorf("failed to clear revision snapshot: %w", err)
	}
	if err := os.Rename(dir, currentSnapshot); err != nil {
		return themegendomain.Revision{}, fmt.Errorf("failed to snapshot current theme revision: %w", err)
	}
	if err := os.Rename(tmp, dir); err != nil {
		if rollbackErr := os.Rename(currentSnapshot, dir); rollbackErr != nil {
			return themegendomain.Revision{}, fmt.Errorf("failed to install restored revision: %w; rollback failed: %w (previous revision preserved at %s)", err, rollbackErr, currentSnapshot)
		}
		return themegendomain.Revision{}, fmt.Errorf("failed to install restored revision: %w", err)
	}
	staged = false
	s.pruneRevisions(name)
	return themegendomain.NewRevision(next, now, slices.Clone(manifest.Feedback)), nil
}

// Zip builds the download archive: the theme dir at the archive root plus
// a generated README with the THEME_DIR install steps.
func (s *Store) Zip(_ context.Context, name string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	theme, err := s.get(name)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	paths := make([]string, 0, len(theme.Files))
	for path := range theme.Files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		entry, err := writer.Create(name + "/" + path)
		if err != nil {
			_ = writer.Close()
			return nil, fmt.Errorf("failed to create zip entry: %w", err)
		}
		if _, err := entry.Write([]byte(theme.Files[path])); err != nil {
			_ = writer.Close()
			return nil, fmt.Errorf("failed to write zip entry: %w", err)
		}
	}
	readme, err := writer.Create(name + "/README.md")
	if err != nil {
		_ = writer.Close()
		return nil, fmt.Errorf("failed to create zip readme: %w", err)
	}
	_, _ = readme.Write([]byte("Install manually with THEME_DIR:\n\n1. Unzip this archive.\n2. Set THEME_DIR to the extracted \"" + name + "\" directory.\n3. Restart the server.\n"))
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("failed to close zip: %w", err)
	}
	return buf.Bytes(), nil
}

// NewStore builds the filesystem store rooted at root (THEMES_DIR).
// activeName resolves the [theme] active value; nil disables active markers.
// themeDirOverride resolves the raw THEME_DIR value; nil disables the manual
// override guard.
func NewStore(root string, activeName func() string, themeDirOverride func() string) *Store {
	return &Store{
		root:             root,
		activeName:       activeName,
		themeDirOverride: themeDirOverride,
	}
}

// Unzip unpacks an uploaded theme archive into a relative-path → content map.
// It enforces the domain caps while reading rather than after: MaxFileBytes
// per file and MaxTotalBytes total, plus an entry cap. It rejects absolute
// paths (including Windows drive letters), parent traversals, backslashes,
// non-UTF-8 names, symlink and device entries, encrypted entries, and
// duplicate names, and strips one shared top-level folder (the Zip builder
// nests every theme under its name).
func Unzip(data []byte) (map[string]string, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("empty theme archive: %w", themegendomain.ErrPathNotAllowed)
	}
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("failed to read theme archive: %w", err)
	}
	if len(reader.File) > maxUnzipEntries {
		return nil, fmt.Errorf("theme archive holds too many entries: %w", themegendomain.ErrSizeLimitExceeded)
	}
	raw := make([]struct {
		name    string
		content string
	}, 0, len(reader.File))
	var total int
	for _, file := range reader.File {
		name := file.Name
		if name == "" {
			continue
		}
		if !utf8.ValidString(name) {
			return nil, fmt.Errorf("theme archive entry %q is not valid UTF-8: %w", name, themegendomain.ErrPathNotAllowed)
		}
		if strings.Contains(name, "\\") {
			return nil, fmt.Errorf("theme archive entry %q must not contain backslashes: %w", name, themegendomain.ErrPathNotAllowed)
		}
		if path.IsAbs(name) || isWindowsAbsolute(name) {
			return nil, fmt.Errorf("theme archive entry %q must not be absolute: %w", name, themegendomain.ErrPathNotAllowed)
		}
		if file.Flags&1 != 0 {
			return nil, fmt.Errorf("theme archive entry %q is encrypted: %w", name, themegendomain.ErrPathNotAllowed)
		}
		if mode := file.FileInfo().Mode(); !mode.IsRegular() && !mode.IsDir() {
			return nil, fmt.Errorf("theme archive entry %q has an unsupported mode: %w", name, themegendomain.ErrPathNotAllowed)
		}
		if file.FileInfo().IsDir() || strings.HasSuffix(name, "/") {
			continue
		}
		if file.UncompressedSize64 > uint64(themegendomain.MaxFileBytes) {
			return nil, fmt.Errorf("theme archive entry %q exceeds the file cap: %w", name, themegendomain.ErrSizeLimitExceeded)
		}
		opened, err := file.Open()
		if err != nil {
			return nil, fmt.Errorf("failed to open theme archive entry %q: %w", name, err)
		}
		content, readErr := io.ReadAll(io.LimitReader(opened, int64(themegendomain.MaxFileBytes)+1))
		_ = opened.Close()
		if readErr != nil {
			return nil, fmt.Errorf("failed to read theme archive entry %q: %w", name, readErr)
		}
		if len(content) > themegendomain.MaxFileBytes {
			return nil, fmt.Errorf("theme archive entry %q exceeds the file cap: %w", name, themegendomain.ErrSizeLimitExceeded)
		}
		total += len(content)
		if total > themegendomain.MaxTotalBytes {
			return nil, fmt.Errorf("theme archive exceeds the total cap: %w", themegendomain.ErrSizeLimitExceeded)
		}
		raw = append(raw, struct {
			name    string
			content string
		}{name: name, content: string(content)})
	}
	if len(raw) == 0 {
		return nil, fmt.Errorf("theme archive holds no files: %w", themegendomain.ErrPathNotAllowed)
	}
	stripPrefix := sharedTopPrefix(raw)
	files := make(map[string]string, len(raw))
	for _, entry := range raw {
		name := entry.name
		if stripPrefix != "" {
			name = strings.TrimPrefix(name, stripPrefix)
		}
		name = path.Clean(name)
		if name == "" || name == "." || name == ".." || strings.HasPrefix(name, "../") || strings.Contains(name, "/../") {
			return nil, fmt.Errorf("theme archive entry %q must not traverse: %w", entry.name, themegendomain.ErrPathNotAllowed)
		}
		for segment := range strings.SplitSeq(name, "/") {
			if segment != strings.TrimSpace(segment) {
				return nil, fmt.Errorf("theme archive entry %q must not contain surrounding whitespace: %w", entry.name, themegendomain.ErrPathNotAllowed)
			}
		}
		if _, exists := files[name]; exists {
			return nil, fmt.Errorf("theme archive entry %q is duplicated: %w", entry.name, themegendomain.ErrPathNotAllowed)
		}
		files[name] = entry.content
	}
	return files, nil
}
