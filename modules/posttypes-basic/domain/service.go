package posttype

import (
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/BurntSushi/toml"

	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/kernel/customfield"
)

var (
	// protectedSlugs are built-in post types that can never be hidden via the
	// hidden flag: "page" is the core content type, "media" is the media library,
	// and "comment" is the comment-system sentinel (disable the comment system via
	// the [comments] config block instead).
	protectedSlugs = map[string]bool{
		"page":    true,
		"media":   true,
		"comment": true,
	}

	// reservedSlugs can never be claimed by a runtime-created post type:
	// the built-ins, the commerce and catalog types, and the platform's
	// route prefixes. Config and module registration are unaffected —
	// they are how the reserved types themselves get defined.
	reservedSlugs = map[string]bool{
		"post": true, "page": true, "product": true, "media": true, "comment": true,
		"users": true, "admin": true, "admin-login": true, "theme-preview": true,
		"api": true, "static": true, "mcp": true, "cart": true, "checkout": true,
		"catalog": true, "orders": true, "payments": true, "login": true,
		"register": true, "auth": true, "config": true, "search": true,
		"archive": true, "authors": true, "tags": true,
	}
)

type config struct {
	PostTypes  []PostType `toml:"post_type"`
	UserFields UserFields `toml:"user_fields"`
}

// mergeFields returns a copy of existing with incoming merged by slug: an
// incoming field replaces an existing one of the same slug in place (preserving
// order) and is appended otherwise. Last write wins on repeated merges.
func mergeFields(existing, incoming []customfield.FieldSchema) []customfield.FieldSchema {
	merged := make([]customfield.FieldSchema, len(existing))
	copy(merged, existing)
	for _, f := range incoming {
		idx := slices.IndexFunc(merged, func(e customfield.FieldSchema) bool {
			return e.Slug == f.Slug
		})
		if idx >= 0 {
			merged[idx] = f
		} else {
			merged = append(merged, f)
		}
	}
	return merged
}

// overlappingFieldSlug returns the first field slug declared in both
// lists. Such a slug cannot be saved: system fields are stripped from
// content before the custom fields are validated, so a value for it
// would be required yet always dropped.
func overlappingFieldSlug(fields []customfield.FieldSchema, systemFields []customfield.FieldSchema) (string, bool) {
	system := make(map[string]bool, len(systemFields))
	for _, field := range systemFields {
		system[field.Slug] = true
	}
	for _, field := range fields {
		if system[field.Slug] {
			return field.Slug, true
		}
	}
	return "", false
}

// updateNeedsFieldScan reports whether replacing current with prepared
// removes a field or changes a field's type — the only update shapes
// the per-field content scan guards. A rename, a relabel, or an added
// field needs no scan, so a rename-only update never pays it (or fails
// on its errors/timeout).
func updateNeedsFieldScan(current, prepared PostType) bool {
	updated := make(map[string]customfield.FieldSchema, len(prepared.Fields)+len(prepared.SystemFields))
	for _, f := range append(slices.Clone(prepared.Fields), prepared.SystemFields...) {
		updated[f.Slug] = f
	}
	for _, field := range append(slices.Clone(current.Fields), current.SystemFields...) {
		next, kept := updated[field.Slug]
		if !kept || next.Type != field.Type {
			return true
		}
	}
	return false
}

// Option configures a Service at construction time.
type Option func(*Service)

// WithRepository turns runtime post types on: Create, Update, and Delete
// persist through the repository, and LoadStored registers the stored
// rows. A nil repository (the default) keeps the in-memory behaviour
// exactly as before.
func WithRepository(repository PostTypeRepository) Option {
	return func(s *Service) {
		s.repository = repository
	}
}

// WithContentCounter attaches the content counts the runtime guards
// need (delete and field-removal refusals). Without one those guards
// are skipped.
func WithContentCounter(counter ContentCounter) Option {
	return func(s *Service) {
		s.contentCounter = counter
	}
}

// WithReferenceChecker attaches the configuration references that guard
// Delete: a slug still named by a [[role]] entry or the [reactions]
// block cannot be deleted, or the next start would fail closed. Without
// one the guard is skipped.
func WithReferenceChecker(checker ReferenceChecker) Option {
	return func(s *Service) {
		s.referenceChecker = checker
	}
}

// WithLogger attaches the logger skipped stored post type rows are
// recorded through. Without one the kernel default logger is used.
func WithLogger(logger kernel.Logger) Option {
	return func(s *Service) {
		s.logger = logger
	}
}

// Service manages post type registration and lookup
type Service struct {
	registry         map[string]PostType
	mu               sync.RWMutex
	defaultSlugs     map[string]bool // Track default post type slugs to prevent overriding
	userFields       UserFields
	repository       PostTypeRepository
	contentCounter   ContentCounter
	referenceChecker ReferenceChecker
	logger           kernel.Logger
	// skippedStoredSlugs remembers slugs whose stored row LoadStored
	// skipped (invalid, oversized, or reserved): the row is invisible
	// in the registry, but Create must still refuse the slug instead
	// of silently replacing the stored row through the upsert. Delete
	// removes such a row (and clears the slug) instead of stranding it.
	skippedStoredSlugs map[string]bool
}

func (s *Service) logError(format string, args ...any) {
	if s.logger != nil {
		s.logger.Error(format, args...)
		return
	}
	kernel.DefaultLogger().Error(format, args...)
}

// mergeIntoDefaultLocked merges pt's Fields and SystemFields into the existing
// built-in post type of the same slug, preserving the built-in's identity. The
// write lock must be held by the caller, and the caller must have confirmed the
// slug is a built-in default (so registry[pt.Slug] always exists). Indonesian
// display overrides (NameID/DescriptionID) merge when set so built-ins can be
// localized without redefining them.
func (s *Service) mergeIntoDefaultLocked(pt PostType) error {
	base := s.registry[pt.Slug]
	base.Fields = mergeFields(base.Fields, pt.Fields)
	base.SystemFields = mergeFields(base.SystemFields, pt.SystemFields)
	base.Hidden = pt.Hidden
	if pt.NameID != "" {
		base.NameID = pt.NameID
	}
	if pt.DescriptionID != "" {
		base.DescriptionID = pt.DescriptionID
	}
	s.registry[pt.Slug] = base
	return nil
}

// registerUnsafeLocked stores pt without validation, assuming the write lock is
// held. Returns ErrDuplicatePostType if the slug already exists.
func (s *Service) registerUnsafeLocked(pt PostType) error {
	if _, exists := s.registry[pt.Slug]; exists {
		return ErrDuplicatePostType
	}

	s.registry[pt.Slug] = pt
	return nil
}

// registerUnsafe registers a post type without validation (internal use). It is
// used only by NewService during single-threaded bootstrap and takes the write
// lock itself.
func (s *Service) registerUnsafe(pt PostType) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.registerUnsafeLocked(pt)
}

// customCountLocked counts the non-built-in types in the registry. The
// caller must hold the lock (read or write).
func (s *Service) customCountLocked() int {
	count := 0
	for _, pt := range s.registry {
		if pt.Source != SourceBuiltin {
			count++
		}
	}
	return count
}

// checkCreateLocked refuses a runtime create that a later commit could
// not persist faithfully: a reserved or built-in slug, a slug already in
// the registry, an invalid definition, or a definition past the runtime
// caps. The caller must hold the lock (read or write).
func (s *Service) checkCreateLocked(pt PostType) error {
	if reservedSlugs[pt.Slug] || s.defaultSlugs[pt.Slug] {
		return fmt.Errorf("post type %q: %w", pt.Slug, ErrPostTypeReserved)
	}
	if _, exists := s.registry[pt.Slug]; exists {
		return fmt.Errorf("post type %q: %w", pt.Slug, ErrPostTypeExists)
	}
	if s.skippedStoredSlugs[pt.Slug] {
		return fmt.Errorf("post type %q: %w", pt.Slug, ErrPostTypeExists)
	}
	if err := Validate(pt); err != nil {
		return err
	}
	if slug, overlap := overlappingFieldSlug(pt.Fields, pt.SystemFields); overlap {
		return fmt.Errorf("field slug %q is declared in both fields and systemFields: %w", slug, customfield.ErrDuplicateFieldSlug)
	}
	if len(pt.Fields)+len(pt.SystemFields) > maxRuntimeFields {
		return fmt.Errorf("post type %q must declare at most %d fields: %w", pt.Slug, maxRuntimeFields, ErrTooManyRuntimePostTypeFields)
	}
	if s.customCountLocked() >= maxRuntimePostTypes {
		return fmt.Errorf("post type %q: %w", pt.Slug, ErrTooManyPostTypes)
	}
	return nil
}

// checkUpdateLocked refuses a runtime update that would strand stored
// values: removing a field, or changing its type, while content of the
// type still holds a value for it. The caller must hold the lock (read
// or write); a nil counter skips the value guard. counts carries the
// per-field value counts taken before the lock (see fieldValueCounts),
// so the guard itself never scans content under the lock. read is the
// definition the pre-lock preparation saw: if current no longer matches
// it, another update committed while the counts were taken, and those
// counts — present or nil — no longer describe the definition this
// update would replace (an added field would read as count zero and
// be dropped uncounted). Refuse as changed-since-read whenever the
// definitions differ; the caller re-reads and retries against the
// fresh definition.
func (s *Service) checkUpdateLocked(slug string, read PostType, current PostType, pt PostType, counts map[string]int) error {
	if !reflect.DeepEqual(read, current) {
		return fmt.Errorf("post type %q: %w", slug, ErrPostTypeChanged)
	}
	if err := Validate(pt); err != nil {
		return err
	}
	if slug, overlap := overlappingFieldSlug(pt.Fields, pt.SystemFields); overlap {
		return fmt.Errorf("field slug %q is declared in both fields and systemFields: %w", slug, customfield.ErrDuplicateFieldSlug)
	}
	if len(pt.Fields)+len(pt.SystemFields) > maxRuntimeFields {
		return fmt.Errorf("post type %q must declare at most %d fields: %w", pt.Slug, maxRuntimeFields, ErrTooManyRuntimePostTypeFields)
	}
	if s.contentCounter == nil {
		return nil
	}
	updated := make(map[string]customfield.FieldSchema, len(pt.Fields)+len(pt.SystemFields))
	for _, f := range append(slices.Clone(pt.Fields), pt.SystemFields...) {
		updated[f.Slug] = f
	}
	for _, field := range append(slices.Clone(current.Fields), current.SystemFields...) {
		next, kept := updated[field.Slug]
		if kept && next.Type == field.Type {
			continue
		}
		if count := counts[field.Slug]; count > 0 {
			return &HasContentError{Slug: slug, Field: field.Slug, Count: count}
		}
	}
	return nil
}

// prepareUpdateLocked resolves the type an update targets, refuses a
// slug change, and stamps the replacement for persistence, returning
// the definition it resolved as the caller's snapshot for the locked
// recheck (see checkUpdateLocked). The caller must hold the lock (read
// or write). Custom and system fields are part
// of the stored definition: a caller that omits either keeps the current
// ones, so a rename-only edit cannot silently drop them — defaultedFields
// and defaultedSystem report those cases so a caller re-resolving under a
// later lock can refresh. An explicit empty list still removes fields.
func (s *Service) prepareUpdateLocked(slug string, pt PostType) (current PostType, prepared PostType, defaultedFields bool, defaultedSystem bool, guarded bool, err error) {
	prepared = pt
	current, err = s.runtimeCurrentLocked(slug)
	if err != nil {
		return current, prepared, false, false, false, err
	}
	if s.repository == nil {
		return current, prepared, false, false, false, ErrPostTypeRuntimeDisabled
	}
	if pt.Slug != "" && pt.Slug != slug {
		return current, prepared, false, false, false, fmt.Errorf("post type %q: slug cannot change to %q: %w", slug, pt.Slug, ErrInvalidPostTypeSlug)
	}
	pt.Slug = slug
	pt.Source = SourceRuntime
	if pt.Fields == nil {
		pt.Fields = current.Fields
		defaultedFields = true
	}
	if pt.SystemFields == nil {
		pt.SystemFields = current.SystemFields
		defaultedSystem = true
	}
	prepared = pt
	// The scan decision reads the defaulted definition: an omitted
	// field list was just filled from current, so it removes nothing
	// and must not trigger (or fail on) the per-field content scan.
	guarded = updateNeedsFieldScan(current, prepared)
	return current, prepared, defaultedFields, defaultedSystem, guarded, nil
}

// fieldValueCounts scans the slug's content once for the update guard.
// It runs without the registry lock held; a nil counter, or an update
// that removes or retypes no field, skips the scan.
func (s *Service) fieldValueCounts(slug string, guarded bool) (map[string]int, error) {
	if !guarded || s.contentCounter == nil {
		return nil, nil
	}
	counts, err := s.contentCounter.CountFieldValues(slug)
	if err != nil {
		return nil, fmt.Errorf("counting field values for post type %q: %w: %w", slug, ErrPostTypeCountUnavailable, err)
	}
	return counts, nil
}

// runtimeCurrentLocked resolves the type an update or delete targets and
// refuses anything that is not runtime-managed. The caller must hold the
// lock (read or write).
func (s *Service) runtimeCurrentLocked(slug string) (PostType, error) {
	current, exists := s.registry[slug]
	if !exists {
		return PostType{}, fmt.Errorf("post type %q: %w", slug, ErrPostTypeNotFound)
	}
	if current.Source != SourceRuntime {
		return PostType{}, fmt.Errorf("post type %q: %w", slug, ErrPostTypeReadOnly)
	}
	return current, nil
}

// deleteCounts gathers the two facts a delete must guard on — how
// much content the type still has, and which configuration blocks
// still name it — with no lock held, so Delete and ValidateDelete
// share one scan (and one counting-failure shape).
func (s *Service) deleteCounts(slug string) (int, []string, error) {
	count := 0
	if s.contentCounter != nil {
		var err error
		count, err = s.contentCounter.CountByPostType(slug)
		if err != nil {
			return 0, nil, fmt.Errorf("counting content for post type %q: %w: %w", slug, ErrPostTypeCountUnavailable, err)
		}
	}
	var references []string
	if s.referenceChecker != nil {
		var err error
		references, err = s.referenceChecker(slug)
		if err != nil {
			return 0, nil, fmt.Errorf("checking configuration references for post type %q: %w", slug, err)
		}
	}
	return count, references, nil
}

// checkDeleteLocked refuses a delete the gathered counts forbid: a
// missing or read-only type, content still present, or configuration
// references still naming the slug. The caller must hold the lock
// (read or write) so the re-resolution sees deletes that committed
// while the counts were gathered. A slug whose stored row LoadStored
// skipped has no registry entry to protect: deleting it only clears
// the stored row, so the existence check passes and the content and
// reference guards below still apply.
func (s *Service) checkDeleteLocked(slug string, count int, references []string) error {
	_, registered := s.registry[slug]
	if !s.skippedStoredSlugs[slug] || registered {
		if _, err := s.runtimeCurrentLocked(slug); err != nil {
			return err
		}
	}
	if count > 0 {
		return &HasContentError{Slug: slug, Count: count}
	}
	if len(references) > 0 {
		return &ReferencedError{Slug: slug, References: slices.Clone(references)}
	}
	return nil
}

// Register registers a new post type. A non-default slug is validated in full
// and stored; a slug matching a built-in type (post/page/media/comment) instead
// EXTENDS that built-in — its Fields and SystemFields are merged in (by slug),
// preserving the built-in's Name/Description/Supports/identity. Only the fields
// plus the optional Indonesian display overrides are validated on the extension
// path, because an extension entry legitimately omits name/supports (it is not
// defining a new type).
func (s *Service) Register(pt PostType) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if pt.Source == "" {
		pt.Source = SourceModule
	}

	if pt.Hidden && protectedSlugs[pt.Slug] {
		return fmt.Errorf("post type %q cannot be hidden: only the 'post' built-in and custom post types support hidden=true", pt.Slug)
	}

	if s.defaultSlugs[pt.Slug] {
		if err := customfield.ValidateFields(pt.Fields); err != nil {
			return fmt.Errorf("extending default post type %q: %w", pt.Slug, err)
		}
		if err := customfield.ValidateFields(pt.SystemFields); err != nil {
			return fmt.Errorf("extending default post type %q system fields: %w", pt.Slug, err)
		}
		if err := ValidateNameID(pt.NameID); err != nil {
			return err
		}
		if err := ValidateDescriptionID(pt.DescriptionID); err != nil {
			return err
		}
		return s.mergeIntoDefaultLocked(pt)
	}

	if err := Validate(pt); err != nil {
		return err
	}
	return s.registerUnsafeLocked(pt)
}

// GetBySlug retrieves a post type by its slug
func (s *Service) GetBySlug(slug string) (PostType, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	pt, exists := s.registry[slug]
	if !exists {
		return PostType{}, ErrPostTypeNotFound
	}

	return pt, nil
}

// GetAll returns all registered post types
func (s *Service) GetAll() []PostType {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]PostType, 0, len(s.registry))
	for _, pt := range s.registry {
		result = append(result, pt)
	}

	return result
}

// IsSupported checks if a post type supports a specific feature
func (s *Service) IsSupported(pt PostType, feature string) bool {
	return slices.Contains(pt.Supports, feature)
}

// GetAllBySupports returns all post types that support the given feature
func (s *Service) GetAllBySupports(feature string) []PostType {
	s.mu.RLock()
	defer s.mu.RUnlock()

	var result []PostType
	for _, pt := range s.registry {
		if s.IsSupported(pt, feature) {
			result = append(result, pt)
		}
	}

	return result
}

// GetFieldsByPostType returns the custom field schemas for a given post type slug
func (s *Service) GetFieldsByPostType(slug string) ([]customfield.FieldSchema, error) {
	pt, err := s.GetBySlug(slug)
	if err != nil {
		return nil, err
	}

	result := make([]customfield.FieldSchema, len(pt.Fields))
	copy(result, pt.Fields)
	return result, nil
}

// GetSystemFieldsByPostType returns the system field schemas for a given post type slug
func (s *Service) GetSystemFieldsByPostType(slug string) ([]customfield.FieldSchema, error) {
	pt, err := s.GetBySlug(slug)
	if err != nil {
		return nil, err
	}

	result := make([]customfield.FieldSchema, len(pt.SystemFields))
	copy(result, pt.SystemFields)
	return result, nil
}

// GetUserFields returns the custom user field schemas
func (s *Service) GetUserFields() []customfield.FieldSchema {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]customfield.FieldSchema, len(s.userFields.Fields))
	copy(result, s.userFields.Fields)
	return result
}

// GetUserSystemFields returns the system user field schemas
func (s *Service) GetUserSystemFields() []customfield.FieldSchema {
	s.mu.RLock()
	defer s.mu.RUnlock()

	result := make([]customfield.FieldSchema, len(s.userFields.SystemFields))
	copy(result, s.userFields.SystemFields)
	return result
}

// GetUserSystemFieldSlugs returns only the slugs of system user fields
func (s *Service) GetUserSystemFieldSlugs() []string {
	fields := s.GetUserSystemFields()
	slugs := make([]string, len(fields))
	for i, f := range fields {
		slugs[i] = f.Slug
	}
	return slugs
}

// LoadConfigFromFile loads post types from a TOML configuration file
// If the file doesn't exist, it uses default post types (no error returned)
func (s *Service) LoadConfigFromFile(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// File doesn't exist, use defaults (already loaded in NewService)
			return nil
		}
		return fmt.Errorf("reading post types config %s: %w", path, err)
	}

	var cfg config
	if err := toml.Unmarshal(data, &cfg); err != nil {
		return fmt.Errorf("parsing post types config %s: %w", path, err)
	}

	// Validate and register all post types from config. The source is
	// always stamped here: a config file naming source = "runtime" must
	// not make its type writable through the runtime API.
	for _, pt := range cfg.PostTypes {
		pt.Source = SourceConfig
		if err := s.Register(pt); err != nil {
			return fmt.Errorf("validating post types config %s: %w", path, err)
		}
	}

	if err := cfg.UserFields.Validate(); err != nil {
		return fmt.Errorf("validating user fields config %s: %w", path, err)
	}
	s.mu.Lock()
	s.userFields = cfg.UserFields
	s.mu.Unlock()

	return nil
}

// Create registers a new runtime post type: the definition is validated
// (reserved and built-in slugs refused, the runtime caps enforced),
// persisted first, and only then registered, so a failed save never
// leaves a phantom type in the registry.
func (s *Service) Create(pt PostType) (PostType, error) {
	pt.Slug = strings.TrimSpace(pt.Slug)
	pt.Name = strings.TrimSpace(pt.Name)

	s.mu.Lock()
	defer s.mu.Unlock()

	if s.repository == nil {
		return PostType{}, ErrPostTypeRuntimeDisabled
	}
	if err := s.checkCreateLocked(pt); err != nil {
		return PostType{}, err
	}
	pt.Source = SourceRuntime
	if err := s.repository.Save(pt); err != nil {
		return PostType{}, fmt.Errorf("saving post type %q: %w", pt.Slug, err)
	}
	s.registry[pt.Slug] = pt
	return pt, nil
}

// Update replaces one runtime post type's definition. The slug cannot
// change, and only runtime types may be updated — built-in, config, and
// module types answer ErrPostTypeReadOnly. Removing a field or changing
// its type is refused while content holds a value for it.
func (s *Service) Update(slug string, pt PostType) (PostType, error) {
	slug = strings.TrimSpace(slug)
	pt.Slug = strings.TrimSpace(pt.Slug)
	pt.Name = strings.TrimSpace(pt.Name)

	s.mu.RLock()
	read, prepared, defaultedFields, defaultedSystem, guarded, err := s.prepareUpdateLocked(slug, pt)
	s.mu.RUnlock()
	if err != nil {
		return PostType{}, err
	}
	counts, err := s.fieldValueCounts(slug, guarded)
	if err != nil {
		return PostType{}, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	current, err := s.runtimeCurrentLocked(slug)
	if err != nil {
		return PostType{}, err
	}
	if defaultedFields {
		prepared.Fields = current.Fields
	}
	if defaultedSystem {
		prepared.SystemFields = current.SystemFields
	}
	if err := s.checkUpdateLocked(slug, read, current, prepared, counts); err != nil {
		return PostType{}, err
	}
	if err := s.repository.Save(prepared); err != nil {
		return PostType{}, fmt.Errorf("saving post type %q: %w", slug, err)
	}
	s.registry[slug] = prepared
	return prepared, nil
}

// Delete removes one runtime post type. It is refused while content of
// the type exists (the error carries the count) and while site
// configuration still names the slug (the error carries the referring
// blocks) — deleting a configured-nowhere type is safe, deleting one a
// [[role]] or [reactions] entry names would make the next start fatal.
// A stored row LoadStored skipped (reserved, invalid, or oversized) has
// no registry entry, but Delete still removes it — under the same
// content and reference guards — so a row a tighter release stranded
// can be cleared without manual SQL.
func (s *Service) Delete(slug string) error {
	slug = strings.TrimSpace(slug)

	s.mu.RLock()
	_, err := s.runtimeCurrentLocked(slug)
	_, registered := s.registry[slug]
	skippedStored := s.skippedStoredSlugs[slug] && !registered
	repoOff := s.repository == nil
	s.mu.RUnlock()
	if err != nil && !skippedStored {
		return err
	}
	if repoOff {
		return ErrPostTypeRuntimeDisabled
	}
	count, references, err := s.deleteCounts(slug)
	if err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := s.checkDeleteLocked(slug, count, references); err != nil {
		return err
	}
	if err := s.repository.Delete(slug); err != nil {
		return fmt.Errorf("deleting post type %q: %w", slug, err)
	}
	delete(s.registry, slug)
	delete(s.skippedStoredSlugs, slug)
	return nil
}

// ValidateCreate runs the create refusals without persisting or
// registering anything, so a planner can refuse early.
func (s *Service) ValidateCreate(pt PostType) error {
	pt.Slug = strings.TrimSpace(pt.Slug)

	s.mu.RLock()
	defer s.mu.RUnlock()

	if s.repository == nil {
		return ErrPostTypeRuntimeDisabled
	}
	return s.checkCreateLocked(pt)
}

// ValidateUpdate runs the update refusals without persisting anything.
func (s *Service) ValidateUpdate(slug string, pt PostType) error {
	slug = strings.TrimSpace(slug)
	pt.Slug = strings.TrimSpace(pt.Slug)

	s.mu.RLock()
	read, prepared, defaultedFields, defaultedSystem, guarded, err := s.prepareUpdateLocked(slug, pt)
	s.mu.RUnlock()
	if err != nil {
		return err
	}
	counts, err := s.fieldValueCounts(slug, guarded)
	if err != nil {
		return err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	current, err := s.runtimeCurrentLocked(slug)
	if err != nil {
		return err
	}
	if defaultedFields {
		prepared.Fields = current.Fields
	}
	if defaultedSystem {
		prepared.SystemFields = current.SystemFields
	}
	return s.checkUpdateLocked(slug, read, current, prepared, counts)
}

// ValidateDelete runs the delete refusals without deleting anything,
// so a planner can refuse a referenced or content-bearing type at
// plan time instead of failing only at confirm.
func (s *Service) ValidateDelete(slug string) error {
	slug = strings.TrimSpace(slug)

	s.mu.RLock()
	_, err := s.runtimeCurrentLocked(slug)
	_, registered := s.registry[slug]
	skippedStored := s.skippedStoredSlugs[slug] && !registered
	repoOff := s.repository == nil
	s.mu.RUnlock()
	if err != nil && !skippedStored {
		return err
	}
	if repoOff {
		return ErrPostTypeRuntimeDisabled
	}
	count, references, err := s.deleteCounts(slug)
	if err != nil {
		return err
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	return s.checkDeleteLocked(slug, count, references)
}

// LoadStored registers the persisted runtime types after the built-in
// and config types, so a stored type wins over a config type with the
// same slug. Built-in and reserved slugs are never taken from storage,
// and rows that fail validation or the runtime field cap are skipped —
// one corrupt row must not brick the registry. It returns how many rows
// were registered; a service without a repository loads nothing.
func (s *Service) LoadStored() (int, error) {
	if s.repository == nil {
		return 0, nil
	}
	rows, err := s.repository.List()
	if err != nil {
		return 0, fmt.Errorf("listing stored post types: %w", err)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	loaded := 0
	for _, pt := range rows {
		if reservedSlugs[pt.Slug] || s.defaultSlugs[pt.Slug] {
			s.skippedStoredSlugs[pt.Slug] = true
			s.logError("skipping stored post type %q: reserved or built-in slug", pt.Slug)
			continue
		}
		pt.Source = SourceRuntime
		if err := Validate(pt); err != nil {
			s.skippedStoredSlugs[pt.Slug] = true
			s.logError("skipping stored post type %q: %v", pt.Slug, err)
			continue
		}
		if len(pt.Fields)+len(pt.SystemFields) > maxRuntimeFields {
			s.skippedStoredSlugs[pt.Slug] = true
			s.logError("skipping stored post type %q: %v", pt.Slug, ErrTooManyRuntimePostTypeFields)
			continue
		}
		s.registry[pt.Slug] = pt
		loaded++
	}
	return loaded, nil
}

// NewService creates a new post type service initialized with default post types
func NewService(opts ...Option) *Service {
	s := &Service{
		registry:           make(map[string]PostType),
		defaultSlugs:       make(map[string]bool),
		skippedStoredSlugs: make(map[string]bool),
	}

	// Register default post types
	defaultTypes := GetDefaultPostTypes()
	for _, pt := range defaultTypes {
		_ = s.registerUnsafe(pt)
		// Track default slugs to prevent overriding
		s.defaultSlugs[pt.Slug] = true
	}

	for _, opt := range opts {
		opt(s)
	}

	return s
}

// GetDefaultPostTypes returns the default post types
func GetDefaultPostTypes() []PostType {
	return []PostType{
		{
			Name:        "Post",
			Slug:        "post",
			Description: "Blog posts and articles",
			Supports:    []string{"title", "content", "tags", "featured_image"},
			Source:      SourceBuiltin,
		},
		{
			Name:        "Page",
			Slug:        "page",
			Description: "Static pages",
			Supports:    []string{"title", "content", "featured_image"},
			Source:      SourceBuiltin,
		},
		{
			Name:        "Media",
			Slug:        "media",
			Description: "Media library items",
			Supports:    []string{"title", "featured_image"},
			Source:      SourceBuiltin,
		},
		{
			Name:        "Comment",
			Slug:        "comment",
			Description: "User comments",
			Supports:    []string{"content"},
			Source:      SourceBuiltin,
		},
	}
}
