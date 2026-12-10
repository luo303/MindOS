package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"go.uber.org/zap"
)

const (
	maxLoginFailures = 5
	lockDuration     = 15 * time.Minute
	// 最近活动仅供展示。校验会话时限制写入频率。
	sessionTouchInterval = 5 * time.Minute
	maxUserAgentBytes    = 512
)

type LoginInput struct {
	Email     string
	Password  string
	UserAgent string
	ClientIP  string
}

// SessionResult 只在登录响应中携带明文 token。
type SessionResult struct {
	User      *User
	Token     string
	ExpiresAt time.Time
}

func (s *Service) Login(ctx context.Context, in LoginInput) (*SessionResult, error) {
	email, err := normalizeEmail(in.Email)
	if err != nil {
		return nil, ErrInvalidCredentials
	}

	user, err := s.repo.GetPasswordUserByEmail(ctx, email)
	if errors.Is(err, ErrUserNotFound) {
		// 不存在的邮箱也跑一次 bcrypt，让两条路径的耗时接近。
		compareDummy(in.Password)
		return nil, ErrInvalidCredentials
	}
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	if user.LockedUntil != nil && user.LockedUntil.After(now) {
		return nil, ErrAccountLocked
	}
	if user.Status != StatusActive {
		return nil, ErrAccountDisabled
	}
	if err := VerifyPassword(user.PasswordHash, in.Password); err != nil {
		// 锁定由数据库原子累加：并发尝试不会漏计。
		if recErr := s.repo.RecordLoginFailure(ctx, user.ID, maxLoginFailures, now.Add(lockDuration)); recErr != nil {
			s.log.Warn("record login failure", zap.Int64("user_id", user.ID), zap.Error(recErr))
		}
		if user.FailedLogins+1 >= maxLoginFailures {
			return nil, ErrAccountLocked
		}
		return nil, ErrInvalidCredentials
	}

	if err := s.repo.RecordLoginSuccess(ctx, user.ID, now); err != nil {
		s.log.Warn("record login success", zap.Int64("user_id", user.ID), zap.Error(err))
	}
	user.FailedLogins = 0
	user.LockedUntil = nil
	user.LastLoginAt = &now
	return s.startSession(ctx, user, in.UserAgent, in.ClientIP)
}

func (s *Service) Authenticate(ctx context.Context, token string) (Principal, error) {
	if token == "" {
		return Principal{}, ErrSessionInvalid
	}
	row, err := s.repo.SessionAuthByHash(ctx, hashToken(token))
	if err != nil {
		return Principal{}, err
	}
	now := time.Now().UTC()
	if !row.ExpiresAt.After(now) {
		_ = s.repo.DeleteSessionByID(ctx, row.SessionID)
		return Principal{}, ErrSessionInvalid
	}
	if row.Status != StatusActive {
		return Principal{}, ErrAccountDisabled
	}
	if now.Sub(row.LastSeenAt) >= sessionTouchInterval {
		if err := s.repo.TouchSession(ctx, row.SessionID, now); err != nil {
			// 只影响"最近活动"这个展示字段，不能因此让请求 401。
			s.log.Warn("touch session", zap.Int64("session_id", row.SessionID), zap.Error(err))
		}
	}
	return Principal{
		UserID:      row.UserID,
		SessionID:   row.SessionID,
		Email:       row.Email,
		DisplayName: row.DisplayName,
	}, nil
}

func (s *Service) Logout(ctx context.Context, sessionID int64) error {
	return s.repo.DeleteSessionByID(ctx, sessionID)
}

func (s *Service) LogoutAll(ctx context.Context, userID, keepSessionID int64) error {
	return s.repo.DeleteOtherSessions(ctx, userID, keepSessionID)
}

func (s *Service) startSession(ctx context.Context, user *User, userAgent, clientIP string) (*SessionResult, error) {
	token, hash, err := newToken()
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	session := &Session{
		UserID:     user.ID,
		TokenHash:  hash,
		UserAgent:  truncateBytes(userAgent, maxUserAgentBytes),
		ClientIP:   clientIP,
		CreatedAt:  now,
		LastSeenAt: now,
		ExpiresAt:  now.Add(s.ttl),
	}
	if err := s.repo.CreateSession(ctx, session); err != nil {
		return nil, err
	}
	return &SessionResult{User: user, Token: token, ExpiresAt: session.ExpiresAt}, nil
}

// newToken 返回交给客户端的随机 token 和用于落库的 SHA-256 哈希。
func newToken() (string, []byte, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", nil, fmt.Errorf("generate session token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(buf)
	return token, hashToken(token), nil
}

func hashToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// truncateBytes 按字节截断，用于 UA 这种纯展示字段。
// 截断处可能切坏一个 UTF-8 字符，所以退回到最近的分界点。
func truncateBytes(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := s[:limit]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut
}
