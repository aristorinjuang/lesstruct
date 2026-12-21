package app

import (
	"bytes"
	"database/sql"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"testing"

	"github.com/aristorinjuang/lesstruct/internal/config"
	"github.com/aristorinjuang/lesstruct/kernel/customfield"
	"github.com/aristorinjuang/lesstruct/kernel/database"
	posttypesbasic "github.com/aristorinjuang/lesstruct/modules/posttypes-basic"
	posttype "github.com/aristorinjuang/lesstruct/modules/posttypes-basic/domain"
	posttypestore "github.com/aristorinjuang/lesstruct/modules/posttypes-basic/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func earlyRecipe() posttype.PostType {
	return posttype.PostType{
		Name:     "Recipe",
		Slug:     "recipe",
		Supports: []string{"title", "content"},
		Fields: []customfield.FieldSchema{
			{Name: "Price", Slug: "price", Type: customfield.FieldTypeText},
		},
	}
}

func TestLoadStoredPostTypesBestEffort(t *testing.T) {
	tests := []struct {
		name        string
		migrated    bool
		broken      bool
		wantRecipe  bool
		wantWarning bool
	}{
		{
			name:       "success - stored type registers so a role naming it validates",
			migrated:   true,
			wantRecipe: true,
		},
		{
			name:       "success - missing table on first boot is skipped without a warning",
			migrated:   false,
			wantRecipe: false,
		},
		{
			name:        "error - present but unreadable table still warns and is ignored",
			broken:      true,
			wantWarning: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "posttypes.db"))
			require.NoError(t, err)
			db.SetMaxOpenConns(1)
			t.Cleanup(func() { _ = db.Close() })

			repo := posttypestore.New(db, database.SQLiteDialect())
			if tt.migrated {
				migration, err := fs.ReadFile(posttypesbasic.New().Migrations(), "sqlite/000001_post_types.up.sql")
				require.NoError(t, err)
				_, err = db.Exec(string(migration))
				require.NoError(t, err)
				require.NoError(t, repo.Save(earlyRecipe()))
			}
			if tt.broken {
				_, err := db.Exec(`CREATE TABLE post_types (slug TEXT)`)
				require.NoError(t, err)
			}

			var logBuf bytes.Buffer
			log.SetOutput(&logBuf)
			t.Cleanup(func() { log.SetOutput(os.Stderr) })

			service := posttype.NewService()
			loadStoredPostTypesBestEffort(service, repo, db, "sqlite")

			if tt.wantWarning {
				assert.Contains(t, logBuf.String(), "Warning: Failed to load stored post types")
			} else {
				assert.NotContains(t, logBuf.String(), "Warning: Failed to load stored post types")
				assert.NotContains(t, logBuf.String(), "Warning: Failed to check stored post types table")
			}

			// The early load detaches the repository again, so runtime
			// writes stay disabled until an edition wires them on (with
			// a content counter for the guards).
			_, createErr := service.Create(posttype.PostType{
				Name:     "Cake",
				Slug:     "cake",
				Supports: []string{"title"},
			})
			assert.ErrorIs(t, createErr, posttype.ErrPostTypeRuntimeDisabled)

			if !tt.wantRecipe {
				_, err := service.GetBySlug("recipe")
				require.Error(t, err)
				assert.Len(t, service.GetAll(), 4)
				return
			}

			got, err := service.GetBySlug("recipe")
			require.NoError(t, err)
			assert.Equal(t, posttype.SourceRuntime, got.Source)

			slugs := make([]string, 0, len(service.GetAll()))
			for _, pt := range service.GetAll() {
				slugs = append(slugs, pt.Slug)
			}
			assert.Contains(t, slugs, "recipe")

			configDir := filepath.Join(t.TempDir(), "config")
			require.NoError(t, os.Mkdir(configDir, 0755))
			roleConfig := "[[role]]\nname = \"Journalist\"\npost_types = [\"recipe\"]\npublish = false\nmedia = true\ncomments = true\n"
			require.NoError(t, os.WriteFile(filepath.Join(configDir, "config.toml"), []byte(roleConfig), 0644))

			roles, err := config.LoadRoles(&config.Config{
				ConfigDir:  configDir,
				ConfigFile: "config.toml",
			}, slugs)
			require.NoError(t, err)
			assert.True(t, roles.CanManageType("Journalist", "recipe"))
		})
	}
}
