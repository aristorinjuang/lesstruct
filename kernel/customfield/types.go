package customfield

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// PostScriptSlug is the reserved custom-field slug rendering verbatim at
// post end.
const PostScriptSlug = "post_script"

var (
	ErrFieldNameRequired  = errors.New("field name is required and must be between 1 and 200 characters")
	ErrFieldSlugInvalid   = errors.New("field slug must be between 1 and 200 characters and contain only lowercase letters, numbers, and underscores")
	ErrFieldTypeInvalid   = errors.New("field type must be one of: text, textarea, number, date, datetime, email, url, select, checkbox, multiselect, list, gallery")
	ErrSelectRequiresOpts = errors.New("select fields require an options list")
	ErrSelectEmptyOption  = errors.New("select field options must not contain empty or blank strings")
	ErrNumberMinGTMax         = errors.New("min cannot be greater than max")
	ErrNumberRangeInvalidType = errors.New("min and max are only valid for number fields")
	ErrMaxLengthInvalid   = errors.New("max_length must be greater than 0 and is only valid for text, textarea, and list fields")
	ErrMaxItemsInvalid    = errors.New("max_items must be greater than 0 and is only valid for list and gallery fields")
	ErrDuplicateFieldSlug = errors.New("duplicate field slug")

	slugPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

	validFieldTypes = map[FieldType]bool{
		FieldTypeText:       true,
		FieldTypeTextarea:   true,
		FieldTypeNumber:     true,
		FieldTypeDate:       true,
		FieldTypeDatetime:   true,
		FieldTypeEmail:      true,
		FieldTypeUrl:        true,
		FieldTypeSelect:     true,
		FieldTypeCheckbox:   true,
		FieldTypeMultiselect: true,
		FieldTypeList:       true,
		FieldTypeGallery:    true,
	}
)

// FieldType names a custom-field value kind.
type FieldType string

const (
	FieldTypeText     FieldType = "text"
	FieldTypeTextarea FieldType = "textarea"
	FieldTypeNumber   FieldType = "number"
	FieldTypeDate     FieldType = "date"
	FieldTypeDatetime FieldType = "datetime"
	FieldTypeEmail    FieldType = "email"
	FieldTypeUrl      FieldType = "url"
	FieldTypeSelect   FieldType = "select"
	FieldTypeCheckbox FieldType = "checkbox"
	// FieldTypeMultiselect is an ordered array of strings drawn from the
	// configured options — the many-values sibling of select.
	FieldTypeMultiselect FieldType = "multiselect"
	// FieldTypeList is an ordered array of free-form strings (specs,
	// ingredients, step lists) — the general-purpose string array.
	FieldTypeList FieldType = "list"
	// FieldTypeGallery is an ordered array of media items ({url, alt}) —
	// references into the media library rendered as a captioned image
	// collection.
	FieldTypeGallery FieldType = "gallery"
)

// FieldSchema describes one custom field: identity, type, and constraints.
type FieldSchema struct {
	Name      string    `json:"name" toml:"name"`
	Slug      string    `json:"slug" toml:"slug"`
	Type      FieldType `json:"type" toml:"type"`
	Required  bool      `json:"required,omitempty" toml:"required,omitempty"`
	Options   []string  `json:"options,omitempty" toml:"options,omitempty"`
	Min       *float64  `json:"min,omitempty" toml:"min,omitempty"`
	Max       *float64  `json:"max,omitempty" toml:"max,omitempty"`
	MaxLength *int      `json:"maxLength,omitempty" toml:"max_length,omitempty"`
	MaxItems  *int      `json:"maxItems,omitempty" toml:"max_items,omitempty"`
}

// ValidateField checks one field schema: name, slug, type, options, range,
// length, and item-count constraints.
func ValidateField(f FieldSchema) error {
	if err := ValidateFieldName(f.Name); err != nil {
		return err
	}

	if err := ValidateFieldSlug(f.Slug); err != nil {
		return err
	}

	if err := ValidateFieldType(f.Type); err != nil {
		return err
	}

	if err := ValidateSelectOptions(f.Type, f.Options); err != nil {
		return err
	}

	if err := ValidateNumberRange(f.Type, f.Min, f.Max); err != nil {
		return err
	}

	if err := ValidateMaxLength(f.Type, f.MaxLength); err != nil {
		return err
	}

	if err := ValidateMaxItems(f.Type, f.MaxItems); err != nil {
		return err
	}

	return nil
}

// ValidateFields checks every schema and rejects duplicate slugs.
func ValidateFields(fields []FieldSchema) error {
	seen := make(map[string]bool, len(fields))
	for _, f := range fields {
		if err := ValidateField(f); err != nil {
			return fmt.Errorf("field %q: %w", f.Slug, err)
		}

		if seen[f.Slug] {
			return fmt.Errorf("field %q: %w", f.Slug, ErrDuplicateFieldSlug)
		}
		seen[f.Slug] = true
	}
	return nil
}

// ValidateFieldName requires a non-blank name within length limits.
func ValidateFieldName(name string) error {
	trimmed := strings.TrimSpace(name)
	if utf8.RuneCountInString(trimmed) == 0 || utf8.RuneCountInString(trimmed) > 200 {
		return ErrFieldNameRequired
	}
	return nil
}

// ValidateFieldSlug requires a lowercase snake_case slug within limits.
func ValidateFieldSlug(slug string) error {
	if utf8.RuneCountInString(slug) == 0 || utf8.RuneCountInString(slug) > 200 {
		return ErrFieldSlugInvalid
	}

	if !slugPattern.MatchString(slug) {
		return ErrFieldSlugInvalid
	}

	return nil
}

// ValidateFieldType rejects unknown field types.
func ValidateFieldType(t FieldType) error {
	if !validFieldTypes[t] {
		return ErrFieldTypeInvalid
	}
	return nil
}

// ValidateSelectOptions requires non-blank options for select and
// multiselect fields; other types ignore options.
func ValidateSelectOptions(t FieldType, options []string) error {
	if (t == FieldTypeSelect || t == FieldTypeMultiselect) && len(options) == 0 {
		return ErrSelectRequiresOpts
	}

	if t == FieldTypeSelect || t == FieldTypeMultiselect {
		for _, opt := range options {
			if strings.TrimSpace(opt) == "" {
				return ErrSelectEmptyOption
			}
		}
	}

	return nil
}

// ValidateNumberRange rejects min > max on number fields and any bound on
// other types; absent bounds pass.
func ValidateNumberRange(t FieldType, min, max *float64) error {
	if t != FieldTypeNumber {
		if min != nil || max != nil {
			return ErrNumberRangeInvalidType
		}
		return nil
	}

	if min != nil && max != nil && *min > *max {
		return ErrNumberMinGTMax
	}
	return nil
}

// ValidateMaxLength allows max_length on text and textarea fields (the whole
// value) and on list fields (per item); other types reject it.
func ValidateMaxLength(t FieldType, maxLength *int) error {
	if maxLength == nil {
		return nil
	}

	if t != FieldTypeText && t != FieldTypeTextarea && t != FieldTypeList {
		return ErrMaxLengthInvalid
	}

	if *maxLength <= 0 {
		return ErrMaxLengthInvalid
	}
	return nil
}

// ValidateMaxItems allows max_items on list and gallery fields only, and
// requires a positive value when present.
func ValidateMaxItems(t FieldType, maxItems *int) error {
	if maxItems == nil {
		return nil
	}

	if t != FieldTypeList && t != FieldTypeGallery {
		return ErrMaxItemsInvalid
	}

	if *maxItems <= 0 {
		return ErrMaxItemsInvalid
	}
	return nil
}
