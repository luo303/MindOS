package auth

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// ValidateAuthorizationSessionTx locks the account and initiating session
// during the commit of an outbound OAuth authorization.
func ValidateAuthorizationSessionTx(ctx context.Context, tx *gorm.DB, userID, sessionID int64) error {
	if userID <= 0 || sessionID <= 0 {
		return ErrSessionInvalid
	}
	tx = tx.WithContext(ctx)
	if _, err := lockAuthorizationUser(tx, userID); err != nil {
		return err
	}
	var session Session
	err := tx.Clauses(clause.Locking{Strength: "SHARE"}).Select("id", "expires_at").
		Where("id = ? AND user_id = ?", sessionID, userID).Take(&session).Error
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && !session.ExpiresAt.After(time.Now()) {
		return ErrSessionInvalid
	}
	if err != nil {
		return fmt.Errorf("auth: recheck authorization session: %w", err)
	}
	return nil
}

func lockAuthorizationUser(tx *gorm.DB, userID int64) (*User, error) {
	var user User
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Select("id", "email", "display_name", "status", "locked_until").
		Where("id = ?", userID).Take(&user).Error
	if err != nil {
		return nil, translateUserError("lock authorization account", err)
	}
	if user.Status != StatusActive {
		return nil, ErrAccountDisabled
	}
	if user.LockedUntil != nil && user.LockedUntil.After(time.Now()) {
		return nil, ErrAccountLocked
	}
	return &user, nil
}
