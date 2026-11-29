package sitessr

import (
	"context"
	"slices"
)

type staticExportKey struct{}

// WithStaticExport marks the context as a static-export render, hiding the
// reaction bar (the static site has no authenticated viewer and no live
// counts).
func WithStaticExport(ctx context.Context) context.Context {
	return context.WithValue(ctx, staticExportKey{}, true)
}

// IsStaticExport reports whether the context is a static-export render.
func IsStaticExport(ctx context.Context) bool {
	value, _ := ctx.Value(staticExportKey{}).(bool)
	return value
}

// ReactionSummary is the public aggregate the SSR engine renders.
type ReactionSummary struct {
	Claps    int
	Clappers int
	MaxClaps int
}

// ReactionsReader is the optional reaction-counts source the assembler
// renders from. Core satisfies it with an adapter over the reactions service;
// tests stub it with hand doubles. A nil reader disables the bar.
type ReactionsReader interface {
	GetReactionSummary(ctx context.Context, contentID int) (ReactionSummary, error)
}

// ReactionsOptions carries the effective reaction switches the assembler
// renders. PostTypes follows the [reactions] contract: empty means every
// type except "page". MaxClaps is the configured per-reader clap cap, kept
// on the data even when the counts read fails so the client never sees a
// zero cap.
type ReactionsOptions struct {
	Enabled          bool
	ClapEnabled      bool
	ReadLaterEnabled bool
	ShowCounts       bool
	MaxClaps         int
	PostTypes        []string
}

// IsAllowed reports whether the bar renders for the given post type.
func (o ReactionsOptions) IsAllowed(postType string) bool {
	if !o.Enabled {
		return false
	}
	if len(o.PostTypes) == 0 {
		return postType != "page"
	}
	return slices.Contains(o.PostTypes, postType)
}

// ReactionData is the template-facing reaction projection on ContentData.
type ReactionData struct {
	Enabled    bool
	Clap       bool
	ReadLater  bool
	ShowCounts bool
	Claps      int
	Clappers   int
	MaxClaps   int
}
