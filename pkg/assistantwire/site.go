package assistantwire

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"

	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	assistanttools "github.com/aristorinjuang/lesstruct/modules/assistant/tools"
	posttype "github.com/aristorinjuang/lesstruct/modules/posttypes-basic/domain"
)

var _ assistanttools.SitePort = (*AssistantSitePort)(nil)

// AssistantSitePort adapts the platform facts to the assistant's site
// tools: the active theme, post types, and edition switches.
type AssistantSitePort struct {
	activation      ThemeActivation
	briefs          BriefStore
	postTypes       *posttype.Service
	commentsEnabled bool
	headlessEnabled bool
	primaryLanguage string
}

// Summary returns the fresh site summary JSON for the prompt and the
// site.summary tool. Post types come from the live registry, so a type
// created or deleted at runtime is listed (or missing) at once instead
// of waiting for a restart to refresh the startup slug snapshot.
func (p *AssistantSitePort) Summary(ctx context.Context) (json.RawMessage, error) {
	var slugs []string
	if p.postTypes != nil {
		for _, pt := range p.postTypes.GetAll() {
			slugs = append(slugs, pt.Slug)
		}
		slices.Sort(slugs)
	}
	summary := map[string]any{
		"activeTheme":     p.activation.ActiveTheme(ctx),
		"postTypes":       slugs,
		"commentsEnabled": p.commentsEnabled,
		"headlessEnabled": p.headlessEnabled,
		"primaryLanguage": p.primaryLanguage,
	}
	raw, err := json.Marshal(summary)
	if err != nil {
		return nil, fmt.Errorf("failed to encode site summary: %w", err)
	}
	return raw, nil
}

// GetBrief is unused here: the site brief lives in the assistant store,
// which the siteUpdateBrief tool reaches through the repository-backed
// port below.
func (p *AssistantSitePort) GetBrief(ctx context.Context) (*assistantdomain.SiteBrief, error) {
	return p.briefs.GetSiteBrief(ctx)
}

// PutBrief stores the site brief through the assistant repository.
func (p *AssistantSitePort) PutBrief(ctx context.Context, brief assistantdomain.SiteBrief, updatedBy int) error {
	return p.briefs.PutSiteBrief(ctx, brief, updatedBy)
}

// NewAssistantSitePort builds the site port over the activation reader,
// the assistant repository, and the edition facts.
func NewAssistantSitePort(
	activation ThemeActivation,
	briefs BriefStore,
	postTypes *posttype.Service,
	commentsEnabled bool,
	headlessEnabled bool,
	primaryLanguage string,
) *AssistantSitePort {
	return &AssistantSitePort{
		activation:      activation,
		briefs:          briefs,
		postTypes:       postTypes,
		commentsEnabled: commentsEnabled,
		headlessEnabled: headlessEnabled,
		primaryLanguage: primaryLanguage,
	}
}
