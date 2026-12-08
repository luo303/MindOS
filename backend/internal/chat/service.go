package chat

import (
	"context"

	"go.uber.org/zap"
	"gorm.io/gorm"

	"github.com/luo303/mindos/backend/internal/agent"
	"github.com/luo303/mindos/backend/internal/approval"
	"github.com/luo303/mindos/backend/internal/chatmodel"
	"github.com/luo303/mindos/backend/internal/memory"
)

// ModelResolver 是对话模型配置的读取能力。*chatmodel.Service 满足它。
type ModelResolver interface {
	Resolve(ctx context.Context, ownerID int64, id *int64) (*chatmodel.Resolved, error)
	Touch(ctx context.Context, ownerID, id int64) error
}

// AnswererBuilder 为一次问答或审批恢复构造执行体。
type AnswererBuilder interface {
	Build(target *chatmodel.Resolved, meta agent.RunMeta, registry *agent.Registry, question string, onHits func([]agent.Numbered)) agent.Runner
}

// RunStore 写入问答运行记录。
type RunStore interface {
	Create(ctx context.Context, run *Run) error
}

type ExternalTools interface {
	// Load with nil connection IDs reads the account's enabled tools.
	Load(ctx context.Context, ownerID int64, connectionIDs []int64) ([]agent.ExternalTool, error)
	Validate(ctx context.Context, ownerID int64, tool agent.ExternalTool) error
	ValidateWrite(ctx context.Context, tx *gorm.DB, ownerID int64, target agent.ExternalTarget) error
}

// Service 编排一次问答。
type Service struct {
	models      ModelResolver
	runs        RunStore
	builder     AnswererBuilder
	convs       *ConversationRepository
	memory      *ConversationMemory
	approvals   *approval.Service
	log         *zap.Logger
	preferences *memory.Service
	batches     *batchRepository
	external    ExternalTools
}

func (s *Service) WithExternalTools(tools ExternalTools) *Service {
	s.external = tools
	if s.batches != nil && tools != nil {
		s.batches.validateExternal = tools.ValidateWrite
	}
	return s
}

// NewService 组装编排层。依赖全部由 cmd/server 注入；memory 允许为 nil。
func NewService(models ModelResolver, runs RunStore, builder AnswererBuilder, convs *ConversationRepository, memory *ConversationMemory, approvals *approval.Service, log *zap.Logger) *Service {
	if log == nil {
		log = zap.NewNop()
	}
	svc := &Service{
		models:    models,
		runs:      runs,
		builder:   builder,
		convs:     convs,
		memory:    memory,
		approvals: approvals,
		log:       log,
	}
	if convs != nil {
		svc.batches = &batchRepository{db: convs.db, approvals: approvals}
	}
	return svc
}

func (s *Service) saveRun(ctx context.Context, run *Run) int64 {
	if err := s.runs.Create(ctx, run); err != nil {
		// 即使运行记录写入失败，也要发送 done。
		s.log.Warn("save qa run failed", zap.Error(err))
		return 0
	}
	return run.ID
}
