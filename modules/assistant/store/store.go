// Package store is the single-source assistant repository: one
// implementation against *sql.DB plus a kernel Dialect covering every
// driver. JSON columns are stored as text.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"time"

	kerneldatabase "github.com/aristorinjuang/lesstruct/kernel/database"
	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
)

const (
	conversationColumns = "id, owner_id, title, status, last_seq, created_at, updated_at, last_message_at"
	messageColumns      = "id, conversation_id, role, text, state, page_context, trace, error_code, error_message, prompt_tokens, completion_tokens, client_message_id, created_at"
	proposalColumns     = "id, conversation_id, message_id, kind, title, summary, changes, preview, risk, state, arguments, fingerprint, job_id, result, undo, followups, confirmed_by, error_code, error_message, created_at, decided_at, applied_at"
	eventColumns        = "seq, conversation_id, type, payload, created_at"
)

type scanner interface {
	Scan(dest ...any) error
}

type execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func traceText(msg *assistantdomain.Message) string {
	if len(msg.Trace) == 0 {
		return ""
	}
	raw, _ := json.Marshal(msg.Trace)
	return string(raw)
}

func rawOrNil(text string) json.RawMessage {
	if text == "" {
		return nil
	}
	return json.RawMessage(text)
}

func rawText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	return string(raw)
}

func nullTime(t time.Time) sql.NullTime {
	if t.IsZero() {
		return sql.NullTime{}
	}
	return sql.NullTime{Time: t, Valid: true}
}

func scanConversation(row scanner) (*assistantdomain.Conversation, error) {
	var conv assistantdomain.Conversation
	if err := row.Scan(
		&conv.ID,
		&conv.OwnerID,
		&conv.Title,
		&conv.Status,
		&conv.LastSeq,
		&conv.CreatedAt,
		&conv.UpdatedAt,
		&conv.LastMessageAt,
	); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to scan conversation: %w", err)
	}
	return &conv, nil
}

func scanMessage(row scanner) (*assistantdomain.Message, error) {
	var msg assistantdomain.Message
	var traceText string
	if err := row.Scan(
		&msg.ID,
		&msg.ConversationID,
		&msg.Role,
		&msg.Text,
		&msg.State,
		&msg.PageContext,
		&traceText,
		&msg.ErrorCode,
		&msg.ErrorMessage,
		&msg.PromptTokens,
		&msg.CompletionTokens,
		&msg.ClientMessageID,
		&msg.CreatedAt,
	); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to scan message: %w", err)
	}
	if traceText != "" {
		_ = json.Unmarshal([]byte(traceText), &msg.Trace)
	}
	return &msg, nil
}

func scanProposal(row scanner) (*assistantdomain.Proposal, error) {
	var prop assistantdomain.Proposal
	var decidedAt, appliedAt sql.NullTime
	var changes, preview, arguments, result, undo, followups string
	if err := row.Scan(
		&prop.ID,
		&prop.ConversationID,
		&prop.MessageID,
		&prop.Kind,
		&prop.Title,
		&prop.Summary,
		&changes,
		&preview,
		&prop.Risk,
		&prop.State,
		&arguments,
		&prop.Fingerprint,
		&prop.JobID,
		&result,
		&undo,
		&followups,
		&prop.ConfirmedBy,
		&prop.ErrorCode,
		&prop.ErrorMessage,
		&prop.CreatedAt,
		&decidedAt,
		&appliedAt,
	); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to scan proposal: %w", err)
	}
	prop.Changes = rawOrNil(changes)
	prop.Preview = rawOrNil(preview)
	prop.Arguments = rawOrNil(arguments)
	prop.Result = rawOrNil(result)
	prop.Undo = rawOrNil(undo)
	prop.Followups = rawOrNil(followups)
	if decidedAt.Valid {
		prop.DecidedAt = decidedAt.Time
	}
	if appliedAt.Valid {
		prop.AppliedAt = appliedAt.Time
	}
	return &prop, nil
}

func scanEvent(row scanner) (*assistantdomain.Event, error) {
	var event assistantdomain.Event
	var payload string
	if err := row.Scan(
		&event.Seq,
		&event.ConversationID,
		&event.Type,
		&payload,
		&event.CreatedAt,
	); err != nil {
		return nil, fmt.Errorf("failed to scan event: %w", err)
	}
	event.Payload = rawOrNil(payload)
	return &event, nil
}

var _ assistantdomain.Repository = (*Repository)(nil)

// Repository implements assistantdomain.Repository for every driver.
type Repository struct {
	db      *sql.DB
	dialect kerneldatabase.Dialect
}

func (r *Repository) placeholders() func() string {
	index := 0
	return func() string {
		marker := r.dialect.Placeholder(index)
		index++
		return marker
	}
}

// insertID runs one insert and returns the new row's ID from that same
// statement's result: RETURNING where the dialect supports it, otherwise
// the driver's LastInsertId. Reading the ID back with a second pooled
// statement could land on another connection and return its last row.
func (r *Repository) insertID(
	ctx context.Context,
	exec execer,
	query string,
	args ...any,
) (int64, error) {
	if r.dialect.SupportsReturning() {
		var id int64
		if err := exec.QueryRowContext(ctx, query+" RETURNING id", args...).Scan(&id); err != nil {
			return 0, err
		}
		return id, nil
	}
	result, err := exec.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	return id, nil
}

func (r *Repository) queryConversations(
	ctx context.Context,
	query string,
	args ...any,
) ([]*assistantdomain.Conversation, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]*assistantdomain.Conversation, 0)
	for rows.Next() {
		conv, err := scanConversation(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, conv)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *Repository) queryMessages(
	ctx context.Context,
	query string,
	args ...any,
) ([]*assistantdomain.Message, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]*assistantdomain.Message, 0)
	for rows.Next() {
		msg, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, msg)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func (r *Repository) queryProposals(
	ctx context.Context,
	query string,
	args ...any,
) ([]*assistantdomain.Proposal, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]*assistantdomain.Proposal, 0)
	for rows.Next() {
		prop, err := scanProposal(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, prop)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// CreateConversation inserts a conversation and assigns its ID.
func (r *Repository) CreateConversation(ctx context.Context, conv *assistantdomain.Conversation) error {
	next := r.placeholders()
	id, err := r.insertID(ctx, r.db,
		"INSERT INTO assistant_conversations (owner_id, title, status, last_seq, created_at, updated_at, last_message_at) VALUES ("+
			next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+")",
		conv.OwnerID,
		conv.Title,
		conv.Status,
		conv.LastSeq,
		conv.CreatedAt,
		conv.UpdatedAt,
		conv.LastMessageAt,
	)
	if err != nil {
		return fmt.Errorf("failed to create conversation: %w", err)
	}
	conv.ID = id
	return nil
}

// ListConversations returns one owner's conversations, newest first.
func (r *Repository) ListConversations(ctx context.Context, ownerID int) ([]*assistantdomain.Conversation, error) {
	next := r.placeholders()
	out, err := r.queryConversations(ctx,
		"SELECT "+conversationColumns+" FROM assistant_conversations WHERE owner_id = "+next()+" ORDER BY created_at DESC, id DESC",
		ownerID,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to list conversations: %w", err)
	}
	return out, nil
}

// ListConversationFlags returns one owner's running/pending flags,
// computed with EXISTS subqueries so no message or proposal row (with
// its JSON payloads) leaves the database. Only conversations with a
// flag set come back.
func (r *Repository) ListConversationFlags(
	ctx context.Context,
	ownerID int,
) ([]*assistantdomain.ConversationFlags, error) {
	next := r.placeholders()
	stuckTurn := "EXISTS (SELECT 1 FROM assistant_messages m WHERE m.conversation_id = c.id AND m.role = '" +
		assistantdomain.RoleAssistant + "' AND m.state IN ('" +
		assistantdomain.MessageStatePending + "', '" + assistantdomain.MessageStateRunning + "'))"
	applying := "EXISTS (SELECT 1 FROM assistant_proposals p WHERE p.conversation_id = c.id AND p.state = '" +
		assistantdomain.ProposalApplying + "')"
	proposed := "EXISTS (SELECT 1 FROM assistant_proposals p WHERE p.conversation_id = c.id AND p.state = '" +
		assistantdomain.ProposalProposed + "')"
	rows, err := r.db.QueryContext(ctx,
		"SELECT c.id, "+
			"CASE WHEN "+stuckTurn+" OR "+applying+" THEN 1 ELSE 0 END, "+
			"CASE WHEN "+proposed+" THEN 1 ELSE 0 END "+
			"FROM assistant_conversations c WHERE c.owner_id = "+next()+
			" AND ("+stuckTurn+" OR "+applying+" OR "+proposed+")",
		ownerID,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to list conversation flags: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*assistantdomain.ConversationFlags, 0)
	for rows.Next() {
		var id int64
		var running, pending int
		if err := rows.Scan(&id, &running, &pending); err != nil {
			return nil, fmt.Errorf("failed to list conversation flags: %w", err)
		}
		out = append(out, &assistantdomain.ConversationFlags{
			ConversationID: id,
			Running:        running != 0,
			Pending:        pending != 0,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed to list conversation flags: %w", err)
	}
	return out, nil
}

// GetConversation returns one conversation or (nil, nil) when absent.
func (r *Repository) GetConversation(ctx context.Context, id int64) (*assistantdomain.Conversation, error) {
	next := r.placeholders()
	row := r.db.QueryRowContext(ctx,
		"SELECT "+conversationColumns+" FROM assistant_conversations WHERE id = "+next(),
		id,
	)
	conv, err := scanConversation(row)
	if err != nil {
		return nil, fmt.Errorf("failed to get conversation: %w", err)
	}
	return conv, nil
}

// UpdateConversation writes one conversation row. last_seq is deliberately
// absent: AppendEvent advances it transactionally, and writing the struct's
// copy would rewind it whenever a rename raced an event append, breaking
// the next append on the (conversation_id, seq) primary key.
func (r *Repository) UpdateConversation(ctx context.Context, conv *assistantdomain.Conversation) error {
	next := r.placeholders()
	if _, err := r.db.ExecContext(ctx,
		"UPDATE assistant_conversations SET title = "+next()+", status = "+next()+", updated_at = "+next()+", last_message_at = "+next()+" WHERE id = "+next(),
		conv.Title,
		conv.Status,
		conv.UpdatedAt,
		conv.LastMessageAt,
		conv.ID,
	); err != nil {
		return fmt.Errorf("failed to update conversation: %w", err)
	}
	return nil
}

// DeleteConversation removes a conversation and its children.
func (r *Repository) DeleteConversation(ctx context.Context, id int64) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin delete transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, table := range []string{"assistant_events", "assistant_proposals", "assistant_messages"} {
		next := r.placeholders()
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE conversation_id = "+next(), id); err != nil {
			return fmt.Errorf("failed to delete conversation children: %w", err)
		}
	}
	next := r.placeholders()
	if _, err := tx.ExecContext(ctx, "DELETE FROM assistant_conversations WHERE id = "+next(), id); err != nil {
		return fmt.Errorf("failed to delete conversation: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit delete: %w", err)
	}
	return nil
}

// CreateMessage inserts a message and assigns its ID.
func (r *Repository) CreateMessage(ctx context.Context, msg *assistantdomain.Message) error {
	next := r.placeholders()
	id, err := r.insertID(ctx, r.db,
		"INSERT INTO assistant_messages (conversation_id, role, text, state, page_context, trace, error_code, error_message, prompt_tokens, completion_tokens, client_message_id, created_at) VALUES ("+
			next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+")",
		msg.ConversationID,
		msg.Role,
		msg.Text,
		msg.State,
		msg.PageContext,
		traceText(msg),
		msg.ErrorCode,
		msg.ErrorMessage,
		msg.PromptTokens,
		msg.CompletionTokens,
		msg.ClientMessageID,
		msg.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("failed to create message: %w", err)
	}
	msg.ID = id
	return nil
}

// GetMessage returns one message or (nil, nil) when absent.
func (r *Repository) GetMessage(ctx context.Context, id int64) (*assistantdomain.Message, error) {
	next := r.placeholders()
	row := r.db.QueryRowContext(ctx,
		"SELECT "+messageColumns+" FROM assistant_messages WHERE id = "+next(),
		id,
	)
	msg, err := scanMessage(row)
	if err != nil {
		return nil, fmt.Errorf("failed to get message: %w", err)
	}
	return msg, nil
}

// UpdateMessage writes one message row.
func (r *Repository) UpdateMessage(ctx context.Context, msg *assistantdomain.Message) error {
	next := r.placeholders()
	if _, err := r.db.ExecContext(ctx,
		"UPDATE assistant_messages SET text = "+next()+", state = "+next()+", trace = "+next()+", error_code = "+next()+", error_message = "+next()+", prompt_tokens = "+next()+", completion_tokens = "+next()+" WHERE id = "+next(),
		msg.Text,
		msg.State,
		traceText(msg),
		msg.ErrorCode,
		msg.ErrorMessage,
		msg.PromptTokens,
		msg.CompletionTokens,
		msg.ID,
	); err != nil {
		return fmt.Errorf("failed to update message: %w", err)
	}
	return nil
}

// UpdateMessageIfState writes one message row only while the stored
// state still equals expectedState, reporting whether the write landed.
func (r *Repository) UpdateMessageIfState(ctx context.Context, msg *assistantdomain.Message, expectedState string) (bool, error) {
	next := r.placeholders()
	result, err := r.db.ExecContext(ctx,
		"UPDATE assistant_messages SET text = "+next()+", state = "+next()+", trace = "+next()+", error_code = "+next()+", error_message = "+next()+", prompt_tokens = "+next()+", completion_tokens = "+next()+" WHERE id = "+next()+" AND state = "+next(),
		msg.Text,
		msg.State,
		traceText(msg),
		msg.ErrorCode,
		msg.ErrorMessage,
		msg.PromptTokens,
		msg.CompletionTokens,
		msg.ID,
		expectedState,
	)
	if err != nil {
		return false, fmt.Errorf("failed to update message: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to read message update: %w", err)
	}
	return affected == 1, nil
}

// ListMessages returns the newest limit messages of a conversation in
// chronological order. A non-positive limit returns every message.
func (r *Repository) ListMessages(ctx context.Context, conversationID int64, limit int) ([]*assistantdomain.Message, error) {
	var out []*assistantdomain.Message
	var err error
	if limit > 0 {
		next := r.placeholders()
		out, err = r.queryMessages(ctx,
			"SELECT "+messageColumns+" FROM assistant_messages WHERE conversation_id = "+next()+" ORDER BY id DESC LIMIT "+next(),
			conversationID,
			limit,
		)
	} else {
		next := r.placeholders()
		out, err = r.queryMessages(ctx,
			"SELECT "+messageColumns+" FROM assistant_messages WHERE conversation_id = "+next()+" ORDER BY id ASC",
			conversationID,
		)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to list messages: %w", err)
	}
	slices.Reverse(out)
	return out, nil
}

// ListMessagesBefore returns the newest limit messages with an ID below
// beforeID (from the newest message when beforeID is not positive), in
// chronological order. A non-positive limit returns no messages.
func (r *Repository) ListMessagesBefore(
	ctx context.Context,
	conversationID int64,
	beforeID int64,
	limit int,
) ([]*assistantdomain.Message, error) {
	var out []*assistantdomain.Message
	var err error
	if limit > 0 {
		next := r.placeholders()
		if beforeID > 0 {
			out, err = r.queryMessages(ctx,
				"SELECT "+messageColumns+" FROM assistant_messages WHERE conversation_id = "+next()+" AND id < "+next()+" ORDER BY id DESC LIMIT "+next(),
				conversationID,
				beforeID,
				limit,
			)
		} else {
			out, err = r.queryMessages(ctx,
				"SELECT "+messageColumns+" FROM assistant_messages WHERE conversation_id = "+next()+" ORDER BY id DESC LIMIT "+next(),
				conversationID,
				limit,
			)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("failed to list messages: %w", err)
	}
	slices.Reverse(out)
	return out, nil
}

// ListMessagesAfter returns messages with ID past afterID, oldest first.
func (r *Repository) ListMessagesAfter(ctx context.Context, conversationID int64, afterID int64) ([]*assistantdomain.Message, error) {
	next := r.placeholders()
	out, err := r.queryMessages(ctx,
		"SELECT "+messageColumns+" FROM assistant_messages WHERE conversation_id = "+next()+" AND id > "+next()+" ORDER BY id ASC",
		conversationID,
		afterID,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to list messages: %w", err)
	}
	return out, nil
}

// FindMessageByClientID returns the earliest owner message carrying a
// client message ID, or (nil, nil) when absent.
func (r *Repository) FindMessageByClientID(ctx context.Context, conversationID int64, clientMessageID string) (*assistantdomain.Message, error) {
	next := r.placeholders()
	row := r.db.QueryRowContext(ctx,
		"SELECT "+messageColumns+" FROM assistant_messages WHERE conversation_id = "+next()+" AND client_message_id = "+next()+" ORDER BY id ASC LIMIT 1",
		conversationID,
		clientMessageID,
	)
	msg, err := scanMessage(row)
	if err != nil {
		return nil, fmt.Errorf("failed to find message: %w", err)
	}
	return msg, nil
}

// HasActiveTurn reports whether an assistant message is pending or running.
func (r *Repository) HasActiveTurn(ctx context.Context, conversationID int64) (bool, error) {
	next := r.placeholders()
	var count int
	err := r.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM assistant_messages WHERE conversation_id = "+next()+" AND role = '"+assistantdomain.RoleAssistant+"' AND state IN ('"+assistantdomain.MessageStatePending+"', '"+assistantdomain.MessageStateRunning+"')",
		conversationID,
	).Scan(&count)
	if err != nil {
		return false, fmt.Errorf("failed to check active turn: %w", err)
	}
	return count > 0, nil
}

// CreateProposal inserts a proposal and assigns its ID.
func (r *Repository) CreateProposal(ctx context.Context, prop *assistantdomain.Proposal) error {
	next := r.placeholders()
	id, err := r.insertID(ctx, r.db,
		"INSERT INTO assistant_proposals (conversation_id, message_id, kind, title, summary, changes, preview, risk, state, arguments, fingerprint, job_id, result, undo, followups, confirmed_by, error_code, error_message, created_at, decided_at, applied_at) VALUES ("+
			next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+", "+next()+")",
		prop.ConversationID,
		prop.MessageID,
		prop.Kind,
		prop.Title,
		prop.Summary,
		rawText(prop.Changes),
		rawText(prop.Preview),
		prop.Risk,
		prop.State,
		rawText(prop.Arguments),
		prop.Fingerprint,
		prop.JobID,
		rawText(prop.Result),
		rawText(prop.Undo),
		rawText(prop.Followups),
		prop.ConfirmedBy,
		prop.ErrorCode,
		prop.ErrorMessage,
		prop.CreatedAt,
		nullTime(prop.DecidedAt),
		nullTime(prop.AppliedAt),
	)
	if err != nil {
		return fmt.Errorf("failed to create proposal: %w", err)
	}
	prop.ID = id
	return nil
}

// GetProposal returns one proposal or (nil, nil) when absent.
func (r *Repository) GetProposal(ctx context.Context, id int64) (*assistantdomain.Proposal, error) {
	next := r.placeholders()
	row := r.db.QueryRowContext(ctx,
		"SELECT "+proposalColumns+" FROM assistant_proposals WHERE id = "+next(),
		id,
	)
	prop, err := scanProposal(row)
	if err != nil {
		return nil, fmt.Errorf("failed to get proposal: %w", err)
	}
	return prop, nil
}

// UpdateProposal writes one proposal row.
func (r *Repository) UpdateProposal(ctx context.Context, prop *assistantdomain.Proposal) error {
	next := r.placeholders()
	if _, err := r.db.ExecContext(ctx,
		"UPDATE assistant_proposals SET state = "+next()+", result = "+next()+", undo = "+next()+", followups = "+next()+", job_id = "+next()+", confirmed_by = "+next()+", error_code = "+next()+", error_message = "+next()+", decided_at = "+next()+", applied_at = "+next()+" WHERE id = "+next(),
		prop.State,
		rawText(prop.Result),
		rawText(prop.Undo),
		rawText(prop.Followups),
		prop.JobID,
		prop.ConfirmedBy,
		prop.ErrorCode,
		prop.ErrorMessage,
		nullTime(prop.DecidedAt),
		nullTime(prop.AppliedAt),
		prop.ID,
	); err != nil {
		return fmt.Errorf("failed to update proposal: %w", err)
	}
	return nil
}

// UpdateProposalIfState writes one proposal row only while the stored
// state still equals expectedState, reporting whether the write landed.
func (r *Repository) UpdateProposalIfState(ctx context.Context, prop *assistantdomain.Proposal, expectedState string) (bool, error) {
	next := r.placeholders()
	result, err := r.db.ExecContext(ctx,
		"UPDATE assistant_proposals SET state = "+next()+", result = "+next()+", undo = "+next()+", followups = "+next()+", job_id = "+next()+", confirmed_by = "+next()+", error_code = "+next()+", error_message = "+next()+", decided_at = "+next()+", applied_at = "+next()+" WHERE id = "+next()+" AND state = "+next(),
		prop.State,
		rawText(prop.Result),
		rawText(prop.Undo),
		rawText(prop.Followups),
		prop.JobID,
		prop.ConfirmedBy,
		prop.ErrorCode,
		prop.ErrorMessage,
		nullTime(prop.DecidedAt),
		nullTime(prop.AppliedAt),
		prop.ID,
		expectedState,
	)
	if err != nil {
		return false, fmt.Errorf("failed to update proposal: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("failed to read proposal update: %w", err)
	}
	return affected == 1, nil
}

// ListStuckMessages returns assistant messages left pending or running.
func (r *Repository) ListStuckMessages(ctx context.Context) ([]*assistantdomain.Message, error) {
	out, err := r.queryMessages(ctx,
		"SELECT "+messageColumns+" FROM assistant_messages WHERE role = '"+assistantdomain.RoleAssistant+"' AND state IN ('"+assistantdomain.MessageStatePending+"', '"+assistantdomain.MessageStateRunning+"') ORDER BY id ASC",
	)
	if err != nil {
		return nil, fmt.Errorf("failed to list stuck messages: %w", err)
	}
	return out, nil
}

// ListApplyingProposals returns proposals left applying.
func (r *Repository) ListApplyingProposals(ctx context.Context) ([]*assistantdomain.Proposal, error) {
	out, err := r.queryProposals(ctx,
		"SELECT "+proposalColumns+" FROM assistant_proposals WHERE state = '"+assistantdomain.ProposalApplying+"' ORDER BY id ASC",
	)
	if err != nil {
		return nil, fmt.Errorf("failed to list applying proposals: %w", err)
	}
	return out, nil
}

// ListProposalsByOwner returns every proposal across one owner's
// conversations, newest first.
func (r *Repository) ListProposalsByOwner(ctx context.Context, ownerID int) ([]*assistantdomain.Proposal, error) {
	next := r.placeholders()
	out, err := r.queryProposals(ctx,
		"SELECT p.id, p.conversation_id, p.message_id, p.kind, p.title, p.summary, p.changes, p.preview, p.risk, p.state, p.arguments, p.fingerprint, p.job_id, p.result, p.undo, p.followups, p.confirmed_by, p.error_code, p.error_message, p.created_at, p.decided_at, p.applied_at "+
			"FROM assistant_proposals p "+
			"JOIN assistant_conversations c ON c.id = p.conversation_id "+
			"WHERE c.owner_id = "+next()+" ORDER BY p.id DESC",
		ownerID,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to list proposals: %w", err)
	}
	return out, nil
}

// AppendEvent assigns the next per-conversation seq and stores the event in
// one transaction that also advances the conversation's last_seq column.
func (r *Repository) AppendEvent(ctx context.Context, event *assistantdomain.Event) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin event transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	next := r.placeholders()
	result, err := tx.ExecContext(ctx,
		"UPDATE assistant_conversations SET last_seq = last_seq + 1 WHERE id = "+next(),
		event.ConversationID,
	)
	if err != nil {
		return fmt.Errorf("failed to advance conversation seq: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to read seq update: %w", err)
	}
	if affected == 0 {
		return fmt.Errorf("failed to append event: conversation %d not found", event.ConversationID)
	}
	next = r.placeholders()
	var seq int64
	if err := tx.QueryRowContext(ctx,
		"SELECT last_seq FROM assistant_conversations WHERE id = "+next(),
		event.ConversationID,
	).Scan(&seq); err != nil {
		return fmt.Errorf("failed to read conversation seq: %w", err)
	}
	event.Seq = seq
	next = r.placeholders()
	if _, err := tx.ExecContext(ctx,
		"INSERT INTO assistant_events (seq, conversation_id, type, payload, created_at) VALUES ("+next()+", "+next()+", "+next()+", "+next()+", "+next()+")",
		event.Seq,
		event.ConversationID,
		event.Type,
		rawText(event.Payload),
		event.CreatedAt,
	); err != nil {
		return fmt.Errorf("failed to insert event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit event: %w", err)
	}
	return nil
}

// ListEvents returns events past a seq in order.
func (r *Repository) ListEvents(ctx context.Context, conversationID int64, afterSeq int64) ([]*assistantdomain.Event, error) {
	next := r.placeholders()
	rows, err := r.db.QueryContext(ctx,
		"SELECT "+eventColumns+" FROM assistant_events WHERE conversation_id = "+next()+" AND seq > "+next()+" ORDER BY seq ASC",
		conversationID,
		afterSeq,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to list events: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]*assistantdomain.Event, 0)
	for rows.Next() {
		event, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, event)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// GetSiteBrief returns the one stored brief, or (nil, nil) when none exists.
func (r *Repository) GetSiteBrief(ctx context.Context) (*assistantdomain.SiteBrief, error) {
	var briefText string
	err := r.db.QueryRowContext(ctx, "SELECT brief FROM assistant_site_brief WHERE id = 1").Scan(&briefText)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get site brief: %w", err)
	}
	var brief assistantdomain.SiteBrief
	if briefText != "" {
		if err := json.Unmarshal([]byte(briefText), &brief); err != nil {
			return nil, fmt.Errorf("failed to decode site brief: %w", err)
		}
	}
	return &brief, nil
}

// PutSiteBrief replaces the one stored brief.
func (r *Repository) PutSiteBrief(ctx context.Context, brief assistantdomain.SiteBrief, updatedBy int) error {
	raw, _ := json.Marshal(brief)
	stmt, err := r.dialect.Upsert("assistant_site_brief", []string{"id"}, []string{"brief", "updated_by", "updated_at"})
	if err != nil {
		return fmt.Errorf("failed to build site brief upsert: %w", err)
	}
	if _, err := r.db.ExecContext(ctx, stmt, 1, string(raw), updatedBy, time.Now().UTC()); err != nil {
		return fmt.Errorf("failed to save site brief: %w", err)
	}
	return nil
}

// DeleteSiteBrief removes the one stored brief, if any.
func (r *Repository) DeleteSiteBrief(ctx context.Context) error {
	if _, err := r.db.ExecContext(ctx, "DELETE FROM assistant_site_brief WHERE id = 1"); err != nil {
		return fmt.Errorf("failed to delete site brief: %w", err)
	}
	return nil
}

// CountTodayTokens sums prompt and completion tokens for assistant
// messages created at or after dayStart.
func (r *Repository) CountTodayTokens(ctx context.Context, dayStart time.Time) (int, error) {
	next := r.placeholders()
	var total int
	err := r.db.QueryRowContext(ctx,
		"SELECT COALESCE(SUM(prompt_tokens + completion_tokens), 0) FROM assistant_messages WHERE role = '"+assistantdomain.RoleAssistant+"' AND created_at >= "+next(),
		dayStart,
	).Scan(&total)
	if err != nil {
		return 0, fmt.Errorf("failed to count today tokens: %w", err)
	}
	return total, nil
}

// CountPendingProposals counts proposed proposals across one owner's
// active conversations. Archived conversations are excluded: their
// cards are not reachable from the default history, so counting them
// would pin the badge above zero forever.
func (r *Repository) CountPendingProposals(ctx context.Context, ownerID int) (int, error) {
	next := r.placeholders()
	var count int
	err := r.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM assistant_proposals p JOIN assistant_conversations c ON c.id = p.conversation_id WHERE c.owner_id = "+next()+" AND p.state = '"+assistantdomain.ProposalProposed+"' AND c.status = '"+assistantdomain.ConversationActive+"'",
		ownerID,
	).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("failed to count pending proposals: %w", err)
	}
	return count, nil
}

// DeleteByUserID removes a user's conversations with their children.
func (r *Repository) DeleteByUserID(ctx context.Context, userID int) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin delete transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, table := range []string{"assistant_events", "assistant_proposals", "assistant_messages"} {
		next := r.placeholders()
		if _, err := tx.ExecContext(ctx,
			"DELETE FROM "+table+" WHERE conversation_id IN (SELECT id FROM assistant_conversations WHERE owner_id = "+next()+")",
			userID,
		); err != nil {
			return fmt.Errorf("failed to delete user children: %w", err)
		}
	}
	next := r.placeholders()
	if _, err := tx.ExecContext(ctx, "DELETE FROM assistant_conversations WHERE owner_id = "+next(), userID); err != nil {
		return fmt.Errorf("failed to delete user conversations: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit delete: %w", err)
	}
	return nil
}

// New creates a repository on db speaking dialect. Dialect must be non-nil;
// the composition root resolves it from the driver registry.
func New(db *sql.DB, dialect kerneldatabase.Dialect) *Repository {
	return &Repository{
		db:      db,
		dialect: dialect,
	}
}
