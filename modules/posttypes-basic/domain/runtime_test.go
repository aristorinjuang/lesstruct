package posttype_test

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aristorinjuang/lesstruct/kernel/customfield"
	posttype "github.com/aristorinjuang/lesstruct/modules/posttypes-basic/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errStubBoom = errors.New("boom")

// stubRepository is an in-memory PostTypeRepository for the runtime tests.
type stubRepository struct {
	rows      map[string]posttype.PostType
	listErr   error
	saveErr   error
	deleteErr error
}

func newStubRepository() *stubRepository {
	return &stubRepository{rows: map[string]posttype.PostType{}}
}

func (s *stubRepository) List() ([]posttype.PostType, error) {
	if s.listErr != nil {
		return nil, s.listErr
	}
	out := make([]posttype.PostType, 0, len(s.rows))
	for _, pt := range s.rows {
		out = append(out, pt)
	}
	return out, nil
}

func (s *stubRepository) Save(pt posttype.PostType) error {
	if s.saveErr != nil {
		return s.saveErr
	}
	s.rows[pt.Slug] = pt
	return nil
}

func (s *stubRepository) Delete(slug string) error {
	if s.deleteErr != nil {
		return s.deleteErr
	}
	delete(s.rows, slug)
	return nil
}

// stubCounter is an in-memory ContentCounter for the runtime tests.
// onCount and onCountFieldValues run once, inside the count the service
// takes with no lock held, so a test can delete the type in that window.
// nilFieldCounts makes CountFieldValues return a nil map, standing in
// for the skipped scan a rename-only update carries into the write lock.
type stubCounter struct {
	counts             map[string]int
	fieldCounts        map[string]int
	countErr           error
	fieldErr           error
	nilFieldCounts     bool
	onCount            func()
	onCountFieldValues func()
}

func newStubCounter() *stubCounter {
	return &stubCounter{
		counts:      map[string]int{},
		fieldCounts: map[string]int{},
	}
}

func (c *stubCounter) CountByPostType(slug string) (int, error) {
	if c.countErr != nil {
		return 0, c.countErr
	}
	count := c.counts[slug]
	if c.onCount != nil {
		hook := c.onCount
		c.onCount = nil
		hook()
	}
	return count, nil
}

func (c *stubCounter) CountFieldValues(slug string) (map[string]int, error) {
	if c.fieldErr != nil {
		return nil, c.fieldErr
	}
	counts := map[string]int{}
	for key, count := range c.fieldCounts {
		if field, ok := strings.CutPrefix(key, slug+"\x00"); ok {
			counts[field] = count
		}
	}
	if c.onCountFieldValues != nil {
		hook := c.onCountFieldValues
		c.onCountFieldValues = nil
		hook()
	}
	if c.nilFieldCounts {
		return nil, nil
	}
	return counts, nil
}

// stubLogger captures error lines for the LoadStored logging test.
type stubLogger struct {
	errors []string
}

func (l *stubLogger) Info(_ string, _ ...any) {}

func (l *stubLogger) Error(format string, args ...any) {
	l.errors = append(l.errors, fmt.Sprintf(format, args...))
}

func textField(name string, slug string) customfield.FieldSchema {
	return customfield.FieldSchema{
		Name: name,
		Slug: slug,
		Type: customfield.FieldTypeText,
	}
}

// validType builds one valid post type definition for slug.
func validType(slug string) posttype.PostType {
	return posttype.PostType{
		Name:     "Type " + slug,
		Slug:     slug,
		Supports: []string{"title", "content"},
		Fields: []customfield.FieldSchema{
			textField("Price", "price"),
		},
	}
}

// manyFields builds n valid text fields with distinct slugs.
func manyFields(n int) []customfield.FieldSchema {
	fields := make([]customfield.FieldSchema, 0, n)
	for i := range n {
		fields = append(fields, textField(
			fmt.Sprintf("Field %d", i),
			fmt.Sprintf("field_%d", i),
		))
	}
	return fields
}

// runtimeService builds a service with runtime types on, plus its stubs.
func runtimeService() (*posttype.Service, *stubRepository, *stubCounter) {
	repo := newStubRepository()
	counter := newStubCounter()
	service := posttype.NewService(
		posttype.WithRepository(repo),
		posttype.WithContentCounter(counter),
	)
	return service, repo, counter
}

// seedRuntime creates one stored runtime type through the service.
func seedRuntime(t *testing.T, service *posttype.Service, pt posttype.PostType) posttype.PostType {
	t.Helper()
	created, err := service.Create(pt)
	require.NoError(t, err)
	return created
}

func TestService_Create(t *testing.T) {
	tests := []struct {
		name       string
		pt         posttype.PostType
		existing   bool
		saveErr    error
		wantErr    error
		wantStored bool
	}{
		{
			name:       "success - persists then registers as runtime",
			pt:         validType("recipe"),
			wantStored: true,
		},
		{
			name:    "error - reserved built-in slug",
			pt:      validType("post"),
			wantErr: posttype.ErrPostTypeReserved,
		},
		{
			name:    "error - reserved platform slug",
			pt:      validType("api"),
			wantErr: posttype.ErrPostTypeReserved,
		},
		{
			name:    "error - reserved public route slug search",
			pt:      validType("search"),
			wantErr: posttype.ErrPostTypeReserved,
		},
		{
			name:    "error - reserved public route slug archive",
			pt:      validType("archive"),
			wantErr: posttype.ErrPostTypeReserved,
		},
		{
			name:    "error - reserved public route slug authors",
			pt:      validType("authors"),
			wantErr: posttype.ErrPostTypeReserved,
		},
		{
			name:    "error - reserved public route slug tags",
			pt:      validType("tags"),
			wantErr: posttype.ErrPostTypeReserved,
		},
		{
			name:     "error - slug already registered",
			pt:       validType("recipe"),
			existing: true,
			wantErr:  posttype.ErrPostTypeExists,
		},
		{
			name: "error - invalid name",
			pt: func() posttype.PostType {
				pt := validType("recipe")
				pt.Name = ""
				return pt
			}(),
			wantErr: posttype.ErrInvalidPostTypeName,
		},
		{
			name: "error - invalid field type",
			pt: func() posttype.PostType {
				pt := validType("recipe")
				pt.Fields = []customfield.FieldSchema{
					{Name: "Bad", Slug: "bad", Type: customfield.FieldType("nope")},
				}
				return pt
			}(),
			wantErr: customfield.ErrFieldTypeInvalid,
		},
		{
			name: "error - field slug declared in both fields and system fields",
			pt: func() posttype.PostType {
				pt := validType("recipe")
				pt.SystemFields = []customfield.FieldSchema{
					textField("Price", "price"),
				}
				return pt
			}(),
			wantErr: customfield.ErrDuplicateFieldSlug,
		},
		{
			name: "error - more than 40 fields",
			pt: func() posttype.PostType {
				pt := validType("recipe")
				pt.Fields = manyFields(41)
				return pt
			}(),
			wantErr: posttype.ErrTooManyRuntimePostTypeFields,
		},
		{
			name:    "error - save failure leaves nothing registered",
			pt:      validType("recipe"),
			saveErr: errStubBoom,
			wantErr: errStubBoom,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, repo, _ := runtimeService()
			if tt.existing {
				require.NoError(t, service.Register(validType("recipe")))
			}
			if tt.saveErr != nil {
				repo.saveErr = tt.saveErr
			}

			created, err := service.Create(tt.pt)

			if tt.wantErr != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tt.wantErr)
				_, getErr := service.GetBySlug(tt.pt.Slug)
				if !tt.existing && tt.pt.Slug != "post" {
					assert.ErrorIs(t, getErr, posttype.ErrPostTypeNotFound)
				}
				_, stored := repo.rows[tt.pt.Slug]
				assert.False(t, stored, "failed create must not persist")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, posttype.SourceRuntime, created.Source)
			stored, ok := repo.rows[tt.pt.Slug]
			require.True(t, ok, "successful create must persist")
			assert.Equal(t, created, stored)
			got, getErr := service.GetBySlug(tt.pt.Slug)
			require.NoError(t, getErr)
			assert.Equal(t, created, got)
		})
	}
}

func TestService_CreateWithoutRepository(t *testing.T) {
	tests := []struct {
		name    string
		pt      posttype.PostType
		wantErr error
	}{
		{
			name:    "error - runtime types off",
			pt:      validType("recipe"),
			wantErr: posttype.ErrPostTypeRuntimeDisabled,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := posttype.NewService()

			_, err := service.Create(tt.pt)

			require.Error(t, err)
			assert.ErrorIs(t, err, tt.wantErr)
			_, getErr := service.GetBySlug(tt.pt.Slug)
			assert.ErrorIs(t, getErr, posttype.ErrPostTypeNotFound)
		})
	}
}

func TestService_CreateTooManyCustomTypes(t *testing.T) {
	tests := []struct {
		name        string
		preRegister int
		wantErr     error
	}{
		{
			name:        "success - 29 existing customs leaves room for one more",
			preRegister: 29,
		},
		{
			name:        "error - 30 existing customs refuses the next",
			preRegister: 30,
			wantErr:     posttype.ErrTooManyPostTypes,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, _, _ := runtimeService()
			for i := range tt.preRegister {
				require.NoError(t, service.Register(validType(fmt.Sprintf("custom_%d", i))))
			}

			_, err := service.Create(validType("one-more"))

			if tt.wantErr != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

// recipeType is the stored runtime type the update tests start from.
func recipeType() posttype.PostType {
	pt := validType("recipe")
	pt.Fields = []customfield.FieldSchema{
		textField("Price", "price"),
		{Name: "Servings", Slug: "servings", Type: customfield.FieldTypeNumber},
	}
	pt.SystemFields = []customfield.FieldSchema{
		textField("Internal note", "internal_note"),
	}
	return pt
}

func TestService_Update(t *testing.T) {
	tests := []struct {
		name        string
		mutate      func(pt *posttype.PostType)
		fieldCounts map[string]int
		fieldErr    error
		saveErr     error
		wantErr     error
		wantFields  int
	}{
		{
			name: "success - relabelled field",
			mutate: func(pt *posttype.PostType) {
				pt.Fields[0].Name = "Cost"
			},
			wantFields: 2,
		},
		{
			name: "success - rename and relabel skip the field scan",
			mutate: func(pt *posttype.PostType) {
				pt.Name = "Recipe Box"
				pt.Fields[0].Name = "Cost"
			},
			fieldErr:   errStubBoom,
			wantFields: 2,
		},
		{
			name: "success - added field",
			mutate: func(pt *posttype.PostType) {
				pt.Fields = append(pt.Fields, textField("Story", "story"))
			},
			wantFields: 3,
		},
		{
			name: "success - removed field without values",
			mutate: func(pt *posttype.PostType) {
				pt.Fields = pt.Fields[:1]
			},
			wantFields: 1,
		},
		{
			name: "error - removed field still has values",
			mutate: func(pt *posttype.PostType) {
				pt.Fields = pt.Fields[:1]
			},
			fieldCounts: map[string]int{"servings": 3},
			wantErr:     posttype.ErrPostTypeHasContent,
		},
		{
			name: "error - field type changed while it has values",
			mutate: func(pt *posttype.PostType) {
				pt.Fields[0].Type = customfield.FieldTypeTextarea
			},
			fieldCounts: map[string]int{"price": 2},
			wantErr:     posttype.ErrPostTypeHasContent,
		},
		{
			name: "success - field type changed without values",
			mutate: func(pt *posttype.PostType) {
				pt.Fields[0].Type = customfield.FieldTypeTextarea
			},
			wantFields: 2,
		},
		{
			name: "error - slug cannot change",
			mutate: func(pt *posttype.PostType) {
				pt.Slug = "other"
			},
			wantErr: posttype.ErrInvalidPostTypeSlug,
		},
		{
			name: "error - invalid definition",
			mutate: func(pt *posttype.PostType) {
				pt.Name = ""
			},
			wantErr: posttype.ErrInvalidPostTypeName,
		},
		{
			name: "error - field slug declared in both fields and system fields",
			mutate: func(pt *posttype.PostType) {
				pt.SystemFields = []customfield.FieldSchema{
					textField("Price", "price"),
				}
			},
			wantErr: customfield.ErrDuplicateFieldSlug,
		},
		{
			name: "error - more than 40 fields",
			mutate: func(pt *posttype.PostType) {
				pt.Fields = manyFields(41)
				pt.SystemFields = nil
			},
			wantErr: posttype.ErrTooManyRuntimePostTypeFields,
		},
		{
			name:    "error - save failure keeps the old definition",
			mutate:  func(pt *posttype.PostType) {},
			saveErr: errStubBoom,
			wantErr: errStubBoom,
		},
		{
			name: "error - counter failure refuses the update",
			mutate: func(pt *posttype.PostType) {
				pt.Fields = pt.Fields[:1]
			},
			fieldErr: errStubBoom,
			wantErr:  errStubBoom,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, repo, counter := runtimeService()
			seeded := seedRuntime(t, service, recipeType())
			for field, count := range tt.fieldCounts {
				counter.fieldCounts["recipe\x00"+field] = count
			}
			if tt.fieldErr != nil {
				counter.fieldErr = tt.fieldErr
			}
			if tt.saveErr != nil {
				repo.saveErr = tt.saveErr
			}

			pt := recipeType()
			tt.mutate(&pt)
			updated, err := service.Update("recipe", pt)

			if tt.wantErr != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tt.wantErr)
				current, getErr := service.GetBySlug("recipe")
				require.NoError(t, getErr)
				assert.Equal(t, seeded, current, "refused update must not change the registry")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantFields, len(updated.Fields))
			assert.Equal(t, posttype.SourceRuntime, updated.Source)
			assert.Equal(t, updated, repo.rows["recipe"])
		})
	}
}

func TestService_UpdateRefusals(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(service *posttype.Service)
		noRepo  bool
		slug    string
		wantErr error
	}{
		{
			name:    "error - unknown slug",
			slug:    "ghost",
			wantErr: posttype.ErrPostTypeNotFound,
		},
		{
			name:    "error - built-in is read-only",
			slug:    "post",
			wantErr: posttype.ErrPostTypeReadOnly,
		},
		{
			name: "error - module type is read-only",
			setup: func(service *posttype.Service) {
				require.NoError(t, service.Register(validType("recipe")))
			},
			slug:    "recipe",
			wantErr: posttype.ErrPostTypeReadOnly,
		},
		{
			name: "error - runtime types off",
			setup: func(service *posttype.Service) {
				pt := validType("recipe")
				pt.Source = posttype.SourceRuntime
				require.NoError(t, service.Register(pt))
			},
			noRepo:  true,
			slug:    "recipe",
			wantErr: posttype.ErrPostTypeRuntimeDisabled,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var service *posttype.Service
			if tt.noRepo {
				service = posttype.NewService()
			} else {
				service, _, _ = runtimeService()
			}
			if tt.setup != nil {
				tt.setup(service)
			}
			pt := validType(tt.slug)

			_, err := service.Update(tt.slug, pt)

			require.Error(t, err)
			assert.ErrorIs(t, err, tt.wantErr)
		})
	}
}

func TestService_UpdatePreservesSystemFields(t *testing.T) {
	tests := []struct {
		name     string
		mutate   func(pt *posttype.PostType)
		expected []customfield.FieldSchema
	}{
		{
			name: "success - omitted system fields are preserved",
			mutate: func(pt *posttype.PostType) {
				pt.SystemFields = nil
			},
			expected: []customfield.FieldSchema{textField("Internal note", "internal_note")},
		},
		{
			name: "success - explicit system fields replace",
			mutate: func(pt *posttype.PostType) {
				pt.SystemFields = []customfield.FieldSchema{}
			},
			expected: []customfield.FieldSchema{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, _, _ := runtimeService()
			seedRuntime(t, service, recipeType())

			pt := recipeType()
			tt.mutate(&pt)
			updated, err := service.Update("recipe", pt)

			require.NoError(t, err)
			assert.Equal(t, tt.expected, updated.SystemFields)
		})
	}
}

func TestService_UpdatePreservesFieldsWhenOmitted(t *testing.T) {
	tests := []struct {
		name     string
		mutate   func(pt *posttype.PostType)
		expected []customfield.FieldSchema
	}{
		{
			name: "success - omitted fields are preserved",
			mutate: func(pt *posttype.PostType) {
				pt.Fields = nil
			},
			expected: recipeType().Fields,
		},
		{
			name: "success - explicit empty fields replace",
			mutate: func(pt *posttype.PostType) {
				pt.Fields = []customfield.FieldSchema{}
			},
			expected: []customfield.FieldSchema{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, repo, _ := runtimeService()
			seedRuntime(t, service, recipeType())

			pt := recipeType()
			tt.mutate(&pt)
			updated, err := service.Update("recipe", pt)

			require.NoError(t, err)
			assert.Equal(t, tt.expected, updated.Fields)
			assert.Equal(t, updated, repo.rows["recipe"])
		})
	}
}

func TestService_UpdateWithoutCounter(t *testing.T) {
	tests := []struct {
		name       string
		wantFields int
	}{
		{
			name:       "success - field removal skips the value guard",
			wantFields: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newStubRepository()
			service := posttype.NewService(posttype.WithRepository(repo))
			seedRuntime(t, service, recipeType())

			pt := recipeType()
			pt.Fields = pt.Fields[:1]
			updated, err := service.Update("recipe", pt)

			require.NoError(t, err)
			assert.Len(t, updated.Fields, tt.wantFields)
		})
	}
}

func TestService_Delete(t *testing.T) {
	tests := []struct {
		name       string
		count      int
		countErr   error
		deleteErr  error
		wantErr    error
		references []string
		checkerErr error
	}{
		{
			name: "success - empty type is deleted",
		},
		{
			name:    "error - type still has content",
			count:   2,
			wantErr: posttype.ErrPostTypeHasContent,
		},
		{
			name:     "error - counter failure refuses the delete",
			countErr: errStubBoom,
			wantErr:  errStubBoom,
		},
		{
			name:      "error - store failure keeps the type registered",
			deleteErr: errStubBoom,
			wantErr:   errStubBoom,
		},
		{
			name:       "error - type still referenced by configuration",
			wantErr:    posttype.ErrPostTypeReferenced,
			references: []string{`[[role]] "Journalist"`, "[reactions]"},
		},
		{
			name:       "error - reference checker failure refuses the delete",
			wantErr:    errStubBoom,
			checkerErr: errStubBoom,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, repo, counter := runtimeService()
			posttype.WithReferenceChecker(func(string) ([]string, error) {
				return tt.references, tt.checkerErr
			})(service)
			seedRuntime(t, service, recipeType())
			counter.counts["recipe"] = tt.count
			counter.countErr = tt.countErr
			repo.deleteErr = tt.deleteErr

			err := service.Delete("recipe")

			if tt.wantErr != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tt.wantErr)
				if len(tt.references) > 0 {
					var referenced *posttype.ReferencedError
					require.ErrorAs(t, err, &referenced)
					assert.Equal(t, tt.references, referenced.References)
					assert.Contains(t, err.Error(), `[[role]] "Journalist"`)
					assert.Contains(t, err.Error(), "[reactions]")
				}
				_, getErr := service.GetBySlug("recipe")
				require.NoError(t, getErr, "refused delete must keep the type")
				return
			}
			require.NoError(t, err)
			_, getErr := service.GetBySlug("recipe")
			assert.ErrorIs(t, getErr, posttype.ErrPostTypeNotFound)
			_, stored := repo.rows["recipe"]
			assert.False(t, stored)
		})
	}
}

func TestService_DeleteRefusals(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(service *posttype.Service)
		noRepo  bool
		slug    string
		wantErr error
	}{
		{
			name:    "error - unknown slug",
			slug:    "ghost",
			wantErr: posttype.ErrPostTypeNotFound,
		},
		{
			name:    "error - built-in is read-only",
			slug:    "post",
			wantErr: posttype.ErrPostTypeReadOnly,
		},
		{
			name: "error - module type is read-only",
			setup: func(service *posttype.Service) {
				require.NoError(t, service.Register(validType("recipe")))
			},
			slug:    "recipe",
			wantErr: posttype.ErrPostTypeReadOnly,
		},
		{
			name: "error - runtime types off",
			setup: func(service *posttype.Service) {
				pt := validType("recipe")
				pt.Source = posttype.SourceRuntime
				require.NoError(t, service.Register(pt))
			},
			noRepo:  true,
			slug:    "recipe",
			wantErr: posttype.ErrPostTypeRuntimeDisabled,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var service *posttype.Service
			if tt.noRepo {
				service = posttype.NewService()
			} else {
				service, _, _ = runtimeService()
			}
			if tt.setup != nil {
				tt.setup(service)
			}

			err := service.Delete(tt.slug)

			require.Error(t, err)
			assert.ErrorIs(t, err, tt.wantErr)
		})
	}
}

func TestService_DeleteWithoutCounter(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name: "success - delete skips the content guard",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newStubRepository()
			service := posttype.NewService(posttype.WithRepository(repo))
			seedRuntime(t, service, recipeType())

			err := service.Delete("recipe")

			require.NoError(t, err)
			_, getErr := service.GetBySlug("recipe")
			assert.ErrorIs(t, getErr, posttype.ErrPostTypeNotFound)
		})
	}
}

// TestService_RuntimeRecheckAfterCount covers the second resolution under
// the lock: Update, ValidateUpdate and Delete count content with no lock
// held, so a type deleted in that window must refuse, not resurrect. The
// counter hook deletes the type synchronously inside the count, which is
// exactly the interleaving a concurrent Delete would produce.
func TestService_RuntimeRecheckAfterCount(t *testing.T) {
	tests := []struct {
		name    string
		hook    func(counter *stubCounter, service *posttype.Service)
		run     func(service *posttype.Service) error
		wantErr error
	}{
		{
			name: "error - update refuses a type deleted while fields were counted",
			hook: func(counter *stubCounter, service *posttype.Service) {
				counter.onCountFieldValues = func() {
					_ = service.Delete("recipe")
				}
			},
			run: func(service *posttype.Service) error {
				pt := recipeType()
				pt.Fields = pt.Fields[:1]
				_, err := service.Update("recipe", pt)
				return err
			},
			wantErr: posttype.ErrPostTypeNotFound,
		},
		{
			name: "error - validate update refuses a type deleted while fields were counted",
			hook: func(counter *stubCounter, service *posttype.Service) {
				counter.onCountFieldValues = func() {
					_ = service.Delete("recipe")
				}
			},
			run: func(service *posttype.Service) error {
				pt := recipeType()
				pt.Fields = pt.Fields[:1]
				return service.ValidateUpdate("recipe", pt)
			},
			wantErr: posttype.ErrPostTypeNotFound,
		},
		{
			name: "error - delete refuses a type deleted while content was counted",
			hook: func(counter *stubCounter, service *posttype.Service) {
				counter.onCount = func() {
					_ = service.Delete("recipe")
				}
			},
			run: func(service *posttype.Service) error {
				return service.Delete("recipe")
			},
			wantErr: posttype.ErrPostTypeNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, repo, counter := runtimeService()
			seedRuntime(t, service, recipeType())
			tt.hook(counter, service)

			err := tt.run(service)

			require.Error(t, err)
			assert.ErrorIs(t, err, tt.wantErr)
			_, getErr := service.GetBySlug("recipe")
			assert.ErrorIs(t, getErr, posttype.ErrPostTypeNotFound)
			_, stored := repo.rows["recipe"]
			assert.False(t, stored, "refused operation must not resurrect the deleted type")
		})
	}
}

func TestService_LoadStored(t *testing.T) {
	tests := []struct {
		name      string
		rows      map[string]posttype.PostType
		listErr   error
		wantLoad  int
		wantErr   bool
		wantNames map[string]string
	}{
		{
			name: "success - stored rows register as runtime",
			rows: map[string]posttype.PostType{
				"recipe":    validType("recipe"),
				"portfolio": validType("portfolio"),
			},
			wantLoad: 2,
			wantNames: map[string]string{
				"recipe":    "Type recipe",
				"portfolio": "Type portfolio",
			},
		},
		{
			name: "success - stored row wins over the config type",
			rows: map[string]posttype.PostType{
				"recipe": {
					Name:     "Stored Recipe",
					Slug:     "recipe",
					Supports: []string{"title"},
				},
			},
			wantLoad: 1,
			wantNames: map[string]string{
				"recipe": "Stored Recipe",
			},
		},
		{
			name: "success - built-in and reserved rows are skipped",
			rows: map[string]posttype.PostType{
				"post": validType("post"),
				"api":  validType("api"),
			},
			wantLoad: 0,
		},
		{
			name: "success - invalid and oversized rows are skipped",
			rows: map[string]posttype.PostType{
				"broken": {
					Name:     "",
					Slug:     "broken",
					Supports: []string{"title"},
				},
				"huge": {
					Name:     "Huge",
					Slug:     "huge",
					Supports: []string{"title"},
					Fields:   manyFields(41),
				},
			},
			wantLoad: 0,
		},
		{
			name:    "error - list failure",
			listErr: errStubBoom,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, repo, _ := runtimeService()
			require.NoError(t, service.Register(posttype.PostType{
				Name:     "Config Recipe",
				Slug:     "recipe",
				Supports: []string{"title"},
				Source:   posttype.SourceConfig,
			}))
			maps.Copy(repo.rows, tt.rows)
			repo.listErr = tt.listErr

			loaded, err := service.LoadStored()

			if tt.wantErr {
				require.Error(t, err)
				assert.ErrorIs(t, err, errStubBoom)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantLoad, loaded)
			for slug, name := range tt.wantNames {
				got, getErr := service.GetBySlug(slug)
				require.NoError(t, getErr)
				assert.Equal(t, name, got.Name)
				assert.Equal(t, posttype.SourceRuntime, got.Source)
			}
			// The config recipe the stored row replaced is gone as the
			// config definition; built-ins are untouched.
			builtin, getErr := service.GetBySlug("post")
			require.NoError(t, getErr)
			assert.Equal(t, "Post", builtin.Name)
			assert.Equal(t, posttype.SourceBuiltin, builtin.Source)
		})
	}
}

func TestService_LoadStoredWithoutRepository(t *testing.T) {
	tests := []struct {
		name     string
		wantLoad int
		wantErr  bool
	}{
		{
			name:     "success - nothing to load",
			wantLoad: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := posttype.NewService()

			loaded, err := service.LoadStored()

			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantLoad, loaded)
		})
	}
}

func TestService_LoadStoredLogsSkippedRows(t *testing.T) {
	tests := []struct {
		name    string
		rows    map[string]posttype.PostType
		wantLog []string
	}{
		{
			name: "skipped rows are logged with slug and reason",
			rows: map[string]posttype.PostType{
				"api": validType("api"),
				"broken": {
					Name:     "",
					Slug:     "broken",
					Supports: []string{"title"},
				},
				"huge": {
					Name:     "Huge",
					Slug:     "huge",
					Supports: []string{"title"},
					Fields:   manyFields(41),
				},
			},
			wantLog: []string{
				`skipping stored post type "api": reserved or built-in slug`,
				`skipping stored post type "broken":`,
				`skipping stored post type "huge": post type must declare at most 40 fields`,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := newStubRepository()
			logger := &stubLogger{}
			service := posttype.NewService(posttype.WithRepository(repo), posttype.WithLogger(logger))
			maps.Copy(repo.rows, tt.rows)

			loaded, err := service.LoadStored()

			require.NoError(t, err)
			assert.Equal(t, 0, loaded)
			joined := strings.Join(logger.errors, "\n")
			for _, want := range tt.wantLog {
				assert.Contains(t, joined, want)
			}
		})
	}
}

func TestService_CreateRefusesSkippedStoredSlug(t *testing.T) {
	tests := []struct {
		name string
		row  posttype.PostType
		slug string
	}{
		{
			name: "error - invalid skipped row refuses create and keeps the row",
			row: posttype.PostType{
				Name:     "",
				Slug:     "broken",
				Supports: []string{"title"},
			},
			slug: "broken",
		},
		{
			name: "error - oversized skipped row refuses create and keeps the row",
			row: posttype.PostType{
				Name:     "Huge",
				Slug:     "huge",
				Supports: []string{"title"},
				Fields:   manyFields(41),
			},
			slug: "huge",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, repo, _ := runtimeService()
			repo.rows[tt.slug] = tt.row

			loaded, err := service.LoadStored()

			require.NoError(t, err)
			assert.Equal(t, 0, loaded)
			_, err = service.Create(validType(tt.slug))
			require.Error(t, err)
			assert.ErrorIs(t, err, posttype.ErrPostTypeExists)
			assert.Equal(t, tt.row, repo.rows[tt.slug], "refused create must not overwrite the skipped stored row")
			_, getErr := service.GetBySlug(tt.slug)
			assert.ErrorIs(t, getErr, posttype.ErrPostTypeNotFound)
		})
	}
}

func TestService_DeleteSkippedStoredRow(t *testing.T) {
	tests := []struct {
		name        string
		row         posttype.PostType
		slug        string
		count       int
		references  []string
		deleteErr   error
		validate    bool
		wantErr     error
		wantRowKept bool
	}{
		{
			name: "success - invalid skipped row is deleted and its slug freed",
			row: posttype.PostType{
				Name:     "",
				Slug:     "broken",
				Supports: []string{"title"},
			},
			slug: "broken",
		},
		{
			name: "success - oversized skipped row is deleted",
			row: posttype.PostType{
				Name:     "Huge",
				Slug:     "huge",
				Supports: []string{"title"},
				Fields:   manyFields(41),
			},
			slug: "huge",
		},
		{
			name: "success - reserved skipped row is deleted",
			row:  validType("api"),
			slug: "api",
		},
		{
			name: "success - validate delete accepts an invalid skipped row and keeps it",
			row: posttype.PostType{
				Name:     "",
				Slug:     "broken",
				Supports: []string{"title"},
			},
			slug:        "broken",
			validate:    true,
			wantRowKept: true,
		},
		{
			name: "error - skipped row with content refuses delete and keeps the row",
			row: posttype.PostType{
				Name:     "",
				Slug:     "broken",
				Supports: []string{"title"},
			},
			slug:        "broken",
			count:       2,
			wantErr:     posttype.ErrPostTypeHasContent,
			wantRowKept: true,
		},
		{
			name: "error - skipped row still referenced refuses delete and keeps the row",
			row: posttype.PostType{
				Name:     "",
				Slug:     "broken",
				Supports: []string{"title"},
			},
			slug:        "broken",
			references:  []string{"[reactions]"},
			wantErr:     posttype.ErrPostTypeReferenced,
			wantRowKept: true,
		},
		{
			name: "error - store failure keeps the skipped row",
			row: posttype.PostType{
				Name:     "",
				Slug:     "broken",
				Supports: []string{"title"},
			},
			slug:        "broken",
			deleteErr:   errStubBoom,
			wantErr:     errStubBoom,
			wantRowKept: true,
		},
		{
			name: "error - validate delete refuses a skipped row with content and keeps it",
			row: posttype.PostType{
				Name:     "",
				Slug:     "broken",
				Supports: []string{"title"},
			},
			slug:        "broken",
			count:       1,
			validate:    true,
			wantErr:     posttype.ErrPostTypeHasContent,
			wantRowKept: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, repo, counter := runtimeService()
			posttype.WithReferenceChecker(func(string) ([]string, error) {
				return tt.references, nil
			})(service)
			repo.rows[tt.slug] = tt.row
			counter.counts[tt.slug] = tt.count
			repo.deleteErr = tt.deleteErr

			loaded, err := service.LoadStored()
			require.NoError(t, err)
			assert.Equal(t, 0, loaded)
			_, getErr := service.GetBySlug(tt.slug)
			assert.ErrorIs(t, getErr, posttype.ErrPostTypeNotFound)

			var runErr error
			if tt.validate {
				runErr = service.ValidateDelete(tt.slug)
			} else {
				runErr = service.Delete(tt.slug)
			}

			if tt.wantErr != nil {
				require.Error(t, runErr)
				assert.ErrorIs(t, runErr, tt.wantErr)
			} else {
				require.NoError(t, runErr)
			}

			_, kept := repo.rows[tt.slug]
			assert.Equal(t, tt.wantRowKept, kept)

			if tt.wantErr == nil && !tt.validate {
				if tt.slug == "api" {
					assert.ErrorIs(t, service.Delete(tt.slug), posttype.ErrPostTypeNotFound)
				} else {
					_, createErr := service.Create(validType(tt.slug))
					require.NoError(t, createErr, "deleting the skipped row must free its slug")
				}
				return
			}
			if tt.slug != "api" {
				_, createErr := service.Create(validType(tt.slug))
				require.Error(t, createErr)
				assert.ErrorIs(t, createErr, posttype.ErrPostTypeExists, "a kept skipped row must still refuse create")
			}
		})
	}
}

func TestService_ValidateRuntime(t *testing.T) {
	tests := []struct {
		name     string
		setup    func(service *posttype.Service, counter *stubCounter)
		validate func(service *posttype.Service) error
		wantErr  error
	}{
		{
			name: "success - create validates",
			validate: func(service *posttype.Service) error {
				return service.ValidateCreate(validType("recipe"))
			},
		},
		{
			name: "error - create refuses an existing slug",
			setup: func(service *posttype.Service, _ *stubCounter) {
				seedRuntime(t, service, recipeType())
			},
			validate: func(service *posttype.Service) error {
				return service.ValidateCreate(validType("recipe"))
			},
			wantErr: posttype.ErrPostTypeExists,
		},
		{
			name: "error - create refuses a reserved slug",
			validate: func(service *posttype.Service) error {
				return service.ValidateCreate(validType("admin"))
			},
			wantErr: posttype.ErrPostTypeReserved,
		},
		{
			name: "success - update validates",
			setup: func(service *posttype.Service, _ *stubCounter) {
				seedRuntime(t, service, recipeType())
			},
			validate: func(service *posttype.Service) error {
				return service.ValidateUpdate("recipe", recipeType())
			},
		},
		{
			name: "success - update validates with omitted system fields",
			setup: func(service *posttype.Service, _ *stubCounter) {
				seedRuntime(t, service, recipeType())
			},
			validate: func(service *posttype.Service) error {
				pt := recipeType()
				pt.SystemFields = nil
				return service.ValidateUpdate("recipe", pt)
			},
		},
		{
			name: "success - update validates with omitted fields",
			setup: func(service *posttype.Service, _ *stubCounter) {
				seedRuntime(t, service, recipeType())
			},
			validate: func(service *posttype.Service) error {
				pt := recipeType()
				pt.Fields = nil
				pt.SystemFields = nil
				return service.ValidateUpdate("recipe", pt)
			},
		},
		{
			name: "error - update refuses a field with values",
			setup: func(service *posttype.Service, counter *stubCounter) {
				seedRuntime(t, service, recipeType())
				counter.fieldCounts["recipe\x00price"] = 1
			},
			validate: func(service *posttype.Service) error {
				pt := recipeType()
				pt.Fields = pt.Fields[1:]
				return service.ValidateUpdate("recipe", pt)
			},
			wantErr: posttype.ErrPostTypeHasContent,
		},
		{
			name: "error - update refuses when field counting fails",
			setup: func(service *posttype.Service, counter *stubCounter) {
				seedRuntime(t, service, recipeType())
				counter.fieldErr = errStubBoom
			},
			validate: func(service *posttype.Service) error {
				pt := recipeType()
				pt.Fields = pt.Fields[:1]
				return service.ValidateUpdate("recipe", pt)
			},
			wantErr: errStubBoom,
		},
		{
			name: "success - update that removes or retypes nothing skips the field scan",
			setup: func(service *posttype.Service, counter *stubCounter) {
				seedRuntime(t, service, recipeType())
				counter.fieldErr = errStubBoom
				counter.fieldCounts["recipe\x00price"] = 3
			},
			validate: func(service *posttype.Service) error {
				pt := recipeType()
				pt.Name = "Recipe Box"
				pt.Fields[0].Name = "Cost"
				return service.ValidateUpdate("recipe", pt)
			},
		},
		{
			name: "error - update refuses a read-only type",
			validate: func(service *posttype.Service) error {
				return service.ValidateUpdate("page", validType("page"))
			},
			wantErr: posttype.ErrPostTypeReadOnly,
		},
		{
			name: "error - update refuses an unknown slug",
			validate: func(service *posttype.Service) error {
				return service.ValidateUpdate("ghost", validType("ghost"))
			},
			wantErr: posttype.ErrPostTypeNotFound,
		},
		{
			name: "error - update refuses a slug change",
			setup: func(service *posttype.Service, _ *stubCounter) {
				seedRuntime(t, service, recipeType())
			},
			validate: func(service *posttype.Service) error {
				return service.ValidateUpdate("recipe", validType("other"))
			},
			wantErr: posttype.ErrInvalidPostTypeSlug,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, _, counter := runtimeService()
			if tt.setup != nil {
				tt.setup(service, counter)
			}

			err := tt.validate(service)

			if tt.wantErr != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestService_ValidateRuntimeWithoutRepository(t *testing.T) {
	tests := []struct {
		name     string
		validate func(service *posttype.Service) error
		wantErr  error
	}{
		{
			name: "error - create validates as disabled",
			validate: func(service *posttype.Service) error {
				return service.ValidateCreate(validType("recipe"))
			},
			wantErr: posttype.ErrPostTypeRuntimeDisabled,
		},
		{
			name: "error - update validates as disabled",
			validate: func(service *posttype.Service) error {
				pt := validType("recipe")
				pt.Source = posttype.SourceRuntime
				require.NoError(t, service.Register(pt))
				return service.ValidateUpdate("recipe", validType("recipe"))
			},
			wantErr: posttype.ErrPostTypeRuntimeDisabled,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := posttype.NewService()

			err := tt.validate(service)

			require.Error(t, err)
			assert.ErrorIs(t, err, tt.wantErr)
		})
	}
}

func TestService_SourceAssignment(t *testing.T) {
	tests := []struct {
		name   string
		setup  func(service *posttype.Service)
		slug   string
		expect posttype.PostTypeSource
	}{
		{
			name:   "built-ins are builtin",
			slug:   "post",
			expect: posttype.SourceBuiltin,
		},
		{
			name: "direct registration defaults to module",
			setup: func(service *posttype.Service) {
				require.NoError(t, service.Register(validType("recipe")))
			},
			slug:   "recipe",
			expect: posttype.SourceModule,
		},
		{
			name: "explicit source is preserved",
			setup: func(service *posttype.Service) {
				pt := validType("recipe")
				pt.Source = posttype.SourceConfig
				require.NoError(t, service.Register(pt))
			},
			slug:   "recipe",
			expect: posttype.SourceConfig,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := posttype.NewService()
			if tt.setup != nil {
				tt.setup(service)
			}

			got, err := service.GetBySlug(tt.slug)

			require.NoError(t, err)
			assert.Equal(t, tt.expect, got.Source)
		})
	}
}

func TestService_LoadConfigMarksSourceConfig(t *testing.T) {
	tests := []struct {
		name    string
		slug    string
		expect  posttype.PostTypeSource
		content string
	}{
		{
			name:    "config types carry the config source",
			slug:    "portfolio",
			expect:  posttype.SourceConfig,
			content: "[[post_type]]\nname = \"Portfolio\"\nslug = \"portfolio\"\nsupports = [\"title\"]\n",
		},
		{
			name:    "config source runtime is restamped to config",
			slug:    "portfolio",
			expect:  posttype.SourceConfig,
			content: "[[post_type]]\nname = \"Portfolio\"\nslug = \"portfolio\"\nsupports = [\"title\"]\nsource = \"runtime\"\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			configFile := filepath.Join(t.TempDir(), "post-types.toml")
			require.NoError(t, os.WriteFile(configFile, []byte(tt.content), 0644))

			service := posttype.NewService()
			require.NoError(t, service.LoadConfigFromFile(configFile))

			got, err := service.GetBySlug(tt.slug)
			require.NoError(t, err)
			assert.Equal(t, tt.expect, got.Source)
			assert.ErrorIs(t, service.Delete(tt.slug), posttype.ErrPostTypeReadOnly)
		})
	}
}

func TestHasContentError(t *testing.T) {
	tests := []struct {
		name     string
		err      *posttype.HasContentError
		expected string
	}{
		{
			name:     "whole type",
			err:      &posttype.HasContentError{Slug: "recipe", Count: 4},
			expected: "post type recipe still has 4 item(s)",
		},
		{
			name:     "single field",
			err:      &posttype.HasContentError{Slug: "recipe", Field: "price", Count: 1},
			expected: "post type recipe field price still has values on 1 item(s)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.err.Error())
			assert.ErrorIs(t, tt.err, posttype.ErrPostTypeHasContent)
			assert.NotErrorIs(t, tt.err, posttype.ErrPostTypeNotFound)
		})
	}
}

func TestReferencedError(t *testing.T) {
	tests := []struct {
		name     string
		err      *posttype.ReferencedError
		expected string
	}{
		{
			name:     "role and reactions references are named",
			err:      &posttype.ReferencedError{Slug: "recipe", References: []string{`[[role]] "Journalist"`, "[reactions]"}},
			expected: `post type recipe is referenced by [[role]] "Journalist", [reactions]; remove those references from config.toml before deleting it`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.err.Error())
			assert.ErrorIs(t, tt.err, posttype.ErrPostTypeReferenced)
			assert.NotErrorIs(t, tt.err, posttype.ErrPostTypeHasContent)
		})
	}
}

func TestService_ValidateDelete(t *testing.T) {
	tests := []struct {
		name       string
		slug       string
		seed       bool
		noRepo     bool
		count      int
		countErr   error
		references []string
		checkerErr error
		wantErr    error
	}{
		{
			name: "success - empty unreferenced type validates and stays registered",
			slug: "recipe",
			seed: true,
		},
		{
			name:    "error - unknown slug",
			slug:    "ghost",
			wantErr: posttype.ErrPostTypeNotFound,
		},
		{
			name:    "error - built-in is read-only",
			slug:    "post",
			wantErr: posttype.ErrPostTypeReadOnly,
		},
		{
			name:    "error - runtime types off",
			slug:    "recipe",
			noRepo:  true,
			seed:    true,
			wantErr: posttype.ErrPostTypeRuntimeDisabled,
		},
		{
			name:    "error - type still has content",
			slug:    "recipe",
			seed:    true,
			count:   2,
			wantErr: posttype.ErrPostTypeHasContent,
		},
		{
			name:     "error - counter failure is a count-unavailable refusal",
			slug:     "recipe",
			seed:     true,
			countErr: errStubBoom,
			wantErr:  posttype.ErrPostTypeCountUnavailable,
		},
		{
			name:       "error - type still referenced by configuration",
			slug:       "recipe",
			seed:       true,
			references: []string{`[[role]] "Journalist"`, "[reactions]"},
			wantErr:    posttype.ErrPostTypeReferenced,
		},
		{
			name:       "error - reference checker failure refuses",
			slug:       "recipe",
			seed:       true,
			checkerErr: errStubBoom,
			wantErr:    errStubBoom,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var service *posttype.Service
			var repo *stubRepository
			var counter *stubCounter
			if tt.noRepo {
				service = posttype.NewService()
				pt := validType("recipe")
				pt.Source = posttype.SourceRuntime
				require.NoError(t, service.Register(pt))
			} else {
				service, repo, counter = runtimeService()
				posttype.WithReferenceChecker(func(string) ([]string, error) {
					return tt.references, tt.checkerErr
				})(service)
				if tt.seed {
					seedRuntime(t, service, recipeType())
				}
				counter.counts["recipe"] = tt.count
				counter.countErr = tt.countErr
			}

			err := service.ValidateDelete(tt.slug)

			if tt.wantErr != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tt.wantErr)
				if tt.countErr != nil {
					assert.ErrorIs(t, err, errStubBoom)
				}
				if len(tt.references) > 0 {
					var referenced *posttype.ReferencedError
					require.ErrorAs(t, err, &referenced)
					assert.Equal(t, tt.references, referenced.References)
				}
				if tt.seed && !tt.noRepo {
					_, getErr := service.GetBySlug(tt.slug)
					require.NoError(t, getErr, "refused validation must keep the type")
				}
				return
			}
			require.NoError(t, err)
			_, getErr := service.GetBySlug(tt.slug)
			require.NoError(t, getErr, "validation must not delete the type")
			_, stored := repo.rows[tt.slug]
			assert.True(t, stored, "validation must not remove the stored row")
		})
	}
}

// TestService_UpdateChangedSinceCounted covers the interleaving where
// an intervening update commits a new field inside the outer update's
// unlocked count window, and the locked check would otherwise compare
// the fresh definition against counts taken from the old one — a nil
// counts map, or a present map that reads the new field's value count
// as zero — and silently drop the new field. The counter hook commits
// the intervening update inside the outer update's count window,
// exactly the interleaving a concurrent Update produces.
func TestService_UpdateChangedSinceCounted(t *testing.T) {
	tests := []struct {
		name      string
		nilCounts bool
		run       func(service *posttype.Service) error
		wantErr   error
	}{
		{
			name:      "error - update refuses after an intervening field was added",
			nilCounts: true,
			run: func(service *posttype.Service) error {
				pt := recipeType()
				pt.Fields = pt.Fields[:1]
				_, err := service.Update("recipe", pt)
				return err
			},
			wantErr: posttype.ErrPostTypeChanged,
		},
		{
			name:      "error - validate update refuses after an intervening field was added",
			nilCounts: true,
			run: func(service *posttype.Service) error {
				pt := recipeType()
				pt.Fields = pt.Fields[:1]
				return service.ValidateUpdate("recipe", pt)
			},
			wantErr: posttype.ErrPostTypeChanged,
		},
		{
			name:      "error - update refuses after an intervening field was added with counts present",
			nilCounts: false,
			run: func(service *posttype.Service) error {
				pt := recipeType()
				pt.Fields = pt.Fields[:1]
				_, err := service.Update("recipe", pt)
				return err
			},
			wantErr: posttype.ErrPostTypeChanged,
		},
		{
			name:      "error - validate update refuses after an intervening field was added with counts present",
			nilCounts: false,
			run: func(service *posttype.Service) error {
				pt := recipeType()
				pt.Fields = pt.Fields[:1]
				return service.ValidateUpdate("recipe", pt)
			},
			wantErr: posttype.ErrPostTypeChanged,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, _, counter := runtimeService()
			seedRuntime(t, service, recipeType())
			counter.nilFieldCounts = tt.nilCounts
			counter.onCountFieldValues = func() {
				inner := recipeType()
				inner.Fields = append(inner.Fields, textField("Story", "story"))
				_, _ = service.Update("recipe", inner)
			}

			err := tt.run(service)

			require.Error(t, err)
			assert.ErrorIs(t, err, tt.wantErr)
			current, getErr := service.GetBySlug("recipe")
			require.NoError(t, getErr)
			assert.Len(t, current.Fields, 3, "the intervening definition stands; the refused update must not drop its new field")
		})
	}
}

func TestService_UpdateRenameOmittedFieldsSkipsFieldScan(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(pt *posttype.PostType)
	}{
		{
			name: "success - rename with both field lists omitted skips the failing scan",
			mutate: func(pt *posttype.PostType) {
				pt.Name = "Recipe Box"
				pt.Fields = nil
				pt.SystemFields = nil
			},
		},
		{
			name: "success - rename with fields omitted skips the failing scan",
			mutate: func(pt *posttype.PostType) {
				pt.Name = "Recipe Box"
				pt.Fields = nil
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service, _, counter := runtimeService()
			seedRuntime(t, service, recipeType())
			counter.fieldErr = errStubBoom

			pt := recipeType()
			tt.mutate(&pt)
			require.NoError(t, service.ValidateUpdate("recipe", pt))
			updated, err := service.Update("recipe", pt)

			require.NoError(t, err)
			assert.Equal(t, "Recipe Box", updated.Name)
			assert.Equal(t, recipeType().Fields, updated.Fields)
			assert.Equal(t, recipeType().SystemFields, updated.SystemFields)
		})
	}
}
