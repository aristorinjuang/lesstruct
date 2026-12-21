package posttype

import (
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/aristorinjuang/lesstruct/kernel/customfield"
)

var (
	// ErrInvalidPostTypeName is returned when post type name validation fails
	ErrInvalidPostTypeName = errors.New("post type name is required and must be between 1 and 200 characters")
	// ErrInvalidPostTypeDescription is returned when the optional post type
	// description exceeds 500 characters
	ErrInvalidPostTypeDescription = errors.New("post type description must be at most 500 characters when set")
	// ErrTooManyPostTypeFields is returned when a post type declares more
	// than the combined field cap
	ErrTooManyPostTypeFields = errors.New("post type must declare at most 100 fields")
	// ErrInvalidPostTypeSlug is returned when post type slug validation fails
	ErrInvalidPostTypeSlug = errors.New("post type slug must be between 1 and 200 characters and contain only lowercase letters, numbers, hyphens, and underscores")
	// ErrInvalidSupports is returned when supports validation fails
	ErrInvalidSupports = errors.New("supports must contain at least one valid feature")
	// ErrDuplicatePostType is returned when attempting to register a duplicate post type
	ErrDuplicatePostType = errors.New("post type with this slug already exists")
	// ErrPostTypeNotFound is returned when a post type is not found
	ErrPostTypeNotFound = errors.New("post type not found")
	// ErrInvalidPostTypeNameID is returned when the optional Indonesian name fails validation
	ErrInvalidPostTypeNameID = errors.New("post type name_id must be between 1 and 200 characters when set")
	// ErrInvalidPostTypeDescriptionID is returned when the optional Indonesian description fails validation
	ErrInvalidPostTypeDescriptionID = errors.New("post type description_id must be at most 500 characters when set")
	// ErrPostTypeExists is returned when creating a post type whose slug is
	// already registered
	ErrPostTypeExists = errors.New("post type with this slug already exists")
	// ErrPostTypeReserved is returned when creating a post type whose slug is
	// reserved (a built-in or a platform route name)
	ErrPostTypeReserved = errors.New("post type slug is reserved")
	// ErrPostTypeReadOnly is returned when changing or deleting a post type
	// that was not created at runtime (built-in, config, or module types are
	// defined by code and config, never edited in place)
	ErrPostTypeReadOnly = errors.New("post type is read-only")
	// ErrPostTypeHasContent is returned when deleting a post type that still
	// has content, or removing or retyping a field that still holds values;
	// the error carries the affected count (see HasContentError)
	ErrPostTypeHasContent = errors.New("post type still has content")
	// ErrPostTypeRuntimeDisabled is returned when a runtime change is
	// attempted on a service built without a repository (the default
	// in-memory registry)
	ErrPostTypeRuntimeDisabled = errors.New("runtime post types are not enabled")
	// ErrPostTypeReferenced is returned when deleting a post type that
	// site configuration still names (a [[role]] entry's post_types or
	// [reactions] post_types): deleting it would make the next start
	// fatal, because both blocks fail closed on an unknown slug. The
	// error carries the referring blocks (see ReferencedError).
	ErrPostTypeReferenced = errors.New("post type is referenced by configuration")
	// ErrPostTypeChanged is returned when a runtime update was planned
	// against one definition but another update committed before this
	// one took the write lock, so the field-value counts it guard-checked
	// no longer describe the definition it would replace. The caller
	// re-reads the type and retries against the fresh definition.
	ErrPostTypeChanged = errors.New("post type changed since it was read")
	// ErrPostTypeCountUnavailable is returned when counting the content
	// (or field values) a runtime change must guard against failed —
	// for example the scan timed out on a very large type. The change
	// is refused; retrying once the count succeeds is safe.
	ErrPostTypeCountUnavailable = errors.New("counting post type content failed")
	// ErrTooManyPostTypes is returned when creating a post type past the
	// runtime custom-type cap
	ErrTooManyPostTypes = errors.New("too many custom post types")
	// ErrTooManyRuntimePostTypeFields is returned when a runtime-managed
	// post type declares more than the runtime field cap (tighter than
	// the registry-wide ErrTooManyPostTypeFields cap)
	ErrTooManyRuntimePostTypeFields = errors.New("post type must declare at most 40 fields")
)

// SupportedFeatures returns the list of valid feature names
var SupportedFeatures = []string{
	"title",
	"content",
	"tags",
	"featured_image",
	"excerpt",
}

// GetSupportedFeatures returns a copy of the supported features list
func GetSupportedFeatures() []string {
	features := make([]string, len(SupportedFeatures))
	copy(features, SupportedFeatures)
	return features
}

// UserFields holds global custom and system fields for user profiles
type UserFields struct {
	Fields       []customfield.FieldSchema `json:"fields,omitempty" toml:"fields,omitempty"`
	SystemFields []customfield.FieldSchema `json:"systemFields,omitempty" toml:"system_fields,omitempty"`
}

func (uf UserFields) Validate() error {
	if err := customfield.ValidateFields(uf.Fields); err != nil {
		return err
	}
	if err := customfield.ValidateFields(uf.SystemFields); err != nil {
		return err
	}
	return nil
}

// PostTypeSource names where a post type definition came from. Only
// runtime types may be changed or deleted at runtime; every other source
// is read-only through the runtime API.
type PostTypeSource string

const (
	// SourceBuiltin marks the post/page/media/comment definitions the
	// registry seeds itself.
	SourceBuiltin PostTypeSource = "builtin"
	// SourceConfig marks types loaded from the site's config file.
	SourceConfig PostTypeSource = "config"
	// SourceModule marks types registered by module code.
	SourceModule PostTypeSource = "module"
	// SourceRuntime marks types created at runtime and persisted in the
	// post_types table.
	SourceRuntime PostTypeSource = "runtime"
)

// HasContentError reports a refused runtime change because content still
// depends on the type (or on one field of it). It matches
// ErrPostTypeHasContent with errors.Is and carries the affected count.
type HasContentError struct {
	// Slug is the post type the change targeted.
	Slug string
	// Field is the field whose removal or retype was refused; empty when
	// the whole type still has content.
	Field string
	// Count is how many content items are affected.
	Count int
}

// Error returns the refusal reason.
func (e *HasContentError) Error() string {
	if e.Field != "" {
		return "post type " + e.Slug + " field " + e.Field + " still has values on " + strconv.Itoa(e.Count) + " item(s)"
	}
	return "post type " + e.Slug + " still has " + strconv.Itoa(e.Count) + " item(s)"
}

// Is reports whether the target is ErrPostTypeHasContent.
func (e *HasContentError) Is(target error) bool {
	return target == ErrPostTypeHasContent
}

// ReferencedError reports a refused runtime delete because site
// configuration still names the type. It matches ErrPostTypeReferenced
// with errors.Is and carries the referring blocks.
type ReferencedError struct {
	// Slug is the post type the delete targeted.
	Slug string
	// References names the configuration blocks still referencing the
	// slug (for example `[[role]] "Journalist"` or `[reactions]`).
	References []string
}

// Error returns the refusal reason.
func (e *ReferencedError) Error() string {
	return "post type " + e.Slug + " is referenced by " + strings.Join(e.References, ", ") + "; remove those references from config.toml before deleting it"
}

// Is reports whether the target is ErrPostTypeReferenced.
func (e *ReferencedError) Is(target error) bool {
	return target == ErrPostTypeReferenced
}

// PostType represents a custom post type configuration
type PostType struct {
	Name          string                    `json:"name" toml:"name"`
	Slug          string                    `json:"slug" toml:"slug"`
	Description   string                    `json:"description,omitempty" toml:"description,omitempty"`
	NameID        string                    `json:"name_id,omitempty" toml:"name_id,omitempty"`
	DescriptionID string                    `json:"description_id,omitempty" toml:"description_id,omitempty"`
	Supports      []string                  `json:"supports" toml:"supports"`
	Fields        []customfield.FieldSchema `json:"fields,omitempty" toml:"fields,omitempty"`
	SystemFields  []customfield.FieldSchema `json:"systemFields,omitempty" toml:"system_fields,omitempty"`
	// Source records where this definition came from (builtin, config,
	// module, or runtime). It is set by the registry, never by callers of
	// the runtime API.
	Source PostTypeSource `json:"source,omitempty" toml:"source,omitempty"`
	// Hidden hides the post type from the admin panel and the public post-type
	// API. The type stays fully registered (content validation, templates, and
	// the WordPress importer still resolve it) — hiding is presentation only.
	// Built-in types other than "post" (i.e. page, media, comment) cannot be
	// hidden; setting hidden=true on them is rejected at startup.
	Hidden bool `json:"hidden,omitempty" toml:"hidden,omitempty"`
}

const (
	// maxPostTypeDescriptionRunes caps the optional post type description,
	// matching the Indonesian description cap.
	maxPostTypeDescriptionRunes = 500
	// maxPostTypeFields caps the combined custom and system field count per
	// post type so one definition cannot bloat every render.
	maxPostTypeFields = 100
	// maxRuntimePostTypes caps the custom (non-built-in) post types a site
	// may register, so one registry cannot bloat every render.
	maxRuntimePostTypes = 30
	// maxRuntimeFields caps the combined fields on a runtime-managed post
	// type, tighter than the registry-wide cap.
	maxRuntimeFields = 40
)

// Validate validates the entire PostType struct
func Validate(pt PostType) error {
	if err := ValidateName(pt.Name); err != nil {
		return err
	}

	if err := ValidateSlug(pt.Slug); err != nil {
		return err
	}

	if err := ValidateDescription(pt.Description); err != nil {
		return err
	}

	if err := ValidateFieldCount(pt.Fields, pt.SystemFields); err != nil {
		return err
	}

	if err := ValidateSupports(pt.Supports); err != nil {
		return err
	}

	if err := ValidateNameID(pt.NameID); err != nil {
		return err
	}

	if err := ValidateDescriptionID(pt.DescriptionID); err != nil {
		return err
	}

	if err := customfield.ValidateFields(pt.Fields); err != nil {
		return err
	}

	if err := customfield.ValidateFields(pt.SystemFields); err != nil {
		return err
	}

	return nil
}

// ValidateName validates the post type name field
func ValidateName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" || utf8.RuneCountInString(name) > 200 {
		return ErrInvalidPostTypeName
	}
	return nil
}

// ValidateSlug validates the post type slug field
func ValidateSlug(slug string) error {
	slug = strings.TrimSpace(slug)
	if slug == "" || utf8.RuneCountInString(slug) > 200 {
		return ErrInvalidPostTypeSlug
	}

	// Check for invalid characters
	for _, r := range slug {
		if !unicode.IsLower(r) && !unicode.IsDigit(r) && r != '-' && r != '_' {
			return ErrInvalidPostTypeSlug
		}
	}

	// Slug cannot start or end with a hyphen
	if strings.HasPrefix(slug, "-") || strings.HasSuffix(slug, "-") {
		return ErrInvalidPostTypeSlug
	}

	// Slug cannot have consecutive hyphens
	if strings.Contains(slug, "--") {
		return ErrInvalidPostTypeSlug
	}

	return nil
}

// ValidateSupports validates the supports array
func ValidateSupports(supports []string) error {
	if len(supports) == 0 {
		return ErrInvalidSupports
	}

	featureMap := make(map[string]bool)
	for _, f := range SupportedFeatures {
		featureMap[f] = true
	}

	for _, support := range supports {
		if !featureMap[support] {
			return ErrInvalidSupports
		}
	}

	return nil
}

// ValidateDescription validates the optional post type description. Empty is
// allowed; when set it must be at most 500 characters.
func ValidateDescription(description string) error {
	trimmed := strings.TrimSpace(description)
	if trimmed == "" {
		return nil
	}
	if utf8.RuneCountInString(trimmed) > maxPostTypeDescriptionRunes {
		return ErrInvalidPostTypeDescription
	}
	return nil
}

// ValidateFieldCount caps the combined custom and system field count per
// post type so one definition cannot bloat every render.
func ValidateFieldCount(fields []customfield.FieldSchema, systemFields []customfield.FieldSchema) error {
	if len(fields)+len(systemFields) > maxPostTypeFields {
		return ErrTooManyPostTypeFields
	}
	return nil
}

// ValidateNameID validates the optional Indonesian name override. Empty is
// allowed (falls back to Name); when set it must be 1-200 characters.
func ValidateNameID(nameID string) error {
	trimmed := strings.TrimSpace(nameID)
	if trimmed == "" {
		return nil
	}
	if utf8.RuneCountInString(trimmed) > 200 {
		return ErrInvalidPostTypeNameID
	}
	return nil
}

// ValidateDescriptionID validates the optional Indonesian description override.
// Empty is allowed (falls back to Description); when set it must be at most
// 500 characters.
func ValidateDescriptionID(descriptionID string) error {
	trimmed := strings.TrimSpace(descriptionID)
	if trimmed == "" {
		return nil
	}
	if utf8.RuneCountInString(trimmed) > 500 {
		return ErrInvalidPostTypeDescriptionID
	}
	return nil
}
