package mysql

import (
	"context"
	"database/sql"
	"fmt"
)

func tableExists(ctx context.Context, tx *sql.Tx, table string) (bool, error) {
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = DATABASE() AND table_name = ?`, table).Scan(&count); err != nil {
		return false, fmt.Errorf("failed to check table existence: %w", err)
	}
	return count > 0, nil
}

func deleteOptionalUserRows(ctx context.Context, tx *sql.Tx, table string, userID int) error {
	exists, err := tableExists(ctx, tx, table)
	if err != nil {
		return err
	}
	if !exists {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM `+table+` WHERE user_id = ?`, userID); err != nil {
		switch table {
		case "comments":
			return fmt.Errorf("failed to delete user comments: %w", err)
		case "media_files":
			return fmt.Errorf("failed to delete user media: %w", err)
		case "reactions":
			return fmt.Errorf("failed to delete user reactions: %w", err)
		default:
			return fmt.Errorf("failed to delete user rows from %s: %w", table, err)
		}
	}
	return nil
}

// UserDeletionRepository handles user deletion data operations
type UserDeletionRepository struct {
	db *sql.DB
}

// DeleteAllUserData performs a hard delete of all user data within a single transaction
func (r *UserDeletionRepository) DeleteAllUserData(
	ctx context.Context,
	userID int,
) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	if _, err = tx.ExecContext(ctx, `
		DELETE FROM content_aliases
		WHERE content_id IN (SELECT id FROM content_items WHERE user_id = ?)
	`, userID); err != nil {
		return fmt.Errorf("failed to delete content aliases: %w", err)
	}

	if _, err = tx.ExecContext(ctx, `DELETE FROM content_items WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("failed to delete user content: %w", err)
	}
	if err := deleteOptionalUserRows(ctx, tx, "comments", userID); err != nil {
		return err
	}
	if err := deleteOptionalUserRows(ctx, tx, "media_files", userID); err != nil {
		return err
	}
	if err := deleteOptionalUserRows(ctx, tx, "reactions", userID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM verification_tokens WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("failed to delete verification tokens: %w", err)
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM email_update_tokens WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("failed to delete email update tokens: %w", err)
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM password_reset_tokens WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("failed to delete password reset tokens: %w", err)
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM failed_login_attempts WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("failed to delete failed login attempts: %w", err)
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, userID)
	if err != nil {
		return fmt.Errorf("failed to delete user account: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("user not found with ID %d", userID)
	}
	if err = tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit transaction: %w", err)
	}
	return nil
}

// DeleteUserAccount performs a hard delete of a user account
func (r *UserDeletionRepository) DeleteUserAccount(
	ctx context.Context,
	userID int,
) error {
	result, err := r.db.ExecContext(ctx, `DELETE FROM users WHERE id = ?`, userID)
	if err != nil {
		return fmt.Errorf("failed to delete user account: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("failed to get rows affected: %w", err)
	}
	if rows == 0 {
		return fmt.Errorf("user not found with ID %d", userID)
	}
	return nil
}

// DeleteUserTokens deletes all tokens associated with a user
func (r *UserDeletionRepository) DeleteUserTokens(
	ctx context.Context,
	userID int,
) error {
	if _, err := r.db.ExecContext(ctx, `DELETE FROM verification_tokens WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("failed to delete verification tokens: %w", err)
	}
	if _, err := r.db.ExecContext(ctx, `DELETE FROM email_update_tokens WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("failed to delete email update tokens: %w", err)
	}
	if _, err := r.db.ExecContext(ctx, `DELETE FROM password_reset_tokens WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("failed to delete password reset tokens: %w", err)
	}
	if _, err := r.db.ExecContext(ctx, `DELETE FROM failed_login_attempts WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("failed to delete failed login attempts: %w", err)
	}
	return nil
}

// DeleteUserContent deletes all content created by a user
func (r *UserDeletionRepository) DeleteUserContent(
	ctx context.Context,
	userID int,
) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM content_items WHERE user_id = ?`, userID)
	if err != nil {
		return fmt.Errorf("failed to delete user content: %w", err)
	}
	return nil
}

// DeleteUserComments deletes all comments posted by a user
func (r *UserDeletionRepository) DeleteUserComments(
	ctx context.Context,
	userID int,
) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM comments WHERE user_id = ?`, userID)
	if err != nil {
		return fmt.Errorf("failed to delete user comments: %w", err)
	}
	return nil
}

// DeleteUserMedia deletes all media files uploaded by a user
func (r *UserDeletionRepository) DeleteUserMedia(
	ctx context.Context,
	userID int,
) error {
	_, err := r.db.ExecContext(ctx, `DELETE FROM media_files WHERE user_id = ?`, userID)
	if err != nil {
		return fmt.Errorf("failed to delete user media: %w", err)
	}
	return nil
}

// CountUsersByRoleAndStatus counts users by role and status
func (r *UserDeletionRepository) CountUsersByRoleAndStatus(
	ctx context.Context,
	role string,
	status string,
) (int, error) {
	var count int
	err := r.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM users WHERE role = ? AND status = ?
	`, role, status).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("failed to count users by role and status: %w", err)
	}
	return count, nil
}

// NewUserDeletionRepository creates a new user deletion repository
func NewUserDeletionRepository(db *sql.DB) *UserDeletionRepository {
	return &UserDeletionRepository{
		db: db,
	}
}
