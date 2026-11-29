package sitessr_test

import (
	"context"
	"errors"
	"testing"

	commentdomain "github.com/aristorinjuang/lesstruct/modules/comments/domain"

	sitessr "github.com/aristorinjuang/lesstruct/modules/site-ssr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubReactionsReader struct {
	summary sitessr.ReactionSummary
	err     error
}

func (s *stubReactionsReader) GetReactionSummary(
	context.Context,
	int,
) (sitessr.ReactionSummary, error) {
	return s.summary, s.err
}

func TestReactionsOptions_IsAllowed(t *testing.T) {
	tests := []struct {
		name     string
		opts     sitessr.ReactionsOptions
		postType string
		expected bool
	}{
		{
			name:     "success - empty allows post",
			opts:     sitessr.ReactionsOptions{Enabled: true},
			postType: "post",
			expected: true,
		},
		{
			name:     "success - empty blocks page",
			opts:     sitessr.ReactionsOptions{Enabled: true},
			postType: "page",
			expected: false,
		},
		{
			name:     "success - disabled blocks all",
			opts:     sitessr.ReactionsOptions{Enabled: false},
			postType: "post",
			expected: false,
		},
		{
			name: "success - allowlist match",
			opts: sitessr.ReactionsOptions{
				Enabled:   true,
				PostTypes: []string{"post"},
			},
			postType: "post",
			expected: true,
		},
		{
			name: "success - allowlist miss",
			opts: sitessr.ReactionsOptions{
				Enabled:   true,
				PostTypes: []string{"post"},
			},
			postType: "page",
			expected: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.opts.IsAllowed(tt.postType))
		})
	}
}

func TestWithStaticExport(t *testing.T) {
	tests := []struct {
		name     string
		mark     bool
		expected bool
	}{
		{
			name:     "success - unmarked is live",
			mark:     false,
			expected: false,
		},
		{
			name:     "success - marked is static",
			mark:     true,
			expected: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			if tt.mark {
				ctx = sitessr.WithStaticExport(ctx)
			}
			assert.Equal(t, tt.expected, sitessr.IsStaticExport(ctx))
		})
	}
}

type stubContentReader struct {
	content sitessr.ContentRef
}

func (s *stubContentReader) GetPublished(
	context.Context,
	int,
	int,
) ([]sitessr.ContentRef, error) {
	return nil, nil
}

func (s *stubContentReader) GetPublishedPages(context.Context) ([]sitessr.ContentRef, error) {
	return nil, nil
}

func (s *stubContentReader) GetPublishedCustomPostTypes(context.Context) ([]string, error) {
	return nil, nil
}

func (s *stubContentReader) GetTranslations(
	context.Context,
	int,
	int,
) ([]sitessr.ContentRef, error) {
	return nil, nil
}

func (s *stubContentReader) GetPublishedByID(
	context.Context,
	int,
) (sitessr.ContentRef, error) {
	return s.content, nil
}

func (s *stubContentReader) GetPublishedByPostType(
	context.Context,
	string,
	[]string,
	int,
	int,
	int,
	int,
) ([]sitessr.ContentRef, error) {
	return nil, nil
}

func (s *stubContentReader) GetPublishedTags(context.Context) ([]string, error) {
	return nil, nil
}

func (s *stubContentReader) GetPublishedBySlugAny(
	context.Context,
	string,
) (sitessr.ContentRef, error) {
	return s.content, nil
}

func (s *stubContentReader) GetCommentsForContent(
	context.Context,
	int,
) ([]*commentdomain.Comment, error) {
	return nil, nil
}

func (s *stubContentReader) GetRelated(
	context.Context,
	int,
	int,
) ([]sitessr.ContentRef, error) {
	return nil, nil
}

func (s *stubContentReader) GetPublishedByAuthorUsername(
	context.Context,
	string,
	[]string,
	int,
	int,
) ([]sitessr.ContentRef, error) {
	return nil, nil
}

func (s *stubContentReader) AuthorExists(context.Context, string) (bool, error) {
	return false, nil
}

func (s *stubContentReader) GetPublishedByTag(
	context.Context,
	string,
	[]string,
	int,
	int,
	int,
	int,
) ([]sitessr.ContentRef, error) {
	return nil, nil
}

type stubRenderer struct{}

func (s *stubRenderer) Render(string) (string, error) {
	return "", nil
}

func newTestAssembler() *sitessr.DataAssembler {
	reader := &stubContentReader{
		content: sitessr.ContentRef{ID: 1, Slug: "hello", Title: "Hello", PostType: "post", Language: "en"},
	}
	return sitessr.NewDataAssembler(reader, nil, nil, nil, &stubRenderer{}, nil, []string{"en"}, nil, sitessr.SiteConfig{Name: "Test"}, 10)
}

func TestBuildContentData_ReactionsDisabledWithoutReader(t *testing.T) {
	assembler := newTestAssembler()
	data, err := assembler.BuildContentData(context.Background(), "hello")
	require.NoError(t, err)
	assert.False(t, data.Reactions.Enabled)
}

func TestBuildContentData_ReactionsErrorRendersWithoutCounts(t *testing.T) {
	assembler := newTestAssembler()
	assembler.WithReactions(&stubReactionsReader{err: errors.New("boom")}, sitessr.ReactionsOptions{
		Enabled:          true,
		ClapEnabled:      true,
		ReadLaterEnabled: true,
		MaxClaps:         25,
		ShowCounts:       true,
	})
	data, err := assembler.BuildContentData(context.Background(), "hello")
	require.NoError(t, err)
	assert.True(t, data.Reactions.Enabled)
	assert.Equal(t, 0, data.Reactions.Claps)
	assert.Equal(t, 25, data.Reactions.MaxClaps)
}

func TestBuildContentData_ReactionsSuccess(t *testing.T) {
	assembler := newTestAssembler()
	assembler.WithReactions(&stubReactionsReader{summary: sitessr.ReactionSummary{Claps: 7, Clappers: 3, MaxClaps: 25}}, sitessr.ReactionsOptions{
		Enabled:          true,
		ClapEnabled:      true,
		ReadLaterEnabled: true,
		MaxClaps:         25,
		ShowCounts:       true,
		PostTypes:        []string{"post"},
	})
	data, err := assembler.BuildContentData(context.Background(), "hello")
	require.NoError(t, err)
	assert.True(t, data.Reactions.Enabled)
	assert.True(t, data.Reactions.Clap)
	assert.True(t, data.Reactions.ReadLater)
	assert.True(t, data.Reactions.ShowCounts)
	assert.Equal(t, 7, data.Reactions.Claps)
	assert.Equal(t, 3, data.Reactions.Clappers)
	assert.Equal(t, 25, data.Reactions.MaxClaps)
}

func TestBuildContentData_ReactionsStaticExport(t *testing.T) {
	assembler := newTestAssembler()
	assembler.WithReactions(&stubReactionsReader{summary: sitessr.ReactionSummary{Claps: 7, Clappers: 3, MaxClaps: 25}}, sitessr.ReactionsOptions{
		Enabled:          true,
		ClapEnabled:      true,
		ReadLaterEnabled: true,
		MaxClaps:         25,
		ShowCounts:       true,
		PostTypes:        []string{"post"},
	})
	ctx := sitessr.WithStaticExport(context.Background())
	data, err := assembler.BuildContentData(ctx, "hello")
	require.NoError(t, err)
	assert.Equal(t, sitessr.ReactionData{}, data.Reactions)
}
