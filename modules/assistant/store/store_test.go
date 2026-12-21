package store_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel/database"
	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	assistantstore "github.com/aristorinjuang/lesstruct/modules/assistant/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

func setupAssistantTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	schema, err := os.ReadFile(filepath.Join("..", "migrations", "sqlite", "000001_assistant.up.sql"))
	require.NoError(t, err)
	_, err = db.Exec(string(schema))
	require.NoError(t, err)
	return db
}

func TestRepositoryLifecycle(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T, repo *assistantstore.Repository)
	}{
		{
			name: "success - conversation message proposal event flow",
			run: func(t *testing.T, repo *assistantstore.Repository) {
				ctx := context.Background()
				now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
				conv := &assistantdomain.Conversation{
					OwnerID:       7,
					Title:         "Candles",
					Status:        assistantdomain.ConversationActive,
					CreatedAt:     now,
					UpdatedAt:     now,
					LastMessageAt: now,
				}
				require.NoError(t, repo.CreateConversation(ctx, conv))
				assert.Positive(t, conv.ID)

				fetched, err := repo.GetConversation(ctx, conv.ID)
				require.NoError(t, err)
				require.NotNil(t, fetched)
				assert.Equal(t, "Candles", fetched.Title)

				missing, err := repo.GetConversation(ctx, 9999)
				require.NoError(t, err)
				assert.Nil(t, missing)

				listed, err := repo.ListConversations(ctx, 7)
				require.NoError(t, err)
				assert.Len(t, listed, 1)

				owner := &assistantdomain.Message{
					ConversationID:  conv.ID,
					Role:            assistantdomain.RoleOwner,
					Text:            "make a theme",
					State:           assistantdomain.MessageStateComplete,
					PageContext:     "/admin/themes",
					ClientMessageID: "client-1",
					CreatedAt:       now,
				}
				require.NoError(t, repo.CreateMessage(ctx, owner))

				assistant := &assistantdomain.Message{
					ConversationID: conv.ID,
					Role:           assistantdomain.RoleAssistant,
					State:          assistantdomain.MessageStatePending,
					CreatedAt:      now,
				}
				require.NoError(t, repo.CreateMessage(ctx, assistant))

				active, err := repo.HasActiveTurn(ctx, conv.ID)
				require.NoError(t, err)
				assert.True(t, active)

				found, err := repo.FindMessageByClientID(ctx, conv.ID, "client-1")
				require.NoError(t, err)
				require.NotNil(t, found)
				assert.Equal(t, owner.ID, found.ID)

				assistant.State = assistantdomain.MessageStateComplete
				assistant.Text = "done"
				assistant.PromptTokens = 40
				assistant.CompletionTokens = 2
				assistant.Trace = []assistantdomain.TraceEntry{{Kind: "tool", Tool: "site.summary", Text: "looked", At: now}}
				require.NoError(t, repo.UpdateMessage(ctx, assistant))

				// A conditional update against the pre-completion
				// state must not land over the completed reply.
				assistant.State = assistantdomain.MessageStateStopped
				updated, err := repo.UpdateMessageIfState(ctx, assistant, assistantdomain.MessageStatePending)
				require.NoError(t, err)
				assert.False(t, updated)
				stillComplete, err := repo.GetMessage(ctx, assistant.ID)
				require.NoError(t, err)
				assert.Equal(t, assistantdomain.MessageStateComplete, stillComplete.State)

				active, err = repo.HasActiveTurn(ctx, conv.ID)
				require.NoError(t, err)
				assert.False(t, active)

				gotMsg, err := repo.GetMessage(ctx, assistant.ID)
				require.NoError(t, err)
				require.NotNil(t, gotMsg)
				assert.Len(t, gotMsg.Trace, 1)

				messages, err := repo.ListMessages(ctx, conv.ID, 1)
				require.NoError(t, err)
				assert.Len(t, messages, 1)
				assert.Equal(t, assistantdomain.RoleAssistant, messages[0].Role)

				allMessages, err := repo.ListMessages(ctx, conv.ID, 0)
				require.NoError(t, err)
				assert.Len(t, allMessages, 2)

				beforeAssistant, err := repo.ListMessagesBefore(ctx, conv.ID, assistant.ID, 10)
				require.NoError(t, err)
				assert.Len(t, beforeAssistant, 1)
				assert.Equal(t, owner.ID, beforeAssistant[0].ID)

				newestBefore, err := repo.ListMessagesBefore(ctx, conv.ID, 0, 1)
				require.NoError(t, err)
				assert.Len(t, newestBefore, 1)
				assert.Equal(t, assistant.ID, newestBefore[0].ID)

				noneBefore, err := repo.ListMessagesBefore(ctx, conv.ID, 0, 0)
				require.NoError(t, err)
				assert.Empty(t, noneBefore)

				after, err := repo.ListMessagesAfter(ctx, conv.ID, owner.ID)
				require.NoError(t, err)
				assert.Len(t, after, 1)

				first := &assistantdomain.Event{ConversationID: conv.ID, Type: assistantdomain.EventMessageUpserted, Payload: json.RawMessage(`{"a":1}`), CreatedAt: now}
				require.NoError(t, repo.AppendEvent(ctx, first))
				assert.Equal(t, int64(1), first.Seq)
				second := &assistantdomain.Event{ConversationID: conv.ID, Type: assistantdomain.EventMessageUpdated, CreatedAt: now}
				require.NoError(t, repo.AppendEvent(ctx, second))
				assert.Equal(t, int64(2), second.Seq)

				events, err := repo.ListEvents(ctx, conv.ID, 1)
				require.NoError(t, err)
				assert.Len(t, events, 1)
				assert.Equal(t, int64(2), events[0].Seq)

				prop := &assistantdomain.Proposal{
					ConversationID: conv.ID,
					MessageID:      assistant.ID,
					Kind:           "theme.generate",
					Title:          "Create theme",
					State:          assistantdomain.ProposalProposed,
					Arguments:      json.RawMessage(`{"name":"candle-shop"}`),
					Fingerprint:    "theme:candle-shop:new",
					Changes:        json.RawMessage(`[{"action":"create"}]`),
					CreatedAt:      now,
				}
				require.NoError(t, repo.CreateProposal(ctx, prop))
				assert.Positive(t, prop.ID)

				gotProp, err := repo.GetProposal(ctx, prop.ID)
				require.NoError(t, err)
				require.NotNil(t, gotProp)
				assert.Equal(t, "theme:candle-shop:new", gotProp.Fingerprint)

				prop.State = assistantdomain.ProposalApplied
				prop.Result = json.RawMessage(`{"theme":"candle-shop"}`)
				prop.AppliedAt = now
				require.NoError(t, repo.UpdateProposal(ctx, prop))

				owned, err := repo.ListProposalsByOwner(ctx, 7)
				require.NoError(t, err)
				assert.Len(t, owned, 1)

				pending, err := repo.CountPendingProposals(ctx, 7)
				require.NoError(t, err)
				assert.Equal(t, 0, pending)

				// Archived conversations drop out of the pending
				// count, or the panel badge never returns to zero.
				prop.State = assistantdomain.ProposalProposed
				require.NoError(t, repo.UpdateProposal(ctx, prop))
				pending, err = repo.CountPendingProposals(ctx, 7)
				require.NoError(t, err)
				assert.Equal(t, 1, pending)
				conv.Status = assistantdomain.ConversationArchived
				require.NoError(t, repo.UpdateConversation(ctx, conv))
				pending, err = repo.CountPendingProposals(ctx, 7)
				require.NoError(t, err)
				assert.Equal(t, 0, pending)
				conv.Status = assistantdomain.ConversationActive
				require.NoError(t, repo.UpdateConversation(ctx, conv))

				tokens, err := repo.CountTodayTokens(ctx, now.Add(-time.Hour))
				require.NoError(t, err)
				assert.Equal(t, 42, tokens)

				brief, err := repo.GetSiteBrief(ctx)
				require.NoError(t, err)
				assert.Nil(t, brief)

				require.NoError(t, repo.PutSiteBrief(ctx, assistantdomain.SiteBrief{Business: "Candles"}, 7))
				require.NoError(t, repo.PutSiteBrief(ctx, assistantdomain.SiteBrief{Business: "Soap"}, 7))
				brief, err = repo.GetSiteBrief(ctx)
				require.NoError(t, err)
				require.NotNil(t, brief)
				assert.Equal(t, "Soap", brief.Business)

				require.NoError(t, repo.DeleteSiteBrief(ctx))
				brief, err = repo.GetSiteBrief(ctx)
				require.NoError(t, err)
				assert.Nil(t, brief)

				stored, err := repo.GetConversation(ctx, conv.ID)
				require.NoError(t, err)
				stored.Title = "Renamed"
				stored.Status = assistantdomain.ConversationArchived
				require.NoError(t, repo.UpdateConversation(ctx, stored))
				renamed, err := repo.GetConversation(ctx, conv.ID)
				require.NoError(t, err)
				assert.Equal(t, "Renamed", renamed.Title)
				assert.Equal(t, int64(2), renamed.LastSeq)

				require.NoError(t, repo.DeleteByUserID(ctx, 7))
				remaining, err := repo.ListConversations(ctx, 7)
				require.NoError(t, err)
				assert.Empty(t, remaining)
			},
		},
		{
			name: "success - delete conversation removes children",
			run: func(t *testing.T, repo *assistantstore.Repository) {
				ctx := context.Background()
				now := time.Now().UTC()
				conv := &assistantdomain.Conversation{
					OwnerID:   3,
					Title:     "Gone",
					Status:    assistantdomain.ConversationActive,
					CreatedAt: now,
					UpdatedAt: now,
				}
				require.NoError(t, repo.CreateConversation(ctx, conv))
				msg := &assistantdomain.Message{ConversationID: conv.ID, Role: assistantdomain.RoleOwner, Text: "hi", State: assistantdomain.MessageStateComplete, CreatedAt: now}
				require.NoError(t, repo.CreateMessage(ctx, msg))
				require.NoError(t, repo.AppendEvent(ctx, &assistantdomain.Event{ConversationID: conv.ID, Type: assistantdomain.EventHello, CreatedAt: now}))
				require.NoError(t, repo.DeleteConversation(ctx, conv.ID))
				got, err := repo.GetConversation(ctx, conv.ID)
				require.NoError(t, err)
				assert.Nil(t, got)
				gotMsg, err := repo.GetMessage(ctx, msg.ID)
				require.NoError(t, err)
				assert.Nil(t, gotMsg)
			},
		},
		{
			name: "success - missing rows return nil",
			run: func(t *testing.T, repo *assistantstore.Repository) {
				ctx := context.Background()
				msg, err := repo.GetMessage(ctx, 4242)
				require.NoError(t, err)
				assert.Nil(t, msg)
				prop, err := repo.GetProposal(ctx, 4242)
				require.NoError(t, err)
				assert.Nil(t, prop)
				found, err := repo.FindMessageByClientID(ctx, 1, "nope")
				require.NoError(t, err)
				assert.Nil(t, found)
			},
		},
		{
			name: "error - append event for missing conversation",
			run: func(t *testing.T, repo *assistantstore.Repository) {
				err := repo.AppendEvent(context.Background(), &assistantdomain.Event{ConversationID: 9999, Type: assistantdomain.EventHello})
				require.Error(t, err)
			},
		},
		{
			name: "success - stale last_seq write-back does not rewind the sequence",
			run: func(t *testing.T, repo *assistantstore.Repository) {
				ctx := context.Background()
				now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
				conv := &assistantdomain.Conversation{
					OwnerID:       7,
					Title:         "Candles",
					Status:        assistantdomain.ConversationActive,
					CreatedAt:     now,
					UpdatedAt:     now,
					LastMessageAt: now,
				}
				require.NoError(t, repo.CreateConversation(ctx, conv))

				stale, err := repo.GetConversation(ctx, conv.ID)
				require.NoError(t, err)
				require.Equal(t, int64(0), stale.LastSeq)

				first := &assistantdomain.Event{ConversationID: conv.ID, Type: assistantdomain.EventMessageUpserted, CreatedAt: now}
				require.NoError(t, repo.AppendEvent(ctx, first))
				require.Equal(t, int64(1), first.Seq)

				// The rename carries the stale LastSeq=0 copy; the stored
				// sequence must survive so the next append takes seq 2
				// instead of colliding on seq 1.
				stale.Title = "Renamed"
				require.NoError(t, repo.UpdateConversation(ctx, stale))

				stored, err := repo.GetConversation(ctx, conv.ID)
				require.NoError(t, err)
				assert.Equal(t, "Renamed", stored.Title)
				assert.Equal(t, int64(1), stored.LastSeq)

				second := &assistantdomain.Event{ConversationID: conv.ID, Type: assistantdomain.EventMessageUpdated, CreatedAt: now}
				require.NoError(t, repo.AppendEvent(ctx, second))
				assert.Equal(t, int64(2), second.Seq)
			},
		},
		{
			name: "success - conditional proposal update and stuck lists",
			run: func(t *testing.T, repo *assistantstore.Repository) {
				ctx := context.Background()
				now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
				conv := &assistantdomain.Conversation{
					OwnerID:       7,
					Title:         "Candles",
					Status:        assistantdomain.ConversationActive,
					CreatedAt:     now,
					UpdatedAt:     now,
					LastMessageAt: now,
				}
				require.NoError(t, repo.CreateConversation(ctx, conv))

				pending := &assistantdomain.Message{ConversationID: conv.ID, Role: assistantdomain.RoleAssistant, State: assistantdomain.MessageStatePending, CreatedAt: now}
				require.NoError(t, repo.CreateMessage(ctx, pending))
				running := &assistantdomain.Message{ConversationID: conv.ID, Role: assistantdomain.RoleAssistant, State: assistantdomain.MessageStateRunning, CreatedAt: now}
				require.NoError(t, repo.CreateMessage(ctx, running))
				done := &assistantdomain.Message{ConversationID: conv.ID, Role: assistantdomain.RoleAssistant, State: assistantdomain.MessageStateComplete, CreatedAt: now}
				require.NoError(t, repo.CreateMessage(ctx, done))

				stuck, err := repo.ListStuckMessages(ctx)
				require.NoError(t, err)
				assert.Len(t, stuck, 2)

				prop := &assistantdomain.Proposal{
					ConversationID: conv.ID,
					MessageID:      pending.ID,
					Kind:           "theme.generate",
					Title:          "Create theme",
					State:          assistantdomain.ProposalProposed,
					CreatedAt:      now,
				}
				require.NoError(t, repo.CreateProposal(ctx, prop))

				prop.State = assistantdomain.ProposalApplying
				updated, err := repo.UpdateProposalIfState(ctx, prop, assistantdomain.ProposalProposed)
				require.NoError(t, err)
				assert.True(t, updated)

				// Second writer with the same expectation loses.
				updated, err = repo.UpdateProposalIfState(ctx, prop, assistantdomain.ProposalProposed)
				require.NoError(t, err)
				assert.False(t, updated)

				applying, err := repo.ListApplyingProposals(ctx)
				require.NoError(t, err)
				assert.Len(t, applying, 1)
				assert.Equal(t, prop.ID, applying[0].ID)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupAssistantTestDB(t)
			defer func() { _ = db.Close() }()
			repo := assistantstore.New(db, database.SQLiteDialect())
			tt.run(t, repo)
		})
	}
}

func TestRepositoryConversationFlags(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T, repo *assistantstore.Repository)
	}{
		{
			name: "success - flags running and pending threads for the owner only",
			run: func(t *testing.T, repo *assistantstore.Repository) {
				ctx := context.Background()
				now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
				newConv := func(ownerID int, title string) *assistantdomain.Conversation {
					conv := &assistantdomain.Conversation{
						OwnerID:       ownerID,
						Title:         title,
						Status:        assistantdomain.ConversationActive,
						CreatedAt:     now,
						UpdatedAt:     now,
						LastMessageAt: now,
					}
					require.NoError(t, repo.CreateConversation(ctx, conv))
					return conv
				}
				running := newConv(7, "Running")
				require.NoError(t, repo.CreateMessage(ctx, &assistantdomain.Message{
					ConversationID: running.ID,
					Role:           assistantdomain.RoleAssistant,
					State:          assistantdomain.MessageStateRunning,
					CreatedAt:      now,
				}))
				pending := newConv(7, "Pending")
				require.NoError(t, repo.CreateProposal(ctx, &assistantdomain.Proposal{
					ConversationID: pending.ID,
					Kind:           "theme.generate",
					Title:          "Create theme",
					State:          assistantdomain.ProposalProposed,
					CreatedAt:      now,
				}))
				applying := newConv(7, "Applying")
				require.NoError(t, repo.CreateProposal(ctx, &assistantdomain.Proposal{
					ConversationID: applying.ID,
					Kind:           "theme.generate",
					Title:          "Create theme",
					State:          assistantdomain.ProposalApplying,
					CreatedAt:      now,
				}))
				newConv(7, "Idle")
				theirs := newConv(8, "Theirs")
				require.NoError(t, repo.CreateMessage(ctx, &assistantdomain.Message{
					ConversationID: theirs.ID,
					Role:           assistantdomain.RoleAssistant,
					State:          assistantdomain.MessageStatePending,
					CreatedAt:      now,
				}))

				flags, err := repo.ListConversationFlags(ctx, 7)
				require.NoError(t, err)
				require.Len(t, flags, 3)
				byID := make(map[int64]*assistantdomain.ConversationFlags, len(flags))
				for _, flag := range flags {
					byID[flag.ConversationID] = flag
				}
				assert.True(t, byID[running.ID].Running)
				assert.False(t, byID[running.ID].Pending)
				assert.True(t, byID[pending.ID].Pending)
				assert.False(t, byID[pending.ID].Running)
				assert.True(t, byID[applying.ID].Running)
				assert.False(t, byID[applying.ID].Pending)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupAssistantTestDB(t)
			defer func() { _ = db.Close() }()
			repo := assistantstore.New(db, database.SQLiteDialect())
			tt.run(t, repo)
		})
	}
}

func TestRepositoryInsertIDsWithoutSingleConnection(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T, repo *assistantstore.Repository)
	}{
		{
			name: "success - inserted IDs name the rows just written on a pooled connection set",
			run: func(t *testing.T, repo *assistantstore.Repository) {
				ctx := context.Background()
				now := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
				first := &assistantdomain.Conversation{
					OwnerID:       7,
					Title:         "First",
					Status:        assistantdomain.ConversationActive,
					CreatedAt:     now,
					UpdatedAt:     now,
					LastMessageAt: now,
				}
				require.NoError(t, repo.CreateConversation(ctx, first))
				second := &assistantdomain.Conversation{
					OwnerID:       7,
					Title:         "Second",
					Status:        assistantdomain.ConversationActive,
					CreatedAt:     now,
					UpdatedAt:     now,
					LastMessageAt: now,
				}
				require.NoError(t, repo.CreateConversation(ctx, second))
				for i := range 8 {
					msg := &assistantdomain.Message{
						ConversationID: first.ID,
						Role:           assistantdomain.RoleOwner,
						Text:           "message " + string(rune('a'+i)),
						State:          assistantdomain.MessageStateComplete,
						CreatedAt:      now,
					}
					require.NoError(t, repo.CreateMessage(ctx, msg))
					got, err := repo.GetMessage(ctx, msg.ID)
					require.NoError(t, err)
					require.NotNil(t, got)
					assert.Equal(t, msg.Text, got.Text)
					assert.Equal(t, first.ID, got.ConversationID)
					// Interleave another insert so a pooled second
					// statement could only ever name the wrong row.
					other := &assistantdomain.Message{
						ConversationID: second.ID,
						Role:           assistantdomain.RoleOwner,
						Text:           "other " + string(rune('a'+i)),
						State:          assistantdomain.MessageStateComplete,
						CreatedAt:      now,
					}
					require.NoError(t, repo.CreateMessage(ctx, other))
					gotOther, err := repo.GetMessage(ctx, other.ID)
					require.NoError(t, err)
					require.NotNil(t, gotOther)
					assert.Equal(t, other.Text, gotOther.Text)
				}
				prop := &assistantdomain.Proposal{
					ConversationID: first.ID,
					Kind:           "theme.generate",
					Title:          "Create theme",
					State:          assistantdomain.ProposalProposed,
					CreatedAt:      now,
				}
				require.NoError(t, repo.CreateProposal(ctx, prop))
				gotProp, err := repo.GetProposal(ctx, prop.ID)
				require.NoError(t, err)
				require.NotNil(t, gotProp)
				assert.Equal(t, first.ID, gotProp.ConversationID)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// A file database, deliberately without SetMaxOpenConns(1):
			// in-memory SQLite would give each pooled connection its own
			// database, which is what masked a cross-connection ID read.
			db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "assistant.db"))
			require.NoError(t, err)
			defer func() { _ = db.Close() }()
			schema, err := os.ReadFile(filepath.Join("..", "migrations", "sqlite", "000001_assistant.up.sql"))
			require.NoError(t, err)
			_, err = db.Exec(string(schema))
			require.NoError(t, err)
			repo := assistantstore.New(db, database.SQLiteDialect())
			tt.run(t, repo)
		})
	}
}
