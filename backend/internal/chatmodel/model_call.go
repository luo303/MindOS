package chatmodel

import (
	"context"
	"fmt"
	"time"
)

// Resolved 含明文 API Key，仅用于模型调用。
type Resolved struct {
	ID            int64
	Name          string
	BaseURL       string
	Model         string
	APIKey        string
	Temperature   *float32
	MaxTokens     *int
	ContextWindow *int
}

type Probe struct {
	Model   string
	Reply   string
	Latency time.Duration
}

type Prober func(ctx context.Context, target *Resolved) (Probe, error)

func (s *Service) Resolve(ctx context.Context, ownerID int64, id *int64) (*Resolved, error) {
	item, err := s.repo.Resolve(ctx, ownerID, id)
	if err != nil {
		return nil, err
	}
	resolved := &Resolved{
		ID:            item.ID,
		Name:          item.Name,
		BaseURL:       item.BaseURL,
		Model:         item.Model,
		Temperature:   item.Temperature,
		MaxTokens:     item.MaxTokens,
		ContextWindow: item.ContextWindow,
	}
	if len(item.APIKeyCipher) > 0 {
		key, err := s.cipher.Decrypt(item.APIKeyCipher, AADForOwner(item.OwnerID))
		if err != nil {
			return nil, fmt.Errorf("chat model %d: %w", item.ID, err)
		}
		resolved.APIKey = key
	}
	return resolved, nil
}

func (s *Service) Touch(ctx context.Context, ownerID, id int64) error {
	return s.repo.Touch(ctx, ownerID, id)
}

func (s *Service) Test(ctx context.Context, ownerID, id int64) (*Probe, error) {
	if s.prober == nil {
		return nil, fmt.Errorf("%w: connectivity test is not available", ErrNotConfigured)
	}
	target, err := s.Resolve(ctx, ownerID, &id)
	if err != nil {
		return nil, err
	}
	probe, err := s.prober(ctx, target)
	if err != nil {
		return nil, err
	}
	probe.Model = target.Model
	return &probe, nil
}
