// Package blog is the default (blog) edition: every first-party module —
// identity, content engine, media, comment system, SEO, the default theme,
// the SSR engine, AI text generation, and the importers — wired on top of
// the shared composition-root platform. The root main package builds this
// edition; `go install github.com/aristorinjuang/lesstruct@latest` installs it.
package blog

import (
	"cmp"
	"context"
	"fmt"
	"html/template"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/aristorinjuang/lesstruct/internal/api/handlers"
	"github.com/aristorinjuang/lesstruct/internal/app"
	"github.com/aristorinjuang/lesstruct/internal/config"
	mdconv "github.com/aristorinjuang/lesstruct/internal/content/markdown"
	ssg "github.com/aristorinjuang/lesstruct/internal/content/ssg"
	"github.com/aristorinjuang/lesstruct/internal/modules"
	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/kernel/i18n"
	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	"github.com/aristorinjuang/lesstruct/kernel/tiptap"
	"github.com/aristorinjuang/lesstruct/modules/assistant"
	assistantagent "github.com/aristorinjuang/lesstruct/modules/assistant/agent"
	assistantapi "github.com/aristorinjuang/lesstruct/modules/assistant/api"
	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	assistantinfra "github.com/aristorinjuang/lesstruct/modules/assistant/infrastructure"
	assistantstore "github.com/aristorinjuang/lesstruct/modules/assistant/store"
	"github.com/aristorinjuang/lesstruct/modules/comments"
	commentdomain "github.com/aristorinjuang/lesstruct/modules/comments/domain"
	commentstore "github.com/aristorinjuang/lesstruct/modules/comments/store"
	"github.com/aristorinjuang/lesstruct/modules/importers"
	hugo "github.com/aristorinjuang/lesstruct/modules/importers/hugo"
	wordpress "github.com/aristorinjuang/lesstruct/modules/importers/wordpress"
	mediadomain "github.com/aristorinjuang/lesstruct/modules/media/domain"
	modgenmodule "github.com/aristorinjuang/lesstruct/modules/modgen"
	modgendomain "github.com/aristorinjuang/lesstruct/modules/modgen/domain"
	modgenstore "github.com/aristorinjuang/lesstruct/modules/modgen/store"
	plugingenmodule "github.com/aristorinjuang/lesstruct/modules/plugingen"
	plugingendomain "github.com/aristorinjuang/lesstruct/modules/plugingen/domain"
	plugingeninfra "github.com/aristorinjuang/lesstruct/modules/plugingen/infrastructure"
	plugingenstore "github.com/aristorinjuang/lesstruct/modules/plugingen/store"
	posttype "github.com/aristorinjuang/lesstruct/modules/posttypes-basic/domain"
	posttypestore "github.com/aristorinjuang/lesstruct/modules/posttypes-basic/store"
	"github.com/aristorinjuang/lesstruct/modules/reactions"
	reactiondomain "github.com/aristorinjuang/lesstruct/modules/reactions/domain"
	reactionstore "github.com/aristorinjuang/lesstruct/modules/reactions/store"
	"github.com/aristorinjuang/lesstruct/modules/seo"
	sitessr "github.com/aristorinjuang/lesstruct/modules/site-ssr"
	speechmodule "github.com/aristorinjuang/lesstruct/modules/speech"
	speechdomain "github.com/aristorinjuang/lesstruct/modules/speech/domain"
	speechinfra "github.com/aristorinjuang/lesstruct/modules/speech/infrastructure"
	textgenmodule "github.com/aristorinjuang/lesstruct/modules/textgen"
	textgendomain "github.com/aristorinjuang/lesstruct/modules/textgen/domain"
	textgeninfra "github.com/aristorinjuang/lesstruct/modules/textgen/infrastructure"
	themedefault "github.com/aristorinjuang/lesstruct/modules/theme-default"
	themenmodule "github.com/aristorinjuang/lesstruct/modules/themegen"
	themenapi "github.com/aristorinjuang/lesstruct/modules/themegen/api"
	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	themenstore "github.com/aristorinjuang/lesstruct/modules/themegen/store"
	"github.com/aristorinjuang/lesstruct/pkg/assistantwire"
)

// loadUICatalog loads the embedded UI translation catalog for the
// configured languages. A missing catalog is fatal: every public page needs
// it for engine-generated listing strings and theme translations.
func loadUICatalog(languages []string) *i18n.Catalog {
	catalog, err := i18n.NewCatalog(i18n.Embedded(), languages)
	if err != nil {
		log.Fatalf("Failed to load UI translations: %v", err)
	}
	return catalog
}

// siteSSRConfig projects the operator's [site_config] block onto the SSR
// engine's SiteConfig: every identity field the themes read, nothing else.
// The ratio arrives pre-validated from LoadSiteConfig and is typed as
// template.CSS so the storefront layout emits it verbatim in its <style>.
func siteSSRConfig(siteConfig config.SiteConfig) sitessr.SiteConfig {
	return sitessr.SiteConfig{
		Name:              siteConfig.Name,
		Logo:              siteConfig.Logo,
		Favicon:           siteConfig.Favicon,
		ProductImageRatio: template.CSS(siteConfig.ProductImageRatio),
		HeroImage:         siteConfig.HeroImage,
		HeroTitle:         siteConfig.HeroTitle,
		HeroSubtitle:      siteConfig.HeroSubtitle,
	}
}

// resolveBodyImageVariants projects a media record's thumbnail variants onto
// the renderer seam, sorted ascending by width. The original is never
// appended: srcset carries variants only and src stays the original URL.
func resolveBodyImageVariants(m *mediadomain.Media) []tiptap.ImageVariant {
	if m == nil {
		return nil
	}
	if len(m.Variants) == 0 {
		return nil
	}
	result := make([]tiptap.ImageVariant, 0, len(m.Variants))
	for _, v := range m.Variants {
		if v.URL == "" || v.Width <= 0 {
			continue
		}
		result = append(result, tiptap.ImageVariant{
			URL:    v.URL,
			Width:  v.Width,
			Height: v.Height,
		})
	}
	slices.SortFunc(result, func(a, b tiptap.ImageVariant) int {
		if c := cmp.Compare(a.Width, b.Width); c != 0 {
			return c
		}
		return strings.Compare(a.URL, b.URL)
	})
	return result
}

// reactionsConfigExtra projects the [reactions] block onto the public
// /api/v1/config payload the admin SPA reads.
func reactionsConfigExtra(cfg config.ReactionsConfig) map[string]any {
	return map[string]any{
		"enabled":    cfg.IsEnabled(),
		"clap":       cfg.IsClapEnabled(),
		"readLater":  cfg.IsReadLaterEnabled(),
		"maxClaps":   cfg.EffectiveMaxClaps(),
		"showCounts": cfg.IsShowCountsEnabled(),
	}
}

// reactionsConfigBlocks builds the config-extras closure for the reactions
// block. The closure consults the registry at call time (after the [modules]
// cascade): when the reactions module is absent it reports the block as
// disabled so the admin SPA hides the surface and the routes stay unmounted.
func reactionsConfigBlocks(registry *kernel.Registry, cfg config.ReactionsConfig) func() map[string]any {
	return func() map[string]any {
		if registry == nil {
			return map[string]any{"reactions": reactionsConfigExtra(cfg)}
		}
		if _, ok := registry.Get(reactions.Name); !ok {
			return map[string]any{
				"reactions": map[string]any{
					"enabled":    false,
					"clap":       false,
					"readLater":  false,
					"maxClaps":   cfg.EffectiveMaxClaps(),
					"showCounts": cfg.IsShowCountsEnabled(),
				},
			}
		}
		return map[string]any{"reactions": reactionsConfigExtra(cfg)}
	}
}

// state carries the edition-built services and modules between the Wire and
// Mount hooks. Everything here is blog-specific — none of it exists in the
// leaner editions' binaries.
type state struct {
	commentService *commentdomain.Service

	commentsModule   *comments.Module
	postTypeCounter  *postTypeContentCounter
	assistantService *assistantdomain.Service
	reactionsService *reactiondomain.Service
	reactionsConfig  config.ReactionsConfig
	seoModule        *seo.Module
	textgenModule    *textgenmodule.Module
	themegenModule   *themenmodule.Module
	plugingenModule  *plugingenmodule.Module
	modgenModule     *modgenmodule.Module
	speechModule     *speechmodule.Module
	importersModule  *importers.Module

	theme *sitessr.Theme

	// Live SSR surfaces for hot theme reload (2b): set in Mount, swapped
	// in place by Reload without remounting routes.
	templates        *sitessr.Templates
	staticFiles      *sitessr.StaticFilesHandler
	rootHandler      *sitessr.ThemeRootHandler
	textgenRefresher func(baseCSS, styleCSS string)
	cfg              *config.Config

	// validator composes the domain theme checks with template render
	// validation. Boot, hot reload, and activation all share it.
	validator themegendomain.ThemeValidator

	// snapshotSlugs and snapshotCatalog feed the admin theme snapshots:
	// the installed theme's homepage rendered with populated sample data.
	// Set in Mount alongside the live surfaces.
	snapshotSlugs   []string
	snapshotCatalog *i18n.Catalog

	// Live preview (v1.5): per-request theme resolution via a signed
	// cookie. previewBuilder builds a full handler stack for a theme and
	// is set in Mount; previews caches built stacks by theme directory.
	previewKey     []byte
	previewSecure  bool
	previews       *previewCache
	previewBuilder func(theme *sitessr.Theme) (http.Handler, *sitessr.StaticFilesHandler, error)

	themeProvider kernel.ThemeProvider
}

// wire constructs the blog modules on top of the platform services and fills
// the optional handler surfaces the edition owns.
func (s *state) wire(core *app.Core) error {
	hs := core.Handlers()
	cfg := core.Cfg
	s.cfg = cfg

	// Comments live in their module since Phase 3.3b: the service is built on
	// the per-driver comment repository with the content-backed AllowComments
	// gate, and the site-ssr reader (built in Mount) reads comments through it.
	commentRepo := commentstore.New(core.DB, core.Dialect)
	s.commentService = commentdomain.NewService(
		commentRepo,
		commentdomain.WithAllowCommentsChecker(NewAllowCommentsChecker(core.ContentService)),
	)
	core.UserCleaners = append(core.UserCleaners, s.commentService)

	s.commentsModule = comments.New(
		comments.WithService(s.commentService),
		comments.WithContentResolver(NewBrowserContentResolver(core.ContentService)),
		comments.WithAgentContentLookup(NewAgentContentLookup(core.ContentService)),
		comments.WithRoles(NewCommentRoleCapabilities(core.RoleService)),
		comments.WithAgentRoles(NewAgentCommentRoleCapabilities(core.RoleService)),
		comments.WithLogger(modules.NewLogger(core.Logger)),
	)
	core.Candidates = append(core.Candidates, s.commentsModule)
	hs.CommentBrowser = s.commentsModule.BrowserHandler()
	hs.CommentAgent = s.commentsModule.AgentHandler()

	if err := s.wirePostTypes(core); err != nil {
		return err
	}

	if err := s.wireReactions(core); err != nil {
		return err
	}

	s.seoModule = seo.New(
		seo.WithPages(NewSEOPublishedPages(core.ContentService)),
		seo.WithBaseURL(core.BaseURL),
		seo.WithHeadless(core.HeadlessEnabled),
		seo.WithLogger(modules.NewLogger(core.Logger)),
	)
	core.Candidates = append(core.Candidates, s.seoModule)
	hs.SEO = s.seoModule.Handler()

	// v1 module system (Phase 3.5a): the edition's theme ships its layouts and
	// static assets as the ThemeProvider artifact. The module takes no
	// options — the artifact is static. The commerce edition supplies the
	// storefront theme in place of the default one.
	themeModule := s.themeProvider
	if themeModule == nil {
		themeModule = themedefault.New()
	}
	core.Candidates = append(core.Candidates, themeModule)
	// The artifact installs immediately (not only in the ThemeProvider loop
	// after InitAll): code below — ReadThemeStyles for the textgen service —
	// needs the embedded filesystem long before the registry transition.
	// Mount re-reads templates after the loop; the installer keeps the
	// post-InitAll install authoritative.
	core.ThemeInstaller = sitessr.SetEmbeddedFS
	sitessr.SetEmbeddedFS(themeModule.ThemeFiles())
	sitessr.SetThemeFuncs(themeModule.ThemeFuncs())
	if pageProvider, ok := themeModule.(kernel.ThemePageProvider); ok {
		sitessr.SetThemePages(pageProvider.ThemePages())
	} else {
		sitessr.SetThemePages(nil)
	}

	// v1 module system (Phase 3.5c): the site-ssr engine registers its
	// lifecycle and content seam.
	core.Candidates = append(core.Candidates, sitessr.New())

	// Initialize theme for content site (templates and static files).
	// Built here — ahead of module registration — so the textgen module
	// adopts the active theme's styles instead of a nil placeholder.
	// Precedence: THEME_DIR wins (legacy manual override), then [theme]
	// active at THEMES_DIR/<name>, otherwise the embedded default. A broken
	// active theme logs a warning and falls back to embedded (never bricks
	// startup); the flag surfaces on /api/health.
	//
	// The validator composes the domain CSS/file checks with template parse +
	// smoke render against the real site-ssr stack. The same instance runs at
	// boot, on hot reload, and before install/activation.
	themeValidator := newThemeValidator(core.PostTypeSlugs)
	s.validator = themeValidator
	theme, themeFailed, themeErr := resolveActiveTheme(cfg, themeValidator)
	if themeErr != nil {
		log.Printf("Warning: %v, using embedded default", themeErr)
	}
	s.theme = theme
	core.ThemeValidationFailed = themeFailed

	// Read the active theme's minified base.css + style.css so AI-generated
	// HTML/CSS reuses the site's design tokens and component classes instead
	// of inventing off-brand styles.
	themeBaseCSS, themeStyleCSS := sitessr.ReadThemeStyles(s.theme)

	// Initialize AI text generation service
	var textGenService textgendomain.TextGenerationService
	if cfg.IsTextGenerationEnabled() {
		textGenService = textgeninfra.NewOpenAITextService(
			cfg.AITextGenerationAPIKey,
			cfg.AITextGenerationBaseURL,
			cfg.AITextGenerationModel,
			themeBaseCSS,
			themeStyleCSS,
		)
	}
	// v1 module system (Phase 3.6b): the real textgen module adopts the
	// OpenAI-compatible service and the media library for context injection.
	// Core mounts the handler explicitly (see Module.Handler): the
	// textGenEnabled feature flag gates mounting.
	s.textgenModule = textgenmodule.New(
		textgenmodule.WithService(textGenService),
		textgenmodule.WithMediaLister(core.MediaService),
		textgenmodule.WithLogger(modules.NewLogger(core.Logger)),
		textgenmodule.WithRoles(NewTextGenRoleCapabilities(core.RoleService)),
	)
	core.Candidates = append(core.Candidates, s.textgenModule)
	hs.TextGen = s.textgenModule.Handler()

	// The refresher re-bakes the textgen HTML system prompt from the active
	// theme's styles after a hot reload. Without a generation service it
	// stays nil and reload skips it.
	if textGenService != nil {
		if svc, ok := textGenService.(*textgeninfra.OpenAITextService); ok {
			s.textgenRefresher = svc.RefreshThemeStyles
		}
	}

	// Initialize AI theme generation service. The system prompt grounds on the
	// active edition's readable sources (stylesheets always, page templates
	// when the brief opts in); without sources it generates from the distilled
	// contract alone. The edition-side validator adds template parse and
	// smoke-render checks to the domain file/CSS gate. Theme management
	// (list/download/activate/deactivate/snapshot) is generation-independent:
	// the service is always built and only the generation backend stays gated
	// on the AI key, so the Themes surface works without one.
	themGenEdition := themegendomain.EditionBlog
	if s.themeProvider != nil && s.themeProvider.Name() == "theme-storefront" {
		themGenEdition = themegendomain.EditionStorefront
	}
	generation := newThemeGeneration(cfg)
	themeSources := themeBaseCSS
	if themeStyleCSS != "" {
		themeSources += "\n--- style ---\n" + themeStyleCSS
	}
	activation := NewThemeActivation(cfg)
	store := themenstore.NewStore(cfg.ThemesRoot(), func() string {
		return activation.ActiveTheme(context.Background())
	}, func() string {
		return cfg.ThemeDir
	})
	// The generation service receives the same material the prompts used
	// to bake in: the active stylesheets plus the edition's page
	// templates. The service decides per brief whether templates matter.
	sources := themegendomain.NewThemeSources(
		themeSources,
		readThemeTemplateSources(themeModule.ThemeFiles()),
	)
	themenService := themegendomain.NewService(
		generation,
		themeValidator,
		store,
		func(context.Context, themegendomain.Edition) themegendomain.ThemeSources {
			return sources
		},
		themGenEdition,
	)
	// Live preview (v1.5): the cookie-signing key is derived from the
	// server secret once — the raw secret never leaves config — and Secure
	// mirrors the site origin. The preview cache starts empty.
	s.previewKey = themenapi.DerivePreviewKey(cfg.JWTSecret)
	s.previewSecure = strings.HasPrefix(strings.ToLower(cfg.SiteURL), "https://")
	s.previews = newPreviewCache()

	s.themegenModule = themenmodule.New(
		themenmodule.WithService(themenService),
		themenmodule.WithActivations(activation),
		themenmodule.WithReloader(s),
		themenmodule.WithPreviewKey(s.previewKey, s.previewSecure),
		themenmodule.WithSnapshotRenderer(s),
		themenmodule.WithEdition(themGenEdition),
		themenmodule.WithLogger(modules.NewLogger(core.Logger)),
		themenmodule.WithRoles(NewThemeGenRoleCapabilities(core.RoleService)),
	)
	core.Candidates = append(core.Candidates, s.themegenModule)
	hs.ThemGen = s.themegenModule.Handler()

	// Initialize AI plugin generation service. The prompt grounds on the
	// distilled SDK contract plus the hook payload example; without sources
	// it generates from the distilled contract alone. v1 ships generate →
	// validate → repair → store as source projects under plugins/src.
	// Project management (list/download/delete) and the installed-plugin
	// status read are generation-independent: the service is always built
	// and only the generation backend stays gated on the AI key, so the
	// Plugins surface works without one.
	plugenGeneration := newPluginGeneration(cfg)
	pluginProjectStore := plugingenstore.NewStore("plugins/src", "plugins")
	pluginSources := plugingendomain.NewPluginSources("", "")
	var plugenBuilder plugingendomain.Builder
	if cfg.PluginBuildEnabled {
		if _, err := exec.LookPath(cfg.TinyGoPath); err != nil {
			log.Printf("Warning: PLUGIN_BUILD_ENABLED is set but TinyGo was not found (%s): plugin builds answer 503 build_unavailable", cfg.TinyGoPath)
		} else {
			plugenBuilder = plugingeninfra.NewTinyGoBuilder(cfg.TinyGoPath, "plugins", cfg.PluginBuildTimeout, cfg.DevMode, nil)
		}
	}
	plugenService := plugingendomain.NewServiceWithBuilder(
		plugenGeneration,
		plugingendomain.NewValidator(),
		pluginProjectStore,
		plugenBuilder,
		func(context.Context) plugingendomain.PluginSources {
			return pluginSources
		},
	)
	core.PluginBuildReady = plugenBuilder != nil
	s.plugingenModule = plugingenmodule.New(
		plugingenmodule.WithService(plugenService),
		plugingenmodule.WithStatusReader(NewPluginStatusReader(core.PluginSystem)),
		plugingenmodule.WithBuildTimeout(cfg.PluginBuildTimeout),
		plugingenmodule.WithLogger(modules.NewLogger(core.Logger)),
		plugingenmodule.WithRoles(NewPluginGenRoleCapabilities(core.RoleService)),
	)
	core.Candidates = append(core.Candidates, s.plugingenModule)
	hs.PlugGen = s.plugingenModule.Handler()

	// Initialize AI module generation service. The prompt grounds on the
	// distilled module contract plus the host kernel version for the go.mod
	// pin; without sources it generates from the distilled contract alone.
	// v1 ships generate → validate → repair → stage as inert source
	// projects under modules-gen: Tier 1 modules link at compile time, so
	// there is no runtime install — the download ships an INSTALL.md with
	// the custom-edition wiring and rebuild steps. Project management
	// (list/download/delete) is generation-independent: the service is
	// always built and only the generation backend stays gated on the AI
	// key, so the Modules surface works without one.
	modKernelVersion := resolveKernelVersion()
	if modKernelVersion == "" {
		// Workspace and dev-checkout builds report no kernel version via
		// build info; fall back to the checkout's own go.mod require so
		// generated modules still pin the kernel the tree builds against.
		if cwd, err := os.Getwd(); err == nil {
			modKernelVersion = resolveKernelVersionFromGoMod(cwd)
		}
		if modKernelVersion == "" {
			log.Printf("Warning: host kernel version is unknown: generated go.mod files will not pin a kernel version")
		}
	}
	modgenGeneration := newModuleGeneration(cfg)
	moduleProjectStore := modgenstore.NewStore("modules-gen", modKernelVersion)
	var modgenApplier modgendomain.Applier
	if modApplier, ready := newModuleApplier(cfg, modKernelVersion); ready {
		modgenApplier = modApplier
		core.ModuleApplyReady = true
	}
	modgenService := modgendomain.NewServiceWithApplier(
		modgenGeneration,
		modgendomain.NewValidatorWithKernelVersion(modKernelVersion),
		moduleProjectStore,
		modgenApplier,
		newModuleSources(modKernelVersion),
	)
	s.modgenModule = modgenmodule.New(
		modgenmodule.WithService(modgenService),
		modgenmodule.WithLogger(modules.NewLogger(core.Logger)),
		modgenmodule.WithRoles(NewModGenRoleCapabilities(core.RoleService)),
	)
	core.Candidates = append(core.Candidates, s.modgenModule)
	hs.ModGen = s.modgenModule.Handler()

	// Initialize speech-to-text service (voice dictation). The Meta adapter
	// is the default; the OpenAI-compatible adapter serves Whisper, Groq,
	// and self-hosted endpoints. Dictation needs the text generation
	// service too (the transcript is enhanced into content) — textGenService
	// is nil-safe here because the speech routes stay unmounted unless both
	// AI keys are configured.
	var speechService speechdomain.SpeechToTextService
	if cfg.IsSpeechToTextEnabled() {
		if cfg.AISpeechToTextProvider == config.SpeechToTextProviderOpenAI {
			speechService = speechinfra.NewOpenAISpeechService(
				cfg.AISpeechToTextAPIKey,
				cfg.AISpeechToTextBaseURL,
				cfg.AISpeechToTextModel,
				nil,
			)
		} else {
			speechService = speechinfra.NewMetaSpeechService(
				cfg.AISpeechToTextAPIKey,
				cfg.AISpeechToTextBaseURL,
				cfg.AISpeechToTextModel,
				nil,
			)
		}
	}
	// v1 module system: the real speech module adopts the transcription
	// service and the text generation service as its enhancer. Core mounts
	// the handler explicitly (see Module.Handler): the speechEnabled feature
	// flag gates mounting.
	s.speechModule = speechmodule.New(
		speechmodule.WithTranscriber(speechService),
		speechmodule.WithEnhancer(textGenService),
		speechmodule.WithLogger(modules.NewLogger(core.Logger)),
		speechmodule.WithRoles(NewSpeechRoleCapabilities(core.RoleService)),
	)
	core.Candidates = append(core.Candidates, s.speechModule)
	hs.Speech = s.speechModule.Handler()

	// Initialize WordPress importer (admin-only content migration)
	wordpressDownloader := wordpress.NewMediaDownloader(
		&http.Client{Timeout: 30 * time.Second},
		core.MediaService,
	)
	wordpressResolver := wordpress.NewUserResolver(
		NewWordPressUserProvisioner(core.UserRepo),
		modules.NewLogger(core.Logger),
	)
	wordpressImporter := wordpress.NewImporter(
		core.ContentService,
		wordpressDownloader,
		wordpressResolver,
		core.PostTypeService,
		core.PrimaryLanguage,
		core.Logger,
	)

	// Initialize Hugo importer (admin-only content migration)
	hugoImporter := hugo.NewImporter(
		core.ContentService,
		core.AliasService,
		core.ContentService,
		core.MediaService,
		wordpressDownloader,
		core.PrimaryLanguage,
		core.Logger,
	)

	// v1 module system (Phase 3.7d): the real importers module adopts both
	// importers and builds the handlers once, so the browser and agent
	// realms share the same instances and job stores. Core mounts the
	// handlers explicitly (see Module.WordPressHandler/HugoHandler): the
	// surface spans the browser admin group and the agent realm, which a
	// single RegisterRoutes call cannot express.
	s.importersModule = importers.New(
		importers.WithWordPressImporter(wordpressImporter),
		importers.WithHugoImporter(hugoImporter),
		importers.WithMaxImportBytes(cfg.ImportMaxSize()),
		importers.WithWordPressTimeout(cfg.WordPressImportTimeout),
		importers.WithHugoTimeout(cfg.HugoImportTimeout),
		importers.WithLogger(modules.NewLogger(core.Logger)),
	)
	core.Candidates = append(core.Candidates, s.importersModule)
	hs.WordPress = s.importersModule.WordPressHandler()
	hs.Hugo = s.importersModule.HugoHandler()

	if err := s.wireAssistant(core); err != nil {
		return err
	}

	return nil
}

// wirePostTypes turns runtime post types on for the platform registry:
// the SQL store becomes the service's repository and the content counter
// backs the delete and field-removal guards. A reference checker built
// from the startup configuration ([[role]] post_types and [reactions]
// post_types) backs the delete guard, so a type configuration still
// names cannot be deleted out from under the next start. The adopted
// service is shared with the module handler and the content engine, so
// the switch applies everywhere at once. Stored rows are loaded in
// Mount, after the module migrations have run. When the
// posttypes-basic module is disabled in config its migrations never
// run, so wiring (and the Mount load) is skipped entirely: the
// registry keeps its pre-runtime in-memory behaviour.
func (s *state) wirePostTypes(core *app.Core) error {
	if core.Cfg != nil {
		modulesCfg, err := config.LoadModules(core.Cfg)
		if err != nil {
			return fmt.Errorf("loading modules config for post types: %w", err)
		}
		if modulesCfg.IsDisabled("posttypes-basic") {
			return nil
		}
	}
	if core.PostTypeService == nil {
		return fmt.Errorf("post type service is not built")
	}
	reactionsCfg := config.ReactionsConfig{}
	if core.Cfg != nil {
		var err error
		reactionsCfg, err = config.LoadReactions(core.Cfg)
		if err != nil {
			return fmt.Errorf("loading reactions config for post type references: %w", err)
		}
	}
	refsBySlug := map[string][]string{}
	if core.RoleService != nil {
		for _, r := range core.RoleService.GetAll() {
			for _, slug := range r.PostTypes {
				refsBySlug[slug] = append(refsBySlug[slug], fmt.Sprintf("[[role]] %q", r.Name))
			}
		}
	}
	for _, slug := range reactionsCfg.PostTypes {
		refsBySlug[slug] = append(refsBySlug[slug], "[reactions]")
	}
	for slug := range refsBySlug {
		slices.Sort(refsBySlug[slug])
	}
	checker := func(slug string) ([]string, error) {
		refs := refsBySlug[slug]
		if len(refs) == 0 {
			return nil, nil
		}
		return slices.Clone(refs), nil
	}
	posttype.WithRepository(posttypestore.New(core.DB, core.Dialect))(core.PostTypeService)
	posttype.WithLogger(modules.NewLogger(core.Logger))(core.PostTypeService)
	s.postTypeCounter = NewPostTypeContentCounter(core.ContentService, core.DB, core.Dialect)
	posttype.WithContentCounter(s.postTypeCounter)(core.PostTypeService)
	posttype.WithReferenceChecker(checker)(core.PostTypeService)
	return nil
}

// loadStoredPostTypes registers the persisted runtime types into the
// platform registry (stored rows win over config types) and refreshes
// the slug snapshot the edition mounts its templates from. Mount calls
// it first: module migrations have run by then, so the table exists.
func (s *state) loadStoredPostTypes(core *app.Core) error {
	if core.PostTypeService == nil {
		return nil
	}
	if _, err := core.PostTypeService.LoadStored(); err != nil {
		return err
	}
	seen := make(map[string]bool, len(core.PostTypeSlugs))
	for _, slug := range core.PostTypeSlugs {
		seen[slug] = true
	}
	for _, pt := range core.PostTypeService.GetAll() {
		if !seen[pt.Slug] {
			core.PostTypeSlugs = append(core.PostTypeSlugs, pt.Slug)
		}
	}
	return nil
}

// wireReactions builds the reactions module on top of the platform services:
// store, service over the content seams, and module registration. An unknown
// post_types slug fails startup. Enabled=false skips registration, leaving
// the reaction routes unmounted (they answer 404); the config block reports
// the module as disabled. It sets hs.ConfigExtras to the reactions block
// (the commerce edition chains it).
func (s *state) wireReactions(core *app.Core) error {
	cfg, err := config.LoadReactions(core.Cfg)
	if err != nil {
		return err
	}
	s.reactionsConfig = cfg
	if len(cfg.PostTypes) > 0 {
		for _, slug := range cfg.PostTypes {
			if !slices.Contains(core.PostTypeSlugs, slug) {
				return fmt.Errorf("invalid [reactions] post_types %q: unknown post type", slug)
			}
		}
	}
	store := reactionstore.New(core.DB, core.Dialect)
	service := reactiondomain.NewService(
		store,
		reactiondomain.WithContentLookup(NewReactionsContentLookup(core.ContentService)),
		reactiondomain.WithContentProjector(NewReactionsContentProjector(core.ContentService)),
		reactiondomain.WithConfig(reactiondomain.Config{
			Enabled:          cfg.IsEnabled(),
			ClapEnabled:      cfg.IsClapEnabled(),
			ReadLaterEnabled: cfg.IsReadLaterEnabled(),
			MaxClaps:         cfg.EffectiveMaxClaps(),
			ShowCounts:       cfg.IsShowCountsEnabled(),
			PostTypes:        cfg.PostTypes,
		}),
	)
	s.reactionsService = service
	core.UserCleaners = append(core.UserCleaners, service)
	hs := core.Handlers()
	previous := hs.ConfigExtras
	blocks := reactionsConfigBlocks(core.Registry, cfg)
	hs.ConfigExtras = app.ChainConfigExtras(previous, blocks)
	if !cfg.IsEnabled() {
		return nil
	}
	module := reactions.New(
		reactions.WithService(service),
		reactions.WithContentResolver(NewReactionsContentResolver(core.ContentService)),
	)
	core.Candidates = append(core.Candidates, module)
	return nil
}

// wireAssistant builds the assistant module when a chat key resolves and
// the gate is open: store, tool catalog over the platform ports, the
// streaming client, the agent loop, and the jobs adapter. It runs after
// the generators so the theme port can adopt the themegen service. A
// disabled gate (or no key) skips registration entirely; core.AssistantReady
// stays false and /api/health reports the assistant off.
func (s *state) wireAssistant(core *app.Core) error {
	cfg := core.Cfg
	if !cfg.IsAssistantEnabled() {
		return nil
	}
	repo := assistantstore.New(core.DB, core.Dialect)
	apiKey := cfg.AIAssistantAPIKey
	if apiKey == "" {
		apiKey = cfg.AITextGenerationAPIKey
	}
	client := assistantinfra.NewOpenAIChatService(
		apiKey,
		cfg.EffectiveAssistantBaseURL(),
		cfg.EffectiveAssistantModel(),
		assistantinfra.WithReasoningEffort(cfg.EffectiveAssistantReasoningEffort()),
		assistantinfra.WithMaxCompletionTokens(cfg.EffectiveAssistantMaxCompletionTokens()),
	)
	edition := themegendomain.EditionBlog
	if s.themeProvider != nil && s.themeProvider.Name() == "theme-storefront" {
		edition = themegendomain.EditionStorefront
	}
	themeService := s.themegenModule.Service()
	// One implementation, two hosts: the ports live in pkg/assistantwire
	// so a host outside this module composes the same catalog. The
	// edition passes its own collaborators behind the package's seams;
	// the counter stays a true nil interface when the posttypes module
	// is disabled, so the port answers "not available" instead of
	// dereferencing a typed nil.
	var counter assistantwire.PostTypeContentCounter
	if s.postTypeCounter != nil {
		counter = s.postTypeCounter
	}
	catalog := assistantwire.NewCatalog(assistantwire.Deps{
		Activation:        NewThemeActivation(cfg),
		Briefs:            repo,
		PostTypes:         core.PostTypeService,
		PostTypeCounter:   counter,
		CommentsEnabled:   core.CommentsEnabled,
		HeadlessEnabled:   core.HeadlessEnabled,
		PrimaryLanguage:   core.PrimaryLanguage,
		ThemeService:      themeService,
		ThemeEdition:      edition,
		ThemeReloader:     s.Reload,
		Content:           core.ContentService,
		MarkdownConverter: mdconv.Convert,
		CommentService:    s.commentService,
		PluginService:     s.plugingenModule.Service(),
		ModuleService:     s.modgenModule.Service(),
	})
	// Core leaves the host hooks empty; a host edition fills them for
	// plan gating and prompt sources (design §13).
	hooks := assistantapi.Hooks{}
	loop := assistantagent.NewAgent(
		client,
		catalog,
		assistantagent.WithMaxReadRounds(cfg.AssistantMaxReadRounds),
		assistantagent.WithSources(hooks.AssistantSources),
	)
	hub := assistantapi.NewHub()
	service := assistantdomain.NewService(
		repo,
		assistantdomain.WithTurnRunner(loop),
		assistantdomain.WithCatalog(catalog),
		assistantdomain.WithPublisher(hub),
		assistantdomain.WithLogger(modules.NewLogger(core.Logger)),
		assistantdomain.WithConfig(assistantdomain.Config{
			Enabled:                 true,
			MaxReadRounds:           cfg.AssistantMaxReadRounds,
			MaxContextMessages:      cfg.AssistantMaxContextMessages,
			DailyTokens:             cfg.AssistantDailyTokens,
			MaxConversationsPerUser: cfg.AssistantMaxConversationsPerUser,
			SendsPerMinute:          cfg.AssistantSendsPerMinute,
		}),
	)
	turnBudget := (cfg.AssistantMaxReadRounds + 2) * int(client.CallWindow().Seconds())
	applyBudget := 600
	budget := max(
		themeService.GenerationBudget(),
		themeService.ReviseBudget(),
		s.plugingenModule.Service().GenerationBudget(),
		s.plugingenModule.Service().ReviseBudget(),
		s.modgenModule.Service().GenerationBudget(),
		s.modgenModule.Service().ReviseBudget(),
	)
	if budget > 0 {
		applyBudget = int(budget.Seconds())
	}
	runner := jobs.NewRunner(jobs.NewMemoryStore(), jobs.WithLogger(modules.NewLogger(core.Logger)))
	module := assistant.New(
		assistant.WithService(service),
		assistant.WithRepository(repo),
		assistant.WithAgent(loop),
		assistant.WithTools(catalog),
		assistant.WithJobs(assistantwire.NewAssistantJobs(runner, service, turnBudget, applyBudget)),
		assistant.WithIsAdmin(core.RoleService),
		assistant.WithPublisher(hub),
		assistant.WithHooks(hooks),
		assistant.WithSendLimit(cfg.AssistantSendsPerMinute),
	)
	s.assistantService = service
	core.UserCleaners = append(core.UserCleaners, service)
	core.Candidates = append(core.Candidates, module)
	core.AssistantReady = true
	return nil
}

// mount builds the SSR surface after InitAll: templates, renderer, the
// content-page handler, static files, alias redirects, and the static-site
// generator. It needs the post-cascade comments flag, the public-field
// registry, and the installed theme artifact — all platform-set by now.
func (s *state) mount(core *app.Core) error {
	hs := core.Handlers()
	cfg := core.Cfg

	// Mount runs after module migrations, so the post_types table
	// exists: register the stored runtime types before anything reads
	// the slug snapshot below. A load failure here is fatal — running
	// without the stored types would let a create with the same slug
	// silently overwrite the stored row.
	if err := s.loadStoredPostTypes(core); err != nil {
		return fmt.Errorf("loading stored post types: %w", err)
	}

	// Mount runs after module migrations, so the assistant tables exist:
	// fail any turn or apply a restart stranded in the in-memory job
	// store instead of leaving it pending/applying forever.
	if s.assistantService != nil {
		if err := s.assistantService.SweepStuck(context.Background()); err != nil {
			log.Printf("Warning: failed to sweep interrupted assistant work: %v", err)
		}
	}

	uiCatalog := loadUICatalog(core.Languages)
	s.snapshotCatalog = uiCatalog
	s.snapshotSlugs = core.PostTypeSlugs

	// Initialize content site templates and renderer
	contentTemplates, err := sitessr.NewTemplates(s.theme, uiCatalog, core.PostTypeSlugs...)
	if err != nil {
		log.Fatalf("Failed to load content templates: %v", err)
	}
	s.templates = contentTemplates
	tiptapRenderer := tiptap.NewRenderer(func(src string) []tiptap.ImageVariant {
		hash := mediadomain.ExtractHashFromURL(src)
		if hash == "" {
			return nil
		}
		m, err := core.MediaRepo.FindByHashPrefix(context.Background(), hash)
		if err != nil {
			log.Printf("WARNING: FindByHashPrefix failed for hash %q: %v", hash, err)
			return nil
		}
		if m == nil {
			return nil
		}
		return resolveBodyImageVariants(m)
	})
	userProvider := sitessr.NewUserRepoAdapter(func(ctx context.Context, username string) (*sitessr.UserBasicInfo, error) {
		user, err := core.UserRepo.GetUserByUsername(ctx, username)
		if err != nil {
			return nil, err
		}
		if user == nil {
			return nil, nil
		}
		var avatarURL string
		if user.ProfilePicture != "" {
			avatarURL = core.ProfilePicture.GetURL(user.ProfilePicture)
		}
		return &sitessr.UserBasicInfo{
			Name:           user.Name,
			Username:       user.Username,
			CustomFields:   user.CustomFields,
			ProfilePicture: avatarURL,
		}, nil
	})

	homepageSections, err := config.LoadHomepageSections(cfg)
	if err != nil {
		log.Printf("Warning: Failed to load homepage sections config, continuing without sections: %v", err)
		homepageSections = nil
	}
	ssrSections := make([]sitessr.HomepageSection, 0, len(homepageSections))
	for _, section := range homepageSections {
		ssrSections = append(ssrSections, sitessr.HomepageSection{
			PostType:      section.PostType,
			Limit:         section.Limit,
			Offset:        section.Offset,
			Title:         section.Title,
			TitleID:       section.TitleID,
			Description:   section.Description,
			DescriptionID: section.DescriptionID,
		})
	}

	siteConfig, err := config.LoadSiteConfig(cfg)
	if err != nil {
		return err
	}
	ssrSiteConfig := siteSSRConfig(siteConfig)

	ssrReader := NewSiteSSRContentReader(core.ContentService, s.commentService)
	contentPageHandler := sitessr.NewContentPageHandler(
		ssrReader,
		core.PostTypeService,
		core.PostTypeService,
		userProvider,
		contentTemplates,
		tiptapRenderer,
		core.MediaRepo,
		core.Languages,
		ssrSections,
		ssrSiteConfig,
		cfg.PostPerPage,
		core.CommentsEnabled,
		core.RegistrationEnabled,
	)
	contentPageHandler = contentPageHandler.WithPublicFieldRegistry(core.PublicFieldRegistry)
	contentPageHandler = contentPageHandler.WithBaseURL(core.BaseURL)
	contentPageHandler = contentPageHandler.WithUICatalog(uiCatalog)

	// Legal chrome (round 6): the same boot-time resolution the consent
	// gates use drives the banner link, the consent checkboxes, and the nav
	// placement. Rendering still re-resolves the published page set per
	// request, so a newly published legal page links immediately.
	contentPageHandler.Assembler().WithLegal(sitessr.LegalOptions{
		Overrides:           core.LegalOverrides,
		Nav:                 core.LegalNav,
		CheckoutConsent:     core.CheckoutConsent,
		RegistrationConsent: core.RegistrationConsent,
		CookieNotice:        core.LegalNotice,
	})

	// The sanitizer's iframe allowlist mirrors the CSP frame-src directive
	// (platform-set) so embeds the CSP allows to be framed are also allowed
	// through the HTML sanitizer on every path.
	contentPageHandler = contentPageHandler.WithIFrameHosts(core.IFrameHosts...)
	s.attachReactions(core, contentPageHandler.Assembler())

	// Live preview (v1.5): builds a full handler stack for an installed
	// theme on demand. The preview cache calls it on a miss; failures fall
	// back to the main surfaces, so a broken preview never breaks rendering.
	s.previewBuilder = func(theme *sitessr.Theme) (http.Handler, *sitessr.StaticFilesHandler, error) {
		previewTemplates, err := sitessr.NewTemplates(theme, uiCatalog, core.PostTypeSlugs...)
		if err != nil {
			return nil, nil, err
		}
		previewHandler := sitessr.NewContentPageHandler(
			ssrReader,
			core.PostTypeService,
			core.PostTypeService,
			userProvider,
			previewTemplates,
			tiptapRenderer,
			core.MediaRepo,
			core.Languages,
			ssrSections,
			ssrSiteConfig,
			cfg.PostPerPage,
			core.CommentsEnabled,
			core.RegistrationEnabled,
		)
		previewHandler = previewHandler.WithPublicFieldRegistry(core.PublicFieldRegistry)
		previewHandler = previewHandler.WithBaseURL(core.BaseURL)
		previewHandler = previewHandler.WithUICatalog(uiCatalog)
		previewHandler.Assembler().WithLegal(sitessr.LegalOptions{
			Overrides:           core.LegalOverrides,
			Nav:                 core.LegalNav,
			CheckoutConsent:     core.CheckoutConsent,
			RegistrationConsent: core.RegistrationConsent,
			CookieNotice:        core.LegalNotice,
		})
		previewHandler = previewHandler.WithIFrameHosts(core.IFrameHosts...)
		s.attachReactions(core, previewHandler.Assembler())
		return previewHandler, sitessr.StaticFiles(theme), nil
	}

	// Static file handler for content site (uses theme from above). The
	// concrete handler is kept so Reload can swap its filesystem in place.
	// Preview-cookie requests dispatch to the cached preview files instead.
	s.staticFiles = sitessr.StaticFiles(s.theme)
	hs.Static = &previewStaticDispatch{main: s.staticFiles, state: s}

	// Alias redirect handler wraps the content site catch-all to serve 301s.
	// Theme root files (theme's root/ directory, e.g. webpushr-sw.js) sit
	// between the alias lookup and the content renderer so they are served at
	// the site root on the dynamic server too. The wrapper is kept so Reload
	// can swap its filesystem in place. Preview-cookie requests dispatch to
	// the cached preview pages instead; root files are not previewed.
	pageHandler := &previewPageDispatch{main: contentPageHandler, state: s}
	s.rootHandler = sitessr.RootFilesHandler(s.theme, pageHandler)
	hs.AliasRedirect = handlers.NewAliasRedirectHandler(
		core.AliasService,
		core.ContentService,
		s.rootHandler,
	)

	// Initialize static site generator (Phase 3) — generates a fully rendered
	// static site with AMP variants as a tar.gz archive. Aliases are attached
	// so legacy URLs ship as meta-refresh redirect pages.
	ssgGenerator := ssg.NewGenerator(
		contentPageHandler.Assembler(),
		contentTemplates,
		ssrReader,
		filepath.Join("data", "uploads", "media"),
		s.theme,
		cfg.SiteURL,
	).WithAliases(core.AliasService)
	hs.SSG = &ssgHandler{generator: ssgGenerator, logger: core.Logger}

	return nil
}

// attachReactions attaches the reaction bar to the assembler when the module
// survived the [modules] cascade. It is a no-op when the service is nil or
// the registry dropped the module.
func (s *state) attachReactions(core *app.Core, assembler *sitessr.DataAssembler) {
	if s.reactionsService == nil {
		return
	}
	if _, ok := core.Registry.Get(reactions.Name); !ok {
		return
	}
	cfg := s.reactionsConfig
	assembler.WithReactions(&reactionsSSRReader{service: s.reactionsService}, sitessr.ReactionsOptions{
		Enabled:          cfg.IsEnabled(),
		ClapEnabled:      cfg.IsClapEnabled(),
		ReadLaterEnabled: cfg.IsReadLaterEnabled(),
		MaxClaps:         cfg.EffectiveMaxClaps(),
		ShowCounts:       cfg.IsShowCountsEnabled(),
		PostTypes:        cfg.PostTypes,
	})
}

// Edition returns the blog edition with the embedded default theme.
func Edition() app.Edition {
	return EditionWithTheme(themedefault.New())
}

// EditionWithTheme returns the blog edition with a caller-supplied theme
// provider. The commerce edition swaps in the storefront theme; blog itself
// uses the default artifact.
func EditionWithTheme(themeProvider kernel.ThemeProvider) app.Edition {
	s := &state{themeProvider: themeProvider}
	return app.Edition{
		Name:     "blog",
		Comments: true,
		Wire:     s.wire,
		Mount:    s.mount,
	}
}
