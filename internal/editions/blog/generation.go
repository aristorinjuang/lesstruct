package blog

import (
	"cmp"

	"github.com/aristorinjuang/lesstruct/internal/config"
	modgendomain "github.com/aristorinjuang/lesstruct/modules/modgen/domain"
	modgeninfra "github.com/aristorinjuang/lesstruct/modules/modgen/infrastructure"
	plugingendomain "github.com/aristorinjuang/lesstruct/modules/plugingen/domain"
	plugingeninfra "github.com/aristorinjuang/lesstruct/modules/plugingen/infrastructure"
	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	themeninfra "github.com/aristorinjuang/lesstruct/modules/themegen/infrastructure"
)

// newThemeGeneration builds the theme generation backend from cfg, or nil
// when theme generation is disabled. The reasoning effort and output budget
// come from the dedicated AI_THEMGEN_* settings (defaults low and 65536).
func newThemeGeneration(cfg *config.Config) themegendomain.ThemeGenerationService {
	if !cfg.IsThemeGenerationEnabled() {
		return nil
	}
	return themeninfra.NewOpenAIThemeService(
		cmp.Or(cfg.AIThemGenAPIKey, cfg.AITextGenerationAPIKey),
		cfg.EffectiveThemGenBaseURL(),
		cfg.EffectiveThemGenModel(),
		themeninfra.WithReasoningEffort(cfg.EffectiveThemGenReasoningEffort()),
		themeninfra.WithMaxCompletionTokens(cfg.EffectiveThemGenMaxCompletionTokens()),
	)
}

// newPluginGeneration builds the plugin generation backend from cfg, or nil
// when plugin generation is disabled. The reasoning effort and output
// budget come from the dedicated AI_PLUGGEN_* settings.
func newPluginGeneration(cfg *config.Config) plugingendomain.PluginGenerationService {
	if !cfg.IsPluginGenerationEnabled() {
		return nil
	}
	return plugingeninfra.NewOpenAIPluginService(
		cmp.Or(cfg.AIPlugGenAPIKey, cfg.AITextGenerationAPIKey),
		cfg.EffectivePlugGenBaseURL(),
		cfg.EffectivePlugGenModel(),
		plugingeninfra.WithReasoningEffort(cfg.EffectivePlugGenReasoningEffort()),
		plugingeninfra.WithMaxCompletionTokens(cfg.EffectivePlugGenMaxCompletionTokens()),
	)
}

// newModuleGeneration builds the module generation backend from cfg, or nil
// when module generation is disabled. The reasoning effort and output
// budget come from the dedicated AI_MODGEN_* settings.
func newModuleGeneration(cfg *config.Config) modgendomain.ModuleGenerationService {
	if !cfg.IsModuleGenerationEnabled() {
		return nil
	}
	return modgeninfra.NewOpenAIModuleService(
		cmp.Or(cfg.AIModGenAPIKey, cfg.AITextGenerationAPIKey),
		cfg.EffectiveModGenBaseURL(),
		cfg.EffectiveModGenModel(),
		modgeninfra.WithReasoningEffort(cfg.EffectiveModGenReasoningEffort()),
		modgeninfra.WithMaxCompletionTokens(cfg.EffectiveModGenMaxCompletionTokens()),
	)
}
