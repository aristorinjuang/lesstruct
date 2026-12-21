// Package assistant is the Lesstruct Assistant module: an admin-facing
// conversational assistant that looks at the site, answers, and proposes
// changes (themes, drafts, comment replies, the site brief) that only run
// when the owner confirms. The domain service orchestrates conversations,
// turns, and proposals over the agent loop and the tool catalog; this
// package is the kernel shell the composition root wires.
package assistant

import (
	"fmt"
	"io/fs"
	"net/http"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/kernel/httpx"
	"github.com/aristorinjuang/lesstruct/modules/assistant/admin"
	"github.com/aristorinjuang/lesstruct/modules/assistant/api"
	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/httprate"
)

const (
	// Name is the registry key for this module.
	Name = "assistant"

	// Version is the module version reported via Module.Version.
	Version = "0.1.0"
)

func keyByPrincipal(r *http.Request) (string, error) {
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok {
		return httprate.KeyByIP(r)
	}
	return principal.ID, nil
}

// Hooks are the host gates the module enforces. Core leaves them nil.
type Hooks = api.Hooks

// Option configures a Module. The composition root supplies every option;
// direct construction without options yields a standalone module that
// serves nothing (Init refuses it).
type Option func(*Module)

// WithService adopts the assistant domain service (composition root).
func WithService(service *assistantdomain.Service) Option {
	return func(m *Module) {
		m.service = service
	}
}

// WithRepository adopts the assistant repository. The service already
// holds it; the module keeps the reference for composition-root access.
func WithRepository(repo assistantdomain.Repository) Option {
	return func(m *Module) {
		m.repository = repo
	}
}

// WithAgent adopts the turn runner (the agent loop).
func WithAgent(runner assistantdomain.TurnRunner) Option {
	return func(m *Module) {
		m.agent = runner
	}
}

// WithTools adopts the tool catalog.
func WithTools(catalog assistantdomain.Catalog) Option {
	return func(m *Module) {
		m.catalog = catalog
	}
}

// WithJobs adopts the background job enqueuer for turns and applies.
func WithJobs(enqueuer api.JobEnqueuer) Option {
	return func(m *Module) {
		m.jobs = enqueuer
	}
}

// WithIsAdmin attaches the admin role seam.
func WithIsAdmin(isAdmin api.IsAdmin) Option {
	return func(m *Module) {
		m.isAdmin = isAdmin
	}
}

// WithPublisher adopts the live event hub.
func WithPublisher(hub *api.Hub) Option {
	return func(m *Module) {
		m.hub = hub
	}
}

// WithHooks attaches the optional host gates.
func WithHooks(hooks Hooks) Option {
	return func(m *Module) {
		m.hooks = hooks
	}
}

// WithHandlerOptions tunes the HTTP handler (stream timing and friends).
func WithHandlerOptions(opts ...api.Option) Option {
	return func(m *Module) {
		m.handlerOpts = append(m.handlerOpts, opts...)
	}
}

// WithSendLimit sets the per-principal send budget (messages per minute)
// applied to the send endpoint.
func WithSendLimit(perMinute int) Option {
	return func(m *Module) {
		m.sendsPerMinute = perMinute
	}
}

// Module is the assistant kernel module.
type Module struct {
	service        *assistantdomain.Service
	repository     assistantdomain.Repository
	agent          assistantdomain.TurnRunner
	catalog        assistantdomain.Catalog
	jobs           api.JobEnqueuer
	isAdmin        api.IsAdmin
	hub            *api.Hub
	hooks          Hooks
	handlerOpts    []api.Option
	sendsPerMinute int
	handler        *api.AssistantHandler
}

// Name returns the registry key.
func (m *Module) Name() string {
	return Name
}

// Version returns the module version.
func (m *Module) Version() string {
	return Version
}

// Requires lists hard dependencies. The assistant stores owner IDs, so
// disabling users disables the assistant with it.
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
		return fmt.Errorf("assistant: service is required")
	}
	if m.jobs == nil {
		return fmt.Errorf("assistant: job enqueuer is required")
	}
	if m.isAdmin == nil {
		return fmt.Errorf("assistant: admin checker is required")
	}
	return nil
}

// Shutdown releases module resources. There are none beyond memory.
func (m *Module) Shutdown() error {
	return nil
}

// Migrations returns the embedded migration filesystem, laid out per
// driver ({sqlite,postgresql,mysql}/000001_assistant.{up,down}.sql). The
// core runner tracks the module in schema_migrations_assistant.
func (m *Module) Migrations() fs.FS {
	sub, _ := fs.Sub(migrationsFS, "migrations")
	return sub
}

// AdminManifest declares this module's admin-shell extensions: the
// Assistant navigation entry.
func (m *Module) AdminManifest() kernel.AdminExtensionManifest {
	return admin.Manifest()
}

// RegisterRoutes mounts the assistant surface. Core passes the protected
// router (CSRF + JWT + 1MB pre-chained); the module adds its own admin
// gate and send limiter.
func (m *Module) RegisterRoutes(router chi.Router) {
	router.Group(func(r chi.Router) {
		r.Use(m.handler.RequireAdmin)
		r.Get("/assistant", m.handler.GetStatus)
		r.Get("/assistant/conversations", m.handler.ListConversations)
		r.Post("/assistant/conversations", m.handler.CreateConversation)
		r.Get("/assistant/conversations/{id}", m.handler.GetConversation)
		r.Patch("/assistant/conversations/{id}", m.handler.UpdateConversation)
		r.Delete("/assistant/conversations/{id}", m.handler.DeleteConversation)
		r.With(m.sendLimiter()).Post("/assistant/conversations/{id}/messages", m.handler.SendMessage)
		r.Get("/assistant/conversations/{id}/messages", m.handler.ListMessages)
		r.Get("/assistant/conversations/{id}/events", m.handler.StreamEvents)
		r.Post("/assistant/messages/{id}/stop", m.handler.StopMessage)
		r.Get("/assistant/proposals", m.handler.ListProposals)
		r.Get("/assistant/proposals/{id}", m.handler.GetProposal)
		r.Post("/assistant/proposals/{id}/confirm", m.handler.ConfirmProposal)
		r.Post("/assistant/proposals/{id}/reject", m.handler.RejectProposal)
		r.Post("/assistant/proposals/{id}/follow-up", m.handler.FollowUp)
		r.Get("/assistant/site-brief", m.handler.GetSiteBrief)
		r.Put("/assistant/site-brief", m.handler.UpdateSiteBrief)
	})
}

func (m *Module) sendLimiter() func(http.Handler) http.Handler {
	limit := m.sendsPerMinute
	if limit <= 0 {
		limit = 10
	}
	return httprate.Limit(limit, time.Minute,
		httprate.WithKeyFuncs(keyByPrincipal),
		httprate.WithLimitHandler(func(w http.ResponseWriter, _ *http.Request) {
			httpx.Error(w, http.StatusTooManyRequests, "rate_limited", "Too many messages sent. Try again in a minute.", nil)
		}),
	)
}

// Handler exposes the assistant handler for composition-root wiring.
func (m *Module) Handler() *api.AssistantHandler {
	return m.handler
}

// Service exposes the adopted domain service for composition-root wiring.
func (m *Module) Service() *assistantdomain.Service {
	return m.service
}

// New builds the module, adopting the composition root's wiring. The
// handler is built once here so routes serve the same instance.
func New(opts ...Option) *Module {
	m := &Module{
		sendsPerMinute: 10,
	}
	for _, opt := range opts {
		opt(m)
	}
	handlerOpts := []api.Option{
		api.WithJobEnqueuer(m.jobs),
		api.WithIsAdmin(m.isAdmin),
		api.WithHooks(m.hooks),
	}
	if m.hub != nil {
		handlerOpts = append(handlerOpts, api.WithHub(m.hub))
	}
	handlerOpts = append(handlerOpts, m.handlerOpts...)
	m.handler = api.NewAssistantHandler(m.service, handlerOpts...)
	return m
}
