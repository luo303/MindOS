package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type Cipher interface {
	Encrypt(string, []byte) ([]byte, error)
	Decrypt([]byte, []byte) (string, error)
}

type Store struct {
	db     *gorm.DB
	cipher Cipher
}

func NewStore(db *gorm.DB, cipher Cipher) *Store {
	return &Store{db: db.Session(&gorm.Session{Logger: logger.Default.LogMode(logger.Silent)}), cipher: cipher}
}

func (s *Store) Save(ctx context.Context, purpose, binding string, data any) (string, error) {
	if binding == "" || purpose == "" {
		return "", ErrState
	}
	state := rand.Text()
	raw, err := json.Marshal(data)
	if err != nil {
		return "", ErrState
	}
	sealed, err := s.cipher.Encrypt(string(raw), stateAAD(purpose, state))
	if err != nil {
		return "", ErrState
	}
	db := s.db.WithContext(ctx)
	if err := db.Exec("DELETE FROM oauth_flows WHERE expires_at <= now()").Error; err != nil {
		return "", err
	}
	key := sha256.Sum256([]byte(state))
	actor := sha256.Sum256([]byte(binding))
	if err := db.Exec(`INSERT INTO oauth_flows(state_hash, purpose, binding_hash, payload, expires_at)
		SELECT ?, ?, ?, ?, now() + interval '10 minutes'`, key[:], purpose, actor[:], sealed).Error; err != nil {
		return "", err
	}
	return state, nil
}

func (s *Store) Take(ctx context.Context, purpose, binding, state string, dst any) error {
	if binding == "" || purpose == "" || state == "" || len(state) > 128 {
		return ErrState
	}
	key := sha256.Sum256([]byte(state))
	actor := sha256.Sum256([]byte(binding))
	var sealed []byte
	err := s.db.WithContext(ctx).Raw(`DELETE FROM oauth_flows
		WHERE state_hash = ? AND purpose = ? AND binding_hash = ? AND expires_at > now() RETURNING payload`,
		key[:], purpose, actor[:]).Row().Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrState
	}
	if err != nil {
		return err
	}
	raw, err := s.cipher.Decrypt(sealed, stateAAD(purpose, state))
	if err != nil || json.Unmarshal([]byte(raw), dst) != nil {
		return ErrState
	}
	return nil
}

func stateAAD(purpose, state string) []byte {
	return []byte("mindos:oauth-flow:" + purpose + ":" + state)
}
