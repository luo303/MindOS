package chatmodel

import (
	"context"
	"errors"
	"strings"
	"time"
)

var (
	ErrNotFound      = errors.New("chat model not found")
	ErrNameConflict  = errors.New("chat model name already exists")
	ErrNotConfigured = errors.New("no chat model is configured")
	ErrNotSelected   = errors.New("multiple chat models configured but none is default")
	ErrInvalidInput  = errors.New("invalid chat model input")
)

type View struct {
	ID               int64      `json:"id"`
	Name             string     `json:"name"`
	BaseURL          string     `json:"base_url"`
	Model            string     `json:"model"`
	APIKeyHint       string     `json:"api_key_hint"`
	APIKeyConfigured bool       `json:"api_key_configured"`
	Temperature      *float32   `json:"temperature"`
	MaxTokens        *int       `json:"max_tokens"`
	ContextWindow    *int       `json:"context_window"`
	IsDefault        bool       `json:"is_default"`
	LastUsedAt       *time.Time `json:"last_used_at"`
	CreatedAt        time.Time  `json:"created_at"`
	UpdatedAt        time.Time  `json:"updated_at"`
}

type CreateInput struct {
	Name          string
	BaseURL       string
	Model         string
	APIKey        string
	Temperature   *float32
	MaxTokens     *int
	ContextWindow *int
	IsDefault     bool
}

// UpdateInput.APIKey 缺省时保留，空字符串清除，其余值替换。
type UpdateInput struct {
	Name          string
	BaseURL       string
	Model         string
	APIKey        *string
	Temperature   *float32
	MaxTokens     *int
	ContextWindow *int
}

type Service struct {
	repo   *Repository
	cipher *Cipher
	prober Prober
}

func NewService(repo *Repository, cipher *Cipher, prober Prober) *Service {
	return &Service{repo: repo, cipher: cipher, prober: prober}
}

func (s *Service) List(ctx context.Context, ownerID int64) ([]View, error) {
	items, err := s.repo.List(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	views := make([]View, 0, len(items))
	for i := range items {
		views = append(views, *viewOf(&items[i]))
	}
	return views, nil
}

func (s *Service) Create(ctx context.Context, ownerID int64, in CreateInput) (*View, error) {
	name, baseURL, model, err := normalizeModel(in.Name, in.BaseURL, in.Model)
	if err != nil {
		return nil, err
	}
	if err := validateOptions(in.Temperature, in.MaxTokens, in.ContextWindow); err != nil {
		return nil, err
	}

	item := &ChatModel{
		OwnerID:       ownerID,
		Name:          name,
		BaseURL:       baseURL,
		Model:         model,
		Temperature:   in.Temperature,
		MaxTokens:     in.MaxTokens,
		ContextWindow: in.ContextWindow,
	}
	if key := strings.TrimSpace(in.APIKey); key != "" {
		if err := validateKey(key); err != nil {
			return nil, err
		}
		cipherText, err := s.cipher.Encrypt(key, AADForOwner(ownerID))
		if err != nil {
			return nil, err
		}
		item.APIKeyCipher = cipherText
		item.APIKeyHint = hintOf(key)
	}

	total, err := s.repo.Count(ctx, ownerID)
	if err != nil {
		return nil, err
	}
	// 先以"非默认"插入，再单独设默认：这样只有一条写入路径，
	// 也不会在旧默认还在时撞 chat_models_default_uniq。
	if err := s.repo.Create(ctx, item); err != nil {
		if errors.Is(err, errDuplicate) {
			return nil, ErrNameConflict
		}
		return nil, err
	}
	if in.IsDefault || total == 0 {
		if err := s.repo.SetDefault(ctx, ownerID, item.ID); err != nil {
			return nil, err
		}
	}
	return s.reload(ctx, ownerID, item.ID)
}

func (s *Service) Update(ctx context.Context, ownerID, id int64, in UpdateInput) (*View, error) {
	current, err := s.repo.Get(ctx, ownerID, id)
	if err != nil {
		return nil, err
	}
	name, baseURL, model, err := normalizeModel(in.Name, in.BaseURL, in.Model)
	if err != nil {
		return nil, err
	}
	if err := validateOptions(in.Temperature, in.MaxTokens, in.ContextWindow); err != nil {
		return nil, err
	}

	current.Name = name
	current.BaseURL = baseURL
	current.Model = model
	current.Temperature = in.Temperature
	current.MaxTokens = in.MaxTokens
	current.ContextWindow = in.ContextWindow

	// Key 三态：nil 保留原密文，空串清除，有值则重新加密。
	// 清除时连 hint 一起清掉，否则界面会显示"已配置 ****a1b2"但其实没有 Key。
	if in.APIKey != nil {
		key := strings.TrimSpace(*in.APIKey)
		if key == "" {
			current.APIKeyCipher = nil
			current.APIKeyHint = ""
		} else {
			if err := validateKey(key); err != nil {
				return nil, err
			}
			// AAD 用行上的 OwnerID 而不是入参：两者理应相同，
			// 但密文必须跟着行走，用入参会让"读出来的行被写回去"时换一个 AAD。
			cipherText, err := s.cipher.Encrypt(key, AADForOwner(current.OwnerID))
			if err != nil {
				return nil, err
			}
			current.APIKeyCipher = cipherText
			current.APIKeyHint = hintOf(key)
		}
	}

	if err := s.repo.Update(ctx, current); err != nil {
		if errors.Is(err, errDuplicate) {
			return nil, ErrNameConflict
		}
		return nil, err
	}
	return s.reload(ctx, ownerID, id)
}

// 删除默认模型后由用户选择新的默认项。
func (s *Service) Delete(ctx context.Context, ownerID, id int64) error {
	return s.repo.Delete(ctx, ownerID, id)
}

func (s *Service) SetDefault(ctx context.Context, ownerID, id int64) (*View, error) {
	if err := s.repo.SetDefault(ctx, ownerID, id); err != nil {
		return nil, err
	}
	return s.reload(ctx, ownerID, id)
}

// reload 返回数据库写入后的时间戳与默认状态。
func (s *Service) reload(ctx context.Context, ownerID, id int64) (*View, error) {
	item, err := s.repo.Get(ctx, ownerID, id)
	if err != nil {
		return nil, err
	}
	return viewOf(item), nil
}

func viewOf(item *ChatModel) *View {
	return &View{
		ID:               item.ID,
		Name:             item.Name,
		BaseURL:          item.BaseURL,
		Model:            item.Model,
		APIKeyHint:       item.APIKeyHint,
		APIKeyConfigured: len(item.APIKeyCipher) > 0,
		Temperature:      item.Temperature,
		MaxTokens:        item.MaxTokens,
		ContextWindow:    item.ContextWindow,
		IsDefault:        item.IsDefault,
		LastUsedAt:       item.LastUsedAt,
		CreatedAt:        item.CreatedAt,
		UpdatedAt:        item.UpdatedAt,
	}
}
