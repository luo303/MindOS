package todo

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
)

const (
	maxTitleRunes       = 200
	maxDescriptionRunes = 5000
)

const maxBatchDelete = 100

var (
	ErrNoIDs              = errors.New("at least one todo id is required")
	ErrTooManyIDs         = errors.New("too many todo ids")
	ErrInvalidTitle       = errors.New("todo title is required")
	ErrTitleTooLong       = errors.New("todo title is too long")
	ErrDescriptionTooLong = errors.New("todo description is too long")
	ErrInvalidPriority    = errors.New("todo priority must be 1, 2 or 3")
	ErrInvalidStatus      = errors.New("todo status is invalid")
)

// Service 是待办业务层。手动 API 与 Agent 工具都调它。
type Service struct {
	repo *Repository
}

func NewService(repo *Repository) *Service {
	return &Service{repo: repo}
}

type writeTransactionKey struct{}

// WithWriteTransaction 只给批准后的工具闭包绑定同库短事务，不修改共享服务。
func WithWriteTransaction(ctx context.Context, tx *gorm.DB) context.Context {
	return context.WithValue(ctx, writeTransactionKey{}, tx)
}

func (s *Service) writeRepository(ctx context.Context) *Repository {
	if tx, ok := ctx.Value(writeTransactionKey{}).(*gorm.DB); ok {
		return NewRepository(tx)
	}
	return s.repo
}

type CreateInput struct {
	Title       string
	Description string
	Priority    int
	DueAt       *time.Time
	Source      string
	SourceRef   JSON
	ApprovalID  *int64
}

func (s *Service) Create(ctx context.Context, ownerID int64, in CreateInput) (*Todo, error) {
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return nil, ErrInvalidTitle
	}
	if utf8.RuneCountInString(title) > maxTitleRunes {
		return nil, ErrTitleTooLong
	}
	if utf8.RuneCountInString(in.Description) > maxDescriptionRunes {
		return nil, ErrDescriptionTooLong
	}
	if in.Priority == 0 {
		in.Priority = 2
	}
	if in.Priority < 1 || in.Priority > 3 {
		return nil, ErrInvalidPriority
	}
	source := in.Source
	if source == "" {
		source = SourceManual
	}
	if source != SourceManual && source != SourceAI {
		return nil, errors.New("todo source is invalid")
	}
	if in.SourceRef == nil {
		in.SourceRef = JSON{}
	}
	t := &Todo{
		OwnerID:     ownerID,
		Title:       title,
		Description: strings.TrimSpace(in.Description),
		Status:      StatusOpen,
		Priority:    in.Priority,
		DueAt:       in.DueAt,
		Source:      source,
		SourceRef:   in.SourceRef,
		ApprovalID:  in.ApprovalID,
	}
	if err := s.writeRepository(ctx).Create(ctx, t); err != nil {
		return nil, err
	}
	return t, nil
}

type UpdateInput struct {
	Title       *string
	Description *string
	Status      *string
	Priority    *int
	DueAt       *time.Time
	ClearDue    bool
}

func (s *Service) Update(ctx context.Context, ownerID, id int64, in UpdateInput) (*Todo, error) {
	updates := map[string]any{}
	if in.Title != nil {
		title := strings.TrimSpace(*in.Title)
		if title == "" {
			return nil, ErrInvalidTitle
		}
		if utf8.RuneCountInString(title) > maxTitleRunes {
			return nil, ErrTitleTooLong
		}
		updates["title"] = title
	}
	if in.Description != nil {
		if utf8.RuneCountInString(*in.Description) > maxDescriptionRunes {
			return nil, ErrDescriptionTooLong
		}
		updates["description"] = strings.TrimSpace(*in.Description)
	}
	if in.Priority != nil {
		if *in.Priority < 1 || *in.Priority > 3 {
			return nil, ErrInvalidPriority
		}
		updates["priority"] = *in.Priority
	}
	if in.Status != nil {
		switch *in.Status {
		case StatusOpen, StatusInProgress, StatusDone, StatusCancelled:
		default:
			return nil, ErrInvalidStatus
		}
		updates["status"] = *in.Status
		if *in.Status == StatusDone {
			updates["completed_at"] = time.Now().UTC()
		} else {
			updates["completed_at"] = nil
		}
	}
	if in.ClearDue {
		updates["due_at"] = nil
	} else if in.DueAt != nil {
		updates["due_at"] = *in.DueAt
	}
	return s.writeRepository(ctx).Update(ctx, ownerID, id, updates)
}

func (s *Service) Get(ctx context.Context, ownerID, id int64) (*Todo, error) {
	return s.repo.Get(ctx, ownerID, id)
}

func (s *Service) List(ctx context.Context, ownerID int64, f Filter) ([]Todo, error) {
	if f.Status != "" {
		switch f.Status {
		case StatusOpen, StatusInProgress, StatusDone, StatusCancelled:
		default:
			return nil, ErrInvalidStatus
		}
	}
	return s.repo.List(ctx, ownerID, f)
}

func (s *Service) Delete(ctx context.Context, ownerID, id int64) error {
	return s.repo.SoftDelete(ctx, ownerID, id)
}

// DeleteMany 批量删除；去重、校验上限后一次 UPDATE。
// 返回实际删除条数，允许部分 ID 已不存在。
func (s *Service) DeleteMany(ctx context.Context, ownerID int64, ids []int64) (int64, error) {
	seen := make(map[int64]struct{}, len(ids))
	clean := make([]int64, 0, len(ids))
	for _, id := range ids {
		if id <= 0 {
			return 0, ErrNotFound
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		clean = append(clean, id)
	}
	if len(clean) == 0 {
		return 0, ErrNoIDs
	}
	if len(clean) > maxBatchDelete {
		return 0, ErrTooManyIDs
	}
	return s.writeRepository(ctx).SoftDeleteMany(ctx, ownerID, clean)
}
