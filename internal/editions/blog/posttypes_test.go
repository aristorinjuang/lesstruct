package blog

import (
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/aristorinjuang/lesstruct/internal/app"
	"github.com/aristorinjuang/lesstruct/internal/config"
	contentservice "github.com/aristorinjuang/lesstruct/internal/domain/content"
	contentmocks "github.com/aristorinjuang/lesstruct/internal/domain/content/mocks"
	"github.com/aristorinjuang/lesstruct/internal/domain/role"
	"github.com/aristorinjuang/lesstruct/kernel/customfield"
	"github.com/aristorinjuang/lesstruct/kernel/database"
	posttypesbasic "github.com/aristorinjuang/lesstruct/modules/posttypes-basic"
	posttype "github.com/aristorinjuang/lesstruct/modules/posttypes-basic/domain"
	posttypestore "github.com/aristorinjuang/lesstruct/modules/posttypes-basic/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

var errPostTypesBoom = errors.New("boom")

// migratedPostTypesDB opens a temp SQLite database with the module's
// real migration applied.
func migratedPostTypesDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "posttypes.db"))
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	migration, err := fs.ReadFile(posttypesbasic.New().Migrations(), "sqlite/000001_post_types.up.sql")
	require.NoError(t, err)
	_, err = db.Exec(string(migration))
	require.NoError(t, err)
	return db
}

// bareContentService is a content service over a mock repository —
// enough for the counter's Count path, which never touches storage
// beyond the mocked Count call.
func bareContentService(repo *contentmocks.MockRepository) *contentservice.Service {
	return contentservice.NewService(repo, nil, nil)
}

func recipeForWiring() posttype.PostType {
	return posttype.PostType{
		Name:     "Recipe",
		Slug:     "recipe",
		Supports: []string{"title", "content"},
		Fields: []customfield.FieldSchema{
			{Name: "Price", Slug: "price", Type: customfield.FieldTypeText},
		},
	}
}

func TestWirePostTypes(t *testing.T) {
	tests := []struct {
		name         string
		setup        func(t *testing.T, core *app.Core)
		wantErr      bool
		wantOK       bool
		wantDisabled bool
	}{
		{
			name: "success - runtime types turn on and persist",
			setup: func(t *testing.T, core *app.Core) {
				core.DB = migratedPostTypesDB(t)
				core.Dialect = database.SQLiteDialect()
				core.PostTypeService = posttype.NewService()
				core.ContentService = bareContentService(contentmocks.NewMockRepository(t))
			},
			wantOK: true,
		},
		{
			name: "success - disabled module skips wiring so a missing table cannot fail startup",
			setup: func(t *testing.T, core *app.Core) {
				db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "empty.db"))
				require.NoError(t, err)
				t.Cleanup(func() { _ = db.Close() })
				core.DB = db
				core.Dialect = database.SQLiteDialect()
				core.PostTypeService = posttype.NewService()
				core.ContentService = bareContentService(contentmocks.NewMockRepository(t))
				configDir := filepath.Join(t.TempDir(), "config")
				require.NoError(t, os.Mkdir(configDir, 0755))
				require.NoError(t, os.WriteFile(filepath.Join(configDir, "config.toml"), []byte("[modules]\ndisabled = [\"posttypes-basic\"]\n"), 0644))
				core.Cfg = &config.Config{ConfigDir: configDir, ConfigFile: "config.toml"}
			},
			wantDisabled: true,
		},
		{
			name: "error - no post type service",
			setup: func(t *testing.T, core *app.Core) {
				core.DB = migratedPostTypesDB(t)
				core.Dialect = database.SQLiteDialect()
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core := &app.Core{}
			tt.setup(t, core)
			s := &state{}

			err := s.wirePostTypes(core)

			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			if tt.wantDisabled {
				_, createErr := core.PostTypeService.Create(recipeForWiring())
				assert.ErrorIs(t, createErr, posttype.ErrPostTypeRuntimeDisabled)
				require.NoError(t, s.loadStoredPostTypes(core))
			}
			if tt.wantOK {
				created, err := core.PostTypeService.Create(recipeForWiring())
				require.NoError(t, err)
				assert.Equal(t, posttype.SourceRuntime, created.Source)
				repo := posttypestore.New(core.DB, core.Dialect)
				rows, err := repo.List()
				require.NoError(t, err)
				require.Len(t, rows, 1)
			}
		})
	}
}

func TestLoadStoredPostTypes(t *testing.T) {
	tests := []struct {
		name     string
		setup    func(t *testing.T, core *app.Core)
		slug     string
		wantErr  bool
		wantSlug bool
	}{
		{
			name: "success - stored type registers and joins the slug snapshot",
			setup: func(t *testing.T, core *app.Core) {
				core.DB = migratedPostTypesDB(t)
				core.Dialect = database.SQLiteDialect()
				core.PostTypeService = posttype.NewService()
				core.ContentService = bareContentService(contentmocks.NewMockRepository(t))
				core.PostTypeSlugs = []string{"post", "page"}
				s := &state{}
				require.NoError(t, s.wirePostTypes(core))
				require.NoError(t, posttypestore.New(core.DB, core.Dialect).Save(recipeForWiring()))
			},
			slug:     "recipe",
			wantSlug: true,
		},
		{
			name: "error - store without the table",
			setup: func(t *testing.T, core *app.Core) {
				db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "empty.db"))
				require.NoError(t, err)
				t.Cleanup(func() { _ = db.Close() })
				core.Dialect = database.SQLiteDialect()
				core.PostTypeService = posttype.NewService(
					posttype.WithRepository(posttypestore.New(db, core.Dialect)),
				)
			},
			wantErr: true,
		},
		{
			name:     "success - no service is a no-op",
			setup:    func(*testing.T, *app.Core) {},
			wantSlug: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core := &app.Core{}
			tt.setup(t, core)
			s := &state{}

			err := s.loadStoredPostTypes(core)

			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			if tt.wantSlug {
				got, err := core.PostTypeService.GetBySlug(tt.slug)
				require.NoError(t, err)
				assert.Equal(t, posttype.SourceRuntime, got.Source)
				assert.Contains(t, core.PostTypeSlugs, tt.slug)
			}
		})
	}
}

func TestPostTypeContentCounterCountByPostType(t *testing.T) {
	tests := []struct {
		name    string
		repoErr error
		want    int
		wantErr bool
	}{
		{
			name: "success - admin-scope count by slug",
			want: 7,
		},
		{
			name:    "error - repository failure propagates",
			repoErr: errPostTypesBoom,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := contentmocks.NewMockRepository(t)
			if tt.repoErr != nil {
				repo.On("Count", mock.Anything, 0, mock.Anything).Return(0, tt.repoErr)
			} else {
				repo.On("Count", mock.Anything, 0, mock.Anything).Return(tt.want, nil)
			}
			counter := NewPostTypeContentCounter(
				bareContentService(repo),
				migratedPostTypesDB(t),
				database.SQLiteDialect(),
			)

			got, err := counter.CountByPostType("recipe")

			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestPostTypeContentCounterCountFieldValues(t *testing.T) {
	seed := []struct {
		postType string
		fields   any
	}{
		{"recipe", `{"price":"9.00"}`},
		{"recipe", `{"price":""}`},
		{"recipe", `{"price":"  "}`},
		{"recipe", `{"price":0}`},
		{"recipe", `{"price":false}`},
		{"recipe", `{"price":null}`},
		{"recipe", `{"price":[]}`},
		{"recipe", `{"price":["a"]}`},
		{"recipe", `{"price":{"unit":"eur"}}`},
		{"recipe", `{"servings":2}`},
		{"recipe", `{}`},
		{"recipe", nil},
		{"recipe", `not json`},
		{"post", `{"price":"x"}`},
	}

	tests := []struct {
		name    string
		slug    string
		field   string
		want    int
		wantErr bool
	}{
		{
			name:  "counts only non-empty values of this type",
			slug:  "recipe",
			field: "price",
			want:  5,
		},
		{
			name:  "absent field counts zero",
			slug:  "recipe",
			field: "missing",
			want:  0,
		},
		{
			name:  "other type counts its own rows",
			slug:  "post",
			field: "price",
			want:  1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "content.db"))
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			db.SetMaxOpenConns(1)
			_, err = db.Exec(`CREATE TABLE content_items (post_type TEXT, custom_fields TEXT)`)
			require.NoError(t, err)
			for _, row := range seed {
				_, err := db.Exec(`INSERT INTO content_items (post_type, custom_fields) VALUES (?, ?)`, row.postType, row.fields)
				require.NoError(t, err)
			}
			counter := NewPostTypeContentCounter(
				bareContentService(contentmocks.NewMockRepository(t)),
				db,
				database.SQLiteDialect(),
			)

			got, err := counter.CountFieldValues(tt.slug)

			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got[tt.field])
		})
	}
}

func TestWirePostTypesReferenceChecker(t *testing.T) {
	tests := []struct {
		name          string
		withRole      bool
		withReactions bool
		wantErr       error
		wantRefs      []string
	}{
		{
			name:          "error - role and reactions references refuse the delete",
			withRole:      true,
			withReactions: true,
			wantErr:       posttype.ErrPostTypeReferenced,
			wantRefs:      []string{`[[role]] "Journalist"`, "[reactions]"},
		},
		{
			name:          "error - reactions reference alone refuses the delete",
			withReactions: true,
			wantErr:       posttype.ErrPostTypeReferenced,
			wantRefs:      []string{"[reactions]"},
		},
		{
			name: "success - unreferenced type deletes",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := contentmocks.NewMockRepository(t)
			repo.On("Count", mock.Anything, 0, mock.Anything).Return(0, nil)
			core := &app.Core{
				DB:              migratedPostTypesDB(t),
				Dialect:         database.SQLiteDialect(),
				PostTypeService: posttype.NewService(),
				ContentService:  bareContentService(repo),
			}
			if tt.withRole {
				roles := role.NewService()
				require.NoError(t, roles.Register(role.Role{Name: "Journalist", PostTypes: []string{"recipe"}}))
				core.RoleService = roles
			}
			if tt.withReactions {
				configDir := filepath.Join(t.TempDir(), "config")
				require.NoError(t, os.Mkdir(configDir, 0755))
				require.NoError(t, os.WriteFile(filepath.Join(configDir, "config.toml"), []byte("[reactions]\npost_types = [\"recipe\"]\n"), 0644))
				core.Cfg = &config.Config{ConfigDir: configDir, ConfigFile: "config.toml"}
			}

			s := &state{}
			require.NoError(t, s.wirePostTypes(core))

			_, err := core.PostTypeService.Create(recipeForWiring())
			require.NoError(t, err)

			err = core.PostTypeService.Delete("recipe")
			if tt.wantErr != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tt.wantErr)
				var referenced *posttype.ReferencedError
				require.ErrorAs(t, err, &referenced)
				assert.Equal(t, tt.wantRefs, referenced.References)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestPostTypeContentCounterClosedDB(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "error - field count on a closed database",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := migratedPostTypesDB(t)
			require.NoError(t, db.Close())
			counter := NewPostTypeContentCounter(
				bareContentService(contentmocks.NewMockRepository(t)),
				db,
				database.SQLiteDialect(),
			)

			_, err := counter.CountFieldValues("recipe")

			require.Error(t, err)
		})
	}
}
