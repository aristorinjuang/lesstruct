package reactions_test

import (
	"context"
	"io/fs"
	"net/http"
	"testing"

	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/modules/reactions"
	"github.com/aristorinjuang/lesstruct/modules/reactions/api"
	reactiondomain "github.com/aristorinjuang/lesstruct/modules/reactions/domain"
	"github.com/aristorinjuang/lesstruct/modules/reactions/testutil"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModule_Lifecycle(t *testing.T) {
	module := testutil.NewModule()

	assert.Equal(t, reactions.Name, module.Name())
	assert.Equal(t, reactions.Version, module.Version())
	assert.Equal(t, []string{"users"}, module.Requires())
	assert.Empty(t, module.Optional())
	require.Error(t, module.Init(testutil.Kernel()))
	full := reactions.New(
		reactions.WithService(reactiondomain.NewService(nil)),
		reactions.WithContentResolver(func(context.Context, string) (api.ContentRef, error) {
			return api.ContentRef{}, api.ErrContentNotFound
		}),
	)
	require.NoError(t, full.Init(testutil.Kernel()))
	require.NoError(t, full.Shutdown())
}

func TestModule_MigrationsLayout(t *testing.T) {
	module := testutil.NewModule()

	migrations := module.Migrations()
	require.NotNil(t, migrations)
	for _, dir := range []string{"sqlite", "postgresql", "mysql"} {
		entries, err := fs.ReadDir(migrations, dir)
		require.NoError(t, err, "driver dir %q must exist", dir)
		names := make([]string, 0, len(entries))
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		assert.Contains(t, names, "000001_reactions.up.sql")
		assert.Contains(t, names, "000001_reactions.down.sql")
	}
}

func TestModule_AdminManifest(t *testing.T) {
	module := testutil.NewModule()

	manifest := module.AdminManifest()
	require.NoError(t, manifest.Validate())
	require.NotEmpty(t, manifest.MenuEntries)
}

func TestModule_ImplementsMigrator(t *testing.T) {
	var _ kernel.Migrator = testutil.NewModule()
}

func TestModule_Handlers(t *testing.T) {
	tests := []struct {
		name string
		opts []reactions.Option
	}{
		{
			name: "success - bare module builds handler",
			opts: nil,
		},
		{
			name: "success - full options build handler",
			opts: []reactions.Option{
				reactions.WithService(reactiondomain.NewService(nil)),
				reactions.WithContentResolver(nil),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			module := reactions.New(tt.opts...)

			require.NotNil(t, module.Handler())
		})
	}
}

func TestModule_Service(t *testing.T) {
	service := reactiondomain.NewService(nil)
	module := reactions.New(reactions.WithService(service))

	assert.Equal(t, service, module.Service())
	assert.Nil(t, testutil.NewModule().Service())
}

func TestModule_Routes(t *testing.T) {
	walk := func(mount func(chi.Router)) map[string][]string {
		router := chi.NewRouter()
		mount(router)
		out := map[string][]string{}
		_ = chi.Walk(router, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
			out[route] = append(out[route], method)
			return nil
		})
		return out
	}

	t.Run("authenticated exposes claps and read later", func(t *testing.T) {
		routes := walk(testutil.NewModule().RegisterRoutes)
		assert.Contains(t, routes["/content_items/{slug}/reactions"], http.MethodGet)
		assert.Contains(t, routes["/content_items/{slug}/claps"], http.MethodPost)
		assert.Contains(t, routes["/content_items/{slug}/read-later"], http.MethodPut)
		assert.Contains(t, routes["/content_items/{slug}/read-later"], http.MethodDelete)
		assert.Contains(t, routes["/my-read-later"], http.MethodGet)
	})

	t.Run("public exposes counts only", func(t *testing.T) {
		routes := walk(testutil.NewModule().RegisterPublicRoutes)
		methods, ok := routes["/content_items/{slug}/reactions"]
		require.True(t, ok, "public router must expose counts")
		assert.Equal(t, []string{http.MethodGet}, methods)
		_, hasClaps := routes["/content_items/{slug}/claps"]
		assert.False(t, hasClaps, "public router must not expose claps")
		_, hasReadLater := routes["/content_items/{slug}/read-later"]
		assert.False(t, hasReadLater, "public router must not expose read later")
		_, hasList := routes["/my-read-later"]
		assert.False(t, hasList, "public router must not expose the reading list")
	})
}
