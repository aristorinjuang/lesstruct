package store_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"sync"
	"testing"

	"github.com/aristorinjuang/lesstruct/kernel/database"
	reactiondomain "github.com/aristorinjuang/lesstruct/modules/reactions/domain"
	"github.com/aristorinjuang/lesstruct/modules/reactions/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func closeReactionsTestDB(db *sql.DB) {
	_ = db.Close()
}

func setupReactionsTestDB(t *testing.T) *sql.DB {
	t.Helper()
	tmpDir := t.TempDir()
	dbPath := "file:" + filepath.Join(tmpDir, "test.db")
	db, err := sql.Open("sqlite", dbPath)
	require.NoError(t, err, "Failed to open test database")
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA journal_mode=WAL`)
	require.NoError(t, err, "Failed to enable WAL")
	_, err = db.Exec(`PRAGMA busy_timeout = 5000`)
	require.NoError(t, err, "Failed to set busy timeout")
	_, err = db.Exec(`
		CREATE TABLE reactions (
			content_id INTEGER NOT NULL,
			user_id INTEGER NOT NULL,
			claps INTEGER NOT NULL DEFAULT 0,
			read_later_at INTEGER NOT NULL DEFAULT 0,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			updated_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			PRIMARY KEY (content_id, user_id)
		);
		CREATE INDEX IF NOT EXISTS idx_reactions_user_read_later ON reactions(user_id, read_later_at);
	`)
	require.NoError(t, err, "Failed to create test tables")
	return db
}

func TestRepository_AddClaps(t *testing.T) {
	tests := []struct {
		name      string
		seed      func(*testing.T, *sql.DB)
		contentID int
		userID    int
		count     int
		maxClaps  int
		wantClaps int
	}{
		{
			name:      "success - inserts new row",
			seed:      func(*testing.T, *sql.DB) {},
			contentID: 1,
			userID:    1,
			count:     3,
			maxClaps:  20,
			wantClaps: 3,
		},
		{
			name: "success - increments existing row",
			seed: func(t *testing.T, db *sql.DB) {
				_, err := db.Exec(`INSERT INTO reactions (content_id, user_id, claps) VALUES (1, 1, 2)`)
				require.NoError(t, err)
			},
			contentID: 1,
			userID:    1,
			count:     3,
			maxClaps:  20,
			wantClaps: 5,
		},
		{
			name: "success - clamps at cap",
			seed: func(t *testing.T, db *sql.DB) {
				_, err := db.Exec(`INSERT INTO reactions (content_id, user_id, claps) VALUES (1, 1, 19)`)
				require.NoError(t, err)
			},
			contentID: 1,
			userID:    1,
			count:     10,
			maxClaps:  20,
			wantClaps: 20,
		},
		{
			name:      "success - first clap larger than cap inserts clamped",
			seed:      func(*testing.T, *sql.DB) {},
			contentID: 1,
			userID:    1,
			count:     10,
			maxClaps:  5,
			wantClaps: 5,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupReactionsTestDB(t)
			defer closeReactionsTestDB(db)
			tt.seed(t, db)
			repo := store.New(db, database.SQLiteDialect())
			row, err := repo.AddClaps(context.Background(), tt.contentID, tt.userID, tt.count, tt.maxClaps)
			require.NoError(t, err)
			require.NotNil(t, row)
			assert.Equal(t, tt.wantClaps, row.Claps)
		})
	}
}

func TestRepository_AddClaps_ConcurrentBurst(t *testing.T) {
	db := setupReactionsTestDB(t)
	defer closeReactionsTestDB(db)
	repo := store.New(db, database.SQLiteDialect())
	const workers = 8
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := range workers {
		wg.Go(func() {
			_, errs[i] = repo.AddClaps(context.Background(), 1, 1, 1, 20)
		})
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	row, err := repo.Get(context.Background(), 1, 1)
	require.NoError(t, err)
	require.NotNil(t, row)
	assert.Equal(t, 8, row.Claps)
}

func TestRepository_SetReadLater(t *testing.T) {
	tests := []struct {
		name     string
		marked   bool
		nowUnix  int64
		wantMark bool
	}{
		{
			name:     "success - marks",
			marked:   true,
			nowUnix:  1700000000,
			wantMark: true,
		},
		{
			name:     "success - unmarks idempotently",
			marked:   false,
			nowUnix:  0,
			wantMark: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupReactionsTestDB(t)
			defer closeReactionsTestDB(db)
			repo := store.New(db, database.SQLiteDialect())
			row, err := repo.SetReadLater(context.Background(), 1, 1, tt.marked, tt.nowUnix)
			require.NoError(t, err)
			if tt.wantMark {
				require.NotNil(t, row)
				assert.True(t, row.ReadLaterAt > 0)
			} else {
				assert.Nil(t, row)
			}
			got, err := repo.Get(context.Background(), 1, 1)
			require.NoError(t, err)
			if tt.wantMark {
				require.NotNil(t, got)
				assert.True(t, got.ReadLaterAt > 0)
			} else {
				assert.Nil(t, got)
			}
		})
	}
}

func TestRepository_Totals(t *testing.T) {
	db := setupReactionsTestDB(t)
	defer closeReactionsTestDB(db)
	_, err := db.Exec(`INSERT INTO reactions (content_id, user_id, claps) VALUES (1, 1, 5), (1, 2, 3), (1, 3, 0)`)
	require.NoError(t, err)
	repo := store.New(db, database.SQLiteDialect())
	totals, err := repo.Totals(context.Background(), 1)
	require.NoError(t, err)
	assert.Equal(t, 8, totals.Claps)
	assert.Equal(t, 2, totals.Clappers)
	empty, err := repo.Totals(context.Background(), 999)
	require.NoError(t, err)
	assert.Equal(t, 0, empty.Claps)
	assert.Equal(t, 0, empty.Clappers)
}

func TestRepository_TotalsMany(t *testing.T) {
	db := setupReactionsTestDB(t)
	defer closeReactionsTestDB(db)
	_, err := db.Exec(`INSERT INTO reactions (content_id, user_id, claps) VALUES (1, 1, 5), (2, 1, 2)`)
	require.NoError(t, err)
	repo := store.New(db, database.SQLiteDialect())
	totals, err := repo.TotalsMany(context.Background(), []int{1, 2, 3})
	require.NoError(t, err)
	assert.Equal(t, 5, totals[1].Claps)
	assert.Equal(t, 2, totals[2].Claps)
	_, ok := totals[3]
	assert.False(t, ok)
	empty, err := repo.TotalsMany(context.Background(), nil)
	require.NoError(t, err)
	assert.Empty(t, empty)
}

func TestRepository_ListReadLater(t *testing.T) {
	db := setupReactionsTestDB(t)
	defer closeReactionsTestDB(db)
	_, err := db.Exec(`INSERT INTO reactions (content_id, user_id, claps, read_later_at) VALUES (1, 7, 0, 100), (2, 7, 1, 200), (3, 7, 0, 300), (4, 8, 0, 400)`)
	require.NoError(t, err)
	repo := store.New(db, database.SQLiteDialect())
	rows, err := repo.ListReadLater(context.Background(), 7, 0, 0, 50)
	require.NoError(t, err)
	require.Len(t, rows, 3)
	assert.Equal(t, 3, rows[0].ContentID)
	assert.Equal(t, 2, rows[1].ContentID)
	assert.Equal(t, 1, rows[2].ContentID)
	second, err := repo.ListReadLater(context.Background(), 7, 300, 3, 50)
	require.NoError(t, err)
	require.Len(t, second, 2)
	empty, err := repo.ListReadLater(context.Background(), 999, 0, 0, 50)
	require.NoError(t, err)
	assert.Empty(t, empty)
}

func TestRepository_ListReadLater_KeysetTie(t *testing.T) {
	db := setupReactionsTestDB(t)
	defer closeReactionsTestDB(db)
	_, err := db.Exec(`INSERT INTO reactions (content_id, user_id, claps, read_later_at) VALUES (3, 7, 0, 500), (5, 7, 0, 500)`)
	require.NoError(t, err)
	repo := store.New(db, database.SQLiteDialect())
	first, err := repo.ListReadLater(context.Background(), 7, 0, 0, 1)
	require.NoError(t, err)
	require.Len(t, first, 1)
	assert.Equal(t, 5, first[0].ContentID)
	second, err := repo.ListReadLater(context.Background(), 7, 500, 5, 1)
	require.NoError(t, err)
	require.Len(t, second, 1)
	assert.Equal(t, 3, second[0].ContentID)
}

func TestRepository_AddClaps_DuplicateRetry(t *testing.T) {
	db := setupReactionsTestDB(t)
	defer closeReactionsTestDB(db)
	repo := store.New(db, database.SQLiteDialect())
	const workers = 2
	var wg sync.WaitGroup
	errs := make([]error, workers)
	for i := range workers {
		wg.Go(func() {
			_, errs[i] = repo.AddClaps(context.Background(), 9, 9, 3, 20)
		})
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	row, err := repo.Get(context.Background(), 9, 9)
	require.NoError(t, err)
	require.NotNil(t, row)
	assert.Equal(t, 6, row.Claps)
}

func TestRepository_Get_Missing(t *testing.T) {
	db := setupReactionsTestDB(t)
	defer closeReactionsTestDB(db)
	repo := store.New(db, database.SQLiteDialect())
	got, err := repo.Get(context.Background(), 1, 1)
	require.NoError(t, err)
	assert.Nil(t, got)
}

func TestRepository_DeleteByUserID(t *testing.T) {
	db := setupReactionsTestDB(t)
	defer closeReactionsTestDB(db)
	_, err := db.Exec(`INSERT INTO reactions (content_id, user_id, claps) VALUES (1, 7, 2), (2, 7, 1)`)
	require.NoError(t, err)
	repo := store.New(db, database.SQLiteDialect())
	require.NoError(t, repo.DeleteByUserID(context.Background(), 7))
	got, err := repo.Get(context.Background(), 1, 7)
	require.NoError(t, err)
	assert.Nil(t, got)
	var _ reactiondomain.ReactionRepository = repo
}
