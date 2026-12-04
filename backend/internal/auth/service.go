package auth

import (
	"context"
	"errors"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"go.uber.org/zap"
)

var (
	ErrUserNotFound       = errors.New("user not found")
	ErrSessionInvalid     = errors.New("session is invalid or expired")
	ErrInvalidCredentials = errors.New("invalid email or password")
	ErrEmailTaken         = errors.New("email is already registered")
	ErrAccountLocked      = errors.New("account is temporarily locked")
	ErrAccountDisabled    = errors.New("account is disabled")
	ErrRegistrationClosed = errors.New("registration is closed")
	ErrPasswordMismatch   = errors.New("current password is incorrect")
	ErrInvalidEmail       = errors.New("invalid email address")
)

const (
	defaultSessionTTL   = 30 * 24 * time.Hour
	maxDisplayNameRunes = 64
)

type Service struct {
	repo             *Repository
	ttl              time.Duration
	registrationOpen bool
	log              *zap.Logger
}

func NewService(repo *Repository, ttl time.Duration, registrationOpen bool, log *zap.Logger) *Service {
	if ttl <= 0 {
		ttl = defaultSessionTTL
	}
	if log == nil {
		log = zap.NewNop()
	}
	return &Service{repo: repo, ttl: ttl, registrationOpen: registrationOpen, log: log}
}

// RegisterInput 是注册请求。
type RegisterInput struct {
	Email       string
	Password    string
	DisplayName string
}

func (s *Service) Register(ctx context.Context, in RegisterInput) (*SessionResult, error) {
	if !s.registrationOpen {
		return nil, ErrRegistrationClosed
	}
	email, err := normalizeEmail(in.Email)
	if err != nil {
		return nil, err
	}
	hash, err := HashPassword(in.Password)
	if err != nil {
		return nil, err
	}
	name := normalizeDisplayName(in.DisplayName, email)

	user := &User{Email: email, PasswordHash: hash, DisplayName: name, Status: StatusActive}
	if err := s.repo.CreateUser(ctx, user); err != nil {
		if errors.Is(err, errDuplicate) {
			return nil, ErrEmailTaken
		}
		return nil, err
	}
	s.log.Info("user registered", zap.Int64("user_id", user.ID))
	return s.startSession(ctx, user, "", "")
}

func (s *Service) Profile(ctx context.Context, userID int64) (*User, error) {
	return s.repo.GetUserByID(ctx, userID)
}

func (s *Service) ChangePassword(ctx context.Context, userID, sessionID int64, current, next string) error {
	user, err := s.repo.GetUserByID(ctx, userID)
	if err != nil {
		return err
	}
	if err := VerifyPassword(user.PasswordHash, current); err != nil {
		return ErrPasswordMismatch
	}
	hash, err := HashPassword(next)
	if err != nil {
		return err
	}
	if err := s.repo.UpdatePassword(ctx, user.ID, hash); err != nil {
		return err
	}
	// 保留当前会话，其余设备使用新密码重新登录。
	if err := s.repo.DeleteOtherSessions(ctx, user.ID, sessionID); err != nil {
		return err
	}
	s.log.Info("password changed", zap.Int64("user_id", user.ID))
	return nil
}

func normalizeEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if email == "" || len(email) > 254 {
		return "", ErrInvalidEmail
	}
	// 只接受纯邮箱地址，拒绝包含显示名的写法。
	addr, err := mail.ParseAddress(email)
	if err != nil || addr.Address != email {
		return "", ErrInvalidEmail
	}
	local, domain, ok := strings.Cut(email, "@")
	if !ok || local == "" || !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") {
		return "", ErrInvalidEmail
	}
	return email, nil
}

func normalizeDisplayName(raw, email string) string {
	name := strings.TrimSpace(raw)
	if name == "" {
		name, _, _ = strings.Cut(email, "@")
	}
	if utf8.RuneCountInString(name) > maxDisplayNameRunes {
		runes := []rune(name)
		name = string(runes[:maxDisplayNameRunes])
	}
	return name
}
