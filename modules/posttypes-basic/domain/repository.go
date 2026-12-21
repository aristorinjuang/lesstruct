package posttype

// PostTypeRepository persists runtime-managed post types. The store
// adapter implements it over SQL; the in-memory registry only ever holds
// what the repository returned through List plus what Create, Update, and
// Delete wrote through Save and Delete.
type PostTypeRepository interface {
	// List returns every stored (runtime) post type.
	List() ([]PostType, error)
	// Save inserts or replaces one stored post type.
	Save(pt PostType) error
	// Delete removes one stored post type by slug.
	Delete(slug string) error
}

// ReferenceChecker reports which configuration blocks still name a post
// type slug (for example a [[role]] entry's post_types or the [reactions]
// block's post_types). The edition builds it from the site configuration
// loaded at startup. Delete refuses a slug with references, because the
// next start would fail closed on the unknown slug. A nil checker skips
// the guard, which only editions without those blocks should do.
type ReferenceChecker func(slug string) ([]string, error)

// ContentCounter counts stored content by post type. The edition adapts
// the content service (and, for field values, the content rows) to it;
// a nil counter skips the content guards, which only editions that wire
// a repository should do.
type ContentCounter interface {
	// CountByPostType returns how many content items carry the slug.
	CountByPostType(slug string) (int, error)
	// CountFieldValues returns, in one scan of the slug's content, how
	// many items hold a non-empty value for each field, keyed by field
	// slug. Fields with no values are absent (zero).
	CountFieldValues(slug string) (map[string]int, error)
}
