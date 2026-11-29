package repository_test

import (
	"context"
	"testing"

	appdatabase "github.com/aristorinjuang/lesstruct/internal/database"
	"github.com/aristorinjuang/lesstruct/internal/repository"
	"github.com/aristorinjuang/lesstruct/kernel"
	commentmodule "github.com/aristorinjuang/lesstruct/modules/comments"
	mediamodule "github.com/aristorinjuang/lesstruct/modules/media"
	reactionmodule "github.com/aristorinjuang/lesstruct/modules/reactions"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestUserDataExportRepository_ModuleSchemas proves the GDPR export reads the
// real module-owned comments and media schemas. Stale column names here made the
// endpoint answer 500 on every call while the privacy policy promised data
// portability.
func TestUserDataExportRepository_ModuleSchemas(t *testing.T) {
	core, err := appdatabase.Open("sqlite", ":memory:", 0)
	require.NoError(t, err, "failed to open test database")
	t.Cleanup(func() { _ = core.Close() })
	require.NoError(t, core.RunMigrations("sqlite"), "failed to run core migrations")

	registry := kernel.NewRegistry()
	require.NoError(t, registry.Register(mediamodule.New()))
	require.NoError(t, registry.Register(commentmodule.New()))
	require.NoError(t, registry.Register(reactionmodule.New()))
	require.NoError(t, appdatabase.MigrateModules(core.DB(), "sqlite", registry), "failed to migrate modules")

	db := core.DB()
	_, err = db.Exec(`
		INSERT INTO users (id, username, password_hash, email, role, status)
		VALUES (1, 'alice', 'hash', 'alice@example.com', 'Commentator', 'verified');
		INSERT INTO content_items (id, user_id, title, slug, content, status)
		VALUES (10, 1, 'Post', 'post', 'body', 'published');
		INSERT INTO comments (id, content_id, user_id, comment)
		VALUES (20, 10, 1, 'Nice post');
		INSERT INTO media_files (id, user_id, filename, original_filename, mime_type, file_size, file_path, url, hash)
		VALUES (30, 1, 'x.webp', 'photo.jpg', 'image/webp', 1234, 'data/uploads/media/x.webp', '/uploads/media/x.webp', 'abc');
		INSERT INTO reactions (content_id, user_id, claps, read_later_at)
		VALUES (10, 1, 3, 1700000000);
	`)
	require.NoError(t, err, "failed to seed export fixtures")

	repo := repository.NewUserDataExportRepository(db)
	export, err := repo.GetUserDataForExport(context.Background(), 1)

	require.NoError(t, err, "export must succeed against the real module schemas")
	require.NotNil(t, export)
	assert.Equal(t, "alice", export.User.Username)
	require.Len(t, export.Content, 1)
	require.Len(t, export.Comments, 1)
	assert.Equal(t, "Nice post", export.Comments[0].Content)
	require.Len(t, export.Media, 1)
	assert.Equal(t, "photo.jpg", export.Media[0].OriginalFilename)
	require.Len(t, export.Reactions, 1)
	assert.Equal(t, 10, export.Reactions[0].ContentItemID)
	assert.Equal(t, 3, export.Reactions[0].Claps)
}

func TestUserDataExportRepository_ReactionsReadLaterMapping(t *testing.T) {
	core, err := appdatabase.Open("sqlite", ":memory:", 0)
	require.NoError(t, err, "failed to open test database")
	t.Cleanup(func() { _ = core.Close() })
	require.NoError(t, core.RunMigrations("sqlite"), "failed to run core migrations")

	registry := kernel.NewRegistry()
	require.NoError(t, registry.Register(mediamodule.New()))
	require.NoError(t, registry.Register(commentmodule.New()))
	require.NoError(t, registry.Register(reactionmodule.New()))
	require.NoError(t, appdatabase.MigrateModules(core.DB(), "sqlite", registry), "failed to migrate modules")

	db := core.DB()
	_, err = db.Exec(`
		INSERT INTO users (id, username, password_hash, email, role, status)
		VALUES (1, 'alice', 'hash', 'alice@example.com', 'Commentator', 'verified');
		INSERT INTO content_items (id, user_id, title, slug, content, status)
		VALUES (10, 1, 'Post', 'post', 'body', 'published'),
			(11, 1, 'Second', 'second', 'body', 'published');
		INSERT INTO reactions (content_id, user_id, claps, read_later_at)
		VALUES (10, 1, 3, 1700000000), (11, 1, 5, 0);
	`)
	require.NoError(t, err, "failed to seed export fixtures")

	repo := repository.NewUserDataExportRepository(db)
	reactions, err := repo.GetUserReactions(context.Background(), 1)
	require.NoError(t, err)
	require.Len(t, reactions, 2)

	byContent := map[int]int{}
	for i, item := range reactions {
		byContent[item.ContentItemID] = i
	}
	require.Contains(t, byContent, 10)
	require.Contains(t, byContent, 11)

	marked := reactions[byContent[10]]
	assert.True(t, marked.ReadLater)
	assert.False(t, marked.ReadLaterAt.IsZero())

	clapOnly := reactions[byContent[11]]
	assert.False(t, clapOnly.ReadLater)
	assert.True(t, clapOnly.ReadLaterAt.IsZero())
}

func TestUserDataExportRepository_ReactionsMissingTableReturnsEmpty(t *testing.T) {
	core, err := appdatabase.Open("sqlite", ":memory:", 0)
	require.NoError(t, err, "failed to open test database")
	t.Cleanup(func() { _ = core.Close() })
	require.NoError(t, core.RunMigrations("sqlite"), "failed to run core migrations")

	repo := repository.NewUserDataExportRepository(core.DB())
	reactions, err := repo.GetUserReactions(context.Background(), 1)
	require.NoError(t, err)
	assert.Empty(t, reactions)
}

func TestUserDataExportRepository_ReactionsRealErrorReturnsError(t *testing.T) {
	core, err := appdatabase.Open("sqlite", ":memory:", 0)
	require.NoError(t, err, "failed to open test database")
	require.NoError(t, core.RunMigrations("sqlite"), "failed to run core migrations")

	db := core.DB()
	require.NoError(t, core.Close())

	repo := repository.NewUserDataExportRepository(db)
	_, err = repo.GetUserReactions(context.Background(), 1)
	require.Error(t, err)
}
