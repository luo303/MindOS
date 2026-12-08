package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
)

// This sentinel cannot be used as a bcrypt hash for login or password change.
const githubOnlyPasswordHash = "!github-only"

var (
	errGitHubUnlinked         = errors.New("GitHub identity is not linked")
	errGitHubIdentityConflict = errors.New("GitHub identity or account already linked")
)

type githubIdentity struct {
	GitHubUserID int64 `gorm:"column:github_user_id;primaryKey;autoIncrement:false"`
	UserID       int64
}

func (githubIdentity) TableName() string { return "github_identities" }

func (s *Service) githubLinked(ctx context.Context, userID int64) (bool, error) {
	if userID <= 0 {
		return false, ErrSessionInvalid
	}
	var count int64
	err := s.repo.githubDB(ctx).Model(&githubIdentity{}).Where("user_id = ?", userID).Count(&count).Error
	if err != nil {
		return false, fmt.Errorf("auth: count GitHub identities: %w", err)
	}
	return count != 0, nil
}

// githubLink receives a verified GitHub ID and the MindOS session reauthenticated
// by the callback. The session must still be active when the link is written.
func (s *Service) githubLink(ctx context.Context, p Principal, githubUserID int64) error {
	if githubUserID <= 0 {
		return ErrInvalidCredentials
	}
	return s.repo.githubDB(ctx).Transaction(func(tx *gorm.DB) error {
		if err := ValidateAuthorizationSessionTx(ctx, tx, p.UserID, p.SessionID); err != nil {
			return err
		}
		err := insertGitHubIdentity(tx, p.UserID, githubUserID)
		if !errors.Is(err, errGitHubIdentityConflict) {
			return err
		}
		var count int64
		err = tx.Model(&githubIdentity{}).Where("user_id = ? AND github_user_id = ?", p.UserID, githubUserID).
			Count(&count).Error
		if err != nil {
			return fmt.Errorf("auth: recheck GitHub identity: %w", err)
		}
		if count == 0 {
			return errGitHubIdentityConflict
		}
		return nil
	})
}

func (s *Service) githubSignIn(ctx context.Context, githubUserID int64, userAgent, clientIP string) (*SessionResult, error) {
	if githubUserID <= 0 {
		return nil, ErrInvalidCredentials
	}
	var result *SessionResult
	err := s.repo.githubDB(ctx).Transaction(func(tx *gorm.DB) error {
		var identity githubIdentity
		err := tx.Select("user_id").Where("github_user_id = ?", githubUserID).Take(&identity).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return errGitHubUnlinked
		}
		if err != nil {
			return fmt.Errorf("auth: find GitHub identity: %w", err)
		}
		user, err := lockAuthorizationUser(tx, identity.UserID)
		if err != nil {
			return err
		}
		result, err = s.startGitHubSession(ctx, tx, user, userAgent, clientIP)
		return err
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// githubRegister takes the verified primary email from the authenticated GitHub
// email API. The local user, identity, and first session commit together.
func (s *Service) githubRegister(ctx context.Context, githubUserID int64, primaryEmail, userAgent, clientIP string) (*SessionResult, error) {
	if !s.registrationOpen {
		return nil, ErrRegistrationClosed
	}
	if githubUserID <= 0 {
		return nil, ErrInvalidCredentials
	}
	email, err := normalizeEmail(primaryEmail)
	if err != nil {
		return nil, err
	}
	user := &User{Email: email, DisplayName: normalizeDisplayName("", email), PasswordHash: githubOnlyPasswordHash, Status: StatusActive}
	var result *SessionResult
	err = s.repo.githubDB(ctx).Transaction(func(tx *gorm.DB) error {
		if err := NewRepository(tx).CreateUser(ctx, user); err != nil {
			return err
		}
		if err := insertGitHubIdentity(tx, user.ID, githubUserID); err != nil {
			return err
		}
		result, err = s.startGitHubSession(ctx, tx, user, userAgent, clientIP)
		return err
	})
	if err == nil {
		return result, nil
	}
	if errors.Is(err, errDuplicate) || errors.Is(err, errGitHubIdentityConflict) {
		// A simultaneous callback may have created the same identity. Retry
		// using the GitHub ID alone, including when the email also conflicted.
		if session, signInErr := s.githubSignIn(ctx, githubUserID, userAgent, clientIP); !errors.Is(signInErr, errGitHubUnlinked) {
			return session, signInErr
		}
		if errors.Is(err, errDuplicate) {
			return nil, ErrEmailTaken
		}
	}
	return nil, err
}

func insertGitHubIdentity(tx *gorm.DB, userID, githubUserID int64) error {
	identity := githubIdentity{GitHubUserID: githubUserID, UserID: userID}
	res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&identity)
	if res.Error != nil {
		return fmt.Errorf("auth: store GitHub identity: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return errGitHubIdentityConflict
	}
	return nil
}

func (s *Service) startGitHubSession(ctx context.Context, tx *gorm.DB, user *User, userAgent, clientIP string) (*SessionResult, error) {
	scoped := *s
	scoped.repo = NewRepository(tx)
	now := time.Now().UTC()
	if err := scoped.repo.RecordLoginSuccess(ctx, user.ID, now); err != nil {
		return nil, err
	}
	user.LastLoginAt = &now
	return scoped.startSession(ctx, user, userAgent, clientIP)
}

func (r *Repository) githubDB(ctx context.Context) *gorm.DB {
	return r.db.Session(&gorm.Session{Context: ctx, Logger: logger.Default.LogMode(logger.Silent)})
}
