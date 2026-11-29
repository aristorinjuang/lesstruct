package blog

import (
	"context"
	"errors"

	contentservice "github.com/aristorinjuang/lesstruct/internal/domain/content"
	contentdomain "github.com/aristorinjuang/lesstruct/kernel/content"
	reactionapi "github.com/aristorinjuang/lesstruct/modules/reactions/api"
	reactiondomain "github.com/aristorinjuang/lesstruct/modules/reactions/domain"
	sitessr "github.com/aristorinjuang/lesstruct/modules/site-ssr"
)

// NewReactionsContentLookup adapts the content service to the reactions
// module's clap gate: content ID in, author and post-type facts out. A missing
// item translates to the domain's ErrContentNotFound.
func NewReactionsContentLookup(
	content *contentservice.Service,
) reactiondomain.ContentLookup {
	return func(ctx context.Context, contentID int) (reactiondomain.ContentInfo, error) {
		item, err := content.GetByID(ctx, contentID)
		if err != nil {
			if errors.Is(err, contentdomain.ErrContentNotFound) {
				return reactiondomain.ContentInfo{}, reactiondomain.ErrContentNotFound
			}
			return reactiondomain.ContentInfo{}, err
		}
		return reactiondomain.ContentInfo{
			AuthorID: item.UserID,
			PostType: item.PostType,
		}, nil
	}
}

// NewReactionsContentProjector adapts the content service to the reactions
// module's reading-list projector: IDs in, published cards out. IDs the
// service cannot find (drafts, deleted posts) are absent from the map, so the
// service drops them and they reappear if republished.
func NewReactionsContentProjector(
	content *contentservice.Service,
) reactiondomain.ContentProjector {
	return func(
		ctx context.Context,
		contentIDs []int,
	) (map[int]reactiondomain.ContentCard, error) {
		cards := make(map[int]reactiondomain.ContentCard, len(contentIDs))
		for _, id := range contentIDs {
			item, err := content.GetPublishedByID(ctx, id)
			if err != nil {
				if errors.Is(err, contentdomain.ErrContentNotFound) {
					continue
				}
				return nil, err
			}
			cards[id] = reactiondomain.ContentCard{
				ContentID: item.ID,
				Slug:      item.Slug,
				Title:     item.Title,
				Excerpt:   item.MetaDescription,
				ImageURL:  item.FeaturedImage,
				Language:  item.Language,
				PostType:  item.PostType,
			}
		}
		return cards, nil
	}
}

// NewReactionsContentResolver adapts the content service to the reactions
// module's slug seam: published slug in, content ID out. A missing item or an
// invalid slug translates to the seam's ErrContentNotFound.
func NewReactionsContentResolver(
	content *contentservice.Service,
) reactionapi.ContentResolver {
	return func(ctx context.Context, slug string) (reactionapi.ContentRef, error) {
		item, err := content.GetPublishedBySlugAny(ctx, slug)
		if err != nil {
			if errors.Is(err, contentdomain.ErrContentNotFound) || errors.Is(err, contentdomain.ErrInvalidSlug) {
				return reactionapi.ContentRef{}, reactionapi.ErrContentNotFound
			}
			return reactionapi.ContentRef{}, err
		}
		return reactionapi.ContentRef{
			ID: item.ID,
		}, nil
	}
}

// reactionsSSRReader adapts the reactions service to the site-ssr
// ReactionsReader seam.
type reactionsSSRReader struct {
	service *reactiondomain.Service
}

func (r *reactionsSSRReader) GetReactionSummary(
	ctx context.Context,
	contentID int,
) (sitessr.ReactionSummary, error) {
	summary, err := r.service.GetSummary(ctx, contentID, 0)
	if err != nil {
		return sitessr.ReactionSummary{}, err
	}
	return sitessr.ReactionSummary{
		Claps:    summary.Claps,
		Clappers: summary.Clappers,
		MaxClaps: summary.MaxClaps,
	}, nil
}
