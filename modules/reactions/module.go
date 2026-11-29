// Package reactions is the official reader-gesture module: Clap (repeatable
// applause, capped per reader per post, with a public count) and Read Later
// (a private, one-per-post mark feeding a personal reading list).
package reactions

import (
	"fmt"
	"io/fs"

	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/modules/reactions/admin"
	"github.com/aristorinjuang/lesstruct/modules/reactions/api"
	reactiondomain "github.com/aristorinjuang/lesstruct/modules/reactions/domain"
	"github.com/go-chi/chi/v5"
)

const (
	// Name is the registry key for this module.
	Name = "reactions"

	// Version is the module version reported via Module.Version.
	Version = "0.1.0"
)

// Option configures a Module. The composition root supplies every option;
// direct construction without options yields a standalone module that serves
// nothing (handlers built over nil dependencies must not be invoked).
type Option func(*Module)

// WithService adopts the reactions domain service (composition root). The
// same instance backs the browser and public handlers.
func WithService(service *reactiondomain.Service) Option {
	return func(m *Module) {
		m.service = service
	}
}

// WithContentResolver attaches the published-content lookup for slug-scoped
// handlers. Without one content-scoped endpoints fail at lookup time.
func WithContentResolver(resolve api.ContentResolver) Option {
	return func(m *Module) {
		m.content = resolve
	}
}

// Module is the reactions kernel module.
type Module struct {
	service *reactiondomain.Service
	content api.ContentResolver
	handler *api.ReactionHandler
}

// Name returns the registry key.
func (m *Module) Name() string {
	return Name
}

// Version returns the module version.
func (m *Module) Version() string {
	return Version
}

// Requires lists hard dependencies. Reactions reference content items and
// users loosely (owner/content IDs without foreign-key enforcement); users is
// declared so account deletion cleans up reaction rows in dependency order.
func (m *Module) Requires() []string {
	return []string{"users"}
}

// Optional lists soft dependencies. None.
func (m *Module) Optional() []string {
	return nil
}

// Init validates presence of the adopted seams. Migration execution is
// core-driven (it needs the live *sql.DB, which modules never touch
// directly).
func (m *Module) Init(_ kernel.Kernel) error {
	if m.service == nil {
		return fmt.Errorf("reactions: service is required")
	}
	if m.content == nil {
		return fmt.Errorf("reactions: content resolver is required")
	}
	return nil
}

// Shutdown releases module resources. There are none beyond memory.
func (m *Module) Shutdown() error {
	return nil
}

// Migrations returns the embedded migration filesystem, laid out per driver
// ({sqlite,postgresql,mysql}/NNN_name.{up,down}.sql). The core runner tracks
// each module in its own schema_migrations_<module> table.
func (m *Module) Migrations() fs.FS {
	// The embed directive roots paths at migrations/; strip the prefix so the
	// runner sees bare driver dirs. The subtree always exists (embedded), so
	// the error is impossible — it is explicitly ignored, never panicked on.
	sub, _ := fs.Sub(migrationsFS, "migrations")
	return sub
}

// AdminManifest declares this module's admin-shell extensions: the read-later
// navigation entry.
func (m *Module) AdminManifest() kernel.AdminExtensionManifest {
	return admin.Manifest()
}

// RegisterRoutes mounts the authenticated reaction surface. Core passes the
// protected router (CSRF + JWT + 1MB pre-chained).
func (m *Module) RegisterRoutes(router chi.Router) {
	router.Get("/content_items/{slug}/reactions", m.handler.GetReactions)
	router.Post("/content_items/{slug}/claps", m.handler.Clap)
	router.Put("/content_items/{slug}/read-later", m.handler.MarkReadLater)
	router.Delete("/content_items/{slug}/read-later", m.handler.UnmarkReadLater)
	router.Get("/my-read-later", m.handler.GetMyReadLater)
}

// RegisterPublicRoutes mounts the anonymous reaction surface. Core passes the
// public router (rate-limited, no auth chain).
func (m *Module) RegisterPublicRoutes(router chi.Router) {
	router.Get("/content_items/{slug}/reactions", m.handler.GetPublicReactions)
}

// Handler exposes the reaction handler for composition-root wiring.
func (m *Module) Handler() *api.ReactionHandler {
	return m.handler
}

// Service exposes the adopted domain service for composition-root wiring. It
// stays valid for the module's lifetime.
func (m *Module) Service() *reactiondomain.Service {
	return m.service
}

// New builds the module, adopting the composition root's wiring. The handler
// is built once here so routes serve the same instance.
func New(opts ...Option) *Module {
	m := &Module{}
	for _, opt := range opts {
		opt(m)
	}
	m.handler = api.NewReactionHandler(m.service, m.content)
	return m
}
