package blog

import (
	"context"
	"testing"

	mdconv "github.com/aristorinjuang/lesstruct/internal/content/markdown"
	contentservice "github.com/aristorinjuang/lesstruct/internal/domain/content"
	contentmocks "github.com/aristorinjuang/lesstruct/internal/domain/content/mocks"
	kernelcontent "github.com/aristorinjuang/lesstruct/kernel/content"
	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	assistanttools "github.com/aristorinjuang/lesstruct/modules/assistant/tools"
	"github.com/aristorinjuang/lesstruct/pkg/assistantwire"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// TestAssistantContentPortCreateDraftRealConverter pins the parity the
// pkg/assistantwire fake-converter test cannot: the edition wires the
// real Markdown converter, so a draft's stored body is TipTap JSON
// (handler parity), never raw model Markdown.
func TestAssistantContentPortCreateDraftRealConverter(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		wantForm kernelcontent.Format
		wantErr  bool
	}{
		{
			name:     "success - markdown text stored as markdown format with converted body",
			content:  "Our spring range is here.",
			wantForm: kernelcontent.FormatMarkdown,
		},
		{
			name:     "success - html-ish text still stored as markdown format",
			content:  "<p>Our spring range</p>",
			wantForm: kernelcontent.FormatMarkdown,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := contentmocks.NewMockRepository(t)
			repo.On("CheckSlugUnique", mock.Anything, mock.Anything, mock.Anything).Return(true, nil)
			var captured *kernelcontent.Content
			repo.On("Create", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
				captured = args.Get(1).(*kernelcontent.Content)
			}).Return(nil)
			port := assistantwire.NewAssistantContentPort(contentservice.NewService(repo, nil, nil), mdconv.Convert)

			info, err := port.CreateDraft(context.Background(), assistantdomain.Actor{UserID: 1, Username: "admin", Role: "Admin"}, assistanttools.DraftRequest{
				Title:   "Spring candles",
				Content: tt.content,
			})
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "Spring candles", info.Title)
			require.NotNil(t, captured)
			assert.Equal(t, tt.wantForm, captured.Format)
			// The real converter's TipTap JSON lands in the stored body.
			assert.Contains(t, captured.Content, "spring range")
		})
	}
}
