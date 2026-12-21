package user

import (
	"context"
	"errors"
	"fmt"

	"github.com/aristorinjuang/lesstruct/kernel"
)

var (
	// ErrLastAdminDeletionForbidden is returned when attempting to delete the last admin
	ErrLastAdminDeletionForbidden = errors.New("cannot delete the last administrator account")
	// ErrInvalidConfirmationString is returned when the confirmation string is invalid
	ErrInvalidConfirmationString = errors.New("invalid confirmation string")
)

// AccountDeletionServiceInterface defines the interface for account deletion operations
type AccountDeletionServiceInterface interface {
	DeleteAccount(ctx context.Context, principal kernel.Principal, userEmail string) error
	ValidateConfirmationString(confirmation string) error
}

// deletionUserStore is the user-repository subset account deletion needs.
type deletionUserStore interface {
	GetUserByID(ctx context.Context, userID int) (*User, error)
}

// userDeletionStore is the deletion subset account deletion needs.
type userDeletionStore interface {
	CountUsersByRoleAndStatus(ctx context.Context, role, status string) (int, error)
	DeleteAllUserData(ctx context.Context, userID int) error
}

// AccountDeletionOption configures an AccountDeletionService.
type AccountDeletionOption func(*AccountDeletionService)

// WithUserCleaners registers the module cleaners account deletion
// calls after the account's own rows are removed (kernel.UserCleaner:
// comments, reactions, the assistant, …). Each cleaner erases one
// module's rows for the user; a failure is logged and never blocks the
// deletion or the remaining cleaners.
func WithUserCleaners(cleaners ...kernel.UserCleaner) AccountDeletionOption {
	return func(s *AccountDeletionService) {
		s.cleaners = append(s.cleaners, cleaners...)
	}
}

// AccountDeletionService handles account deletion operations
type AccountDeletionService struct {
	userRepo     deletionUserStore
	deletionRepo userDeletionStore
	emailService Mailer
	logger       kernel.Logger
	cleaners     []kernel.UserCleaner
}

// ValidateConfirmationString validates that the confirmation string is exactly "DELETE"
func (s *AccountDeletionService) ValidateConfirmationString(confirmation string) error {
	if confirmation != "DELETE" {
		return ErrInvalidConfirmationString
	}
	return nil
}

// isLastAdmin checks if the user is the last active administrator
func (s *AccountDeletionService) isLastAdmin(ctx context.Context, userID int) (bool, error) {
	// Get user to check if they're an admin
	user, err := s.userRepo.GetUserByID(ctx, userID)
	if err != nil {
		return false, fmt.Errorf("failed to get user: %w", err)
	}

	// If user is not an admin, they can be deleted
	if user.Role != "Admin" {
		return false, nil
	}

	// Count active admins
	adminCount, err := s.deletionRepo.CountUsersByRoleAndStatus(ctx, "Admin", "active")
	if err != nil {
		return false, fmt.Errorf("failed to count admins: %w", err)
	}

	return adminCount == 1, nil
}

// DeleteAccount performs a hard delete of a user account and all associated data
func (s *AccountDeletionService) DeleteAccount(ctx context.Context, principal kernel.Principal, userEmail string) error {
	userID, err := principalID(principal)
	if err != nil {
		return err
	}
	username := principal.Username
	// Check if user is the last admin
	isLastAdmin, err := s.isLastAdmin(ctx, userID)
	if err != nil {
		return fmt.Errorf("failed to check last admin status: %w", err)
	}
	if isLastAdmin {
		return ErrLastAdminDeletionForbidden
	}

	// Delete all user data in a single transaction
	if err := s.deletionRepo.DeleteAllUserData(ctx, userID); err != nil {
		return fmt.Errorf("failed to delete user data: %w", err)
	}

	// Erase the person's rows in every module that registered a
	// cleaner. A cleaner's failure is logged and skipped: the account
	// is already deleted, and one module's storage problem must not
	// strand the rest.
	for _, cleaner := range s.cleaners {
		if cleaner == nil {
			continue
		}
		if err := cleaner.DeleteByUserID(ctx, userID); err != nil {
			s.logger.Error("failed to delete user data from a module cleaner: %v", err)
		}
	}

	// Send deletion notification email (non-blocking)
	if err := s.emailService.SendAccountDeletedNotification(ctx, userEmail, username); err != nil {
		// Log error but don't fail the operation
		s.logger.Error("failed to send account deletion notification email: %v", err)
	}

	return nil
}

// NewAccountDeletionService creates a new account deletion service. A nil
// logger degrades to a discard sink so the service is safe to construct in
// any context.
func NewAccountDeletionService(
	userRepo deletionUserStore,
	deletionRepo userDeletionStore,
	emailService Mailer,
	logger kernel.Logger,
	opts ...AccountDeletionOption,
) *AccountDeletionService {
	if logger == nil {
		logger = discardLogger{}
	}
	s := &AccountDeletionService{
		userRepo:     userRepo,
		deletionRepo: deletionRepo,
		emailService: emailService,
		logger:       logger,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}
