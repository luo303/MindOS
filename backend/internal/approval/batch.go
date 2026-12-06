package approval

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"gorm.io/gorm"
)

// InTransaction 将审批服务绑定到宿主的短事务，不改变共享服务实例。
func (service *Service) InTransaction(tx *gorm.DB) *Service {
	return &Service{repo: NewRepository(tx), ttl: service.ttl}
}

// BatchItem 是已经静态校验、待写入的提案，位置是批内从一开始的次序。
type BatchItem struct {
	OwnerID, ConversationID, UserMessageID, ChatModelID, BatchID int64
	Position, Ordinal                                            int
	CallID, Tool, Summary                                        string
	Arguments                                                    json.RawMessage
	Target                                                       *MCPTarget
	ExpiresAt                                                    time.Time
}

// CreateBatchItem 创建提案；调用方用同一短事务保存所有提案和快照。
func (service *Service) CreateBatchItem(ctx context.Context, item BatchItem) error {
	var args JSON
	decoder := json.NewDecoder(bytes.NewReader(item.Arguments))
	decoder.UseNumber()
	if err := decoder.Decode(&args); err != nil {
		return err
	}
	var bindingHash, mcpArguments string
	if item.Target != nil {
		bindingHash, mcpArguments = item.Target.BindingHash, string(item.Arguments)
	}
	return service.repo.WithBatch(ctx).Create(&Request{OwnerID: item.OwnerID, ConversationID: &item.ConversationID,
		UserMessageID: &item.UserMessageID, ChatModelID: &item.ChatModelID, BatchID: &item.BatchID,
		BatchPosition: &item.Position, CallOrdinal: &item.Ordinal, ToolCallID: &item.CallID,
		ToolName: item.Tool, Summary: item.Summary, Arguments: args, Result: JSON{},
		MCPTarget: item.Target, MCPBindingHash: bindingHash, MCPArguments: mcpArguments,
		Status: StatusPending, ExpiresAt: item.ExpiresAt}).Error
}

func (r *Repository) WithBatch(ctx context.Context) *gorm.DB {
	return r.db.WithContext(ctx)
}

// BatchItems 按批内顺序返回所属账号、会话和批次的提案。
func (service *Service) BatchItems(ctx context.Context, owner, conversation, batch int64) ([]Request, error) {
	var items []Request
	err := service.repo.WithBatch(ctx).Where("owner_id = ? AND conversation_id = ? AND batch_id = ?", owner, conversation, batch).
		Order("batch_position ASC").Find(&items).Error
	return items, err
}

// SetBatchDecision 只在批次认领事务内写入决定；工具尚未执行。
func (service *Service) SetBatchDecision(ctx context.Context, owner, conversation, batch, item int64, decision string) error {
	return requireBatchRow(service.repo.WithBatch(ctx).Model(&Request{}).
		Where("owner_id = ? AND conversation_id = ? AND batch_id = ? AND id = ? AND status = 'pending' AND decision IS NULL", owner, conversation, batch, item).
		Updates(map[string]any{"decision": decision, "decided_at": time.Now().UTC()}))
}

// FinishBatchItem 只在已认领事务内记录本项的真实结果。
func (service *Service) FinishBatchItem(ctx context.Context, owner, conversation, batch, item int64, decision, status, outcome string) error {
	return requireBatchRow(service.repo.WithBatch(ctx).Model(&Request{}).
		Where("owner_id = ? AND conversation_id = ? AND batch_id = ? AND id = ? AND decision = ? AND status = 'pending'", owner, conversation, batch, item, decision).
		Updates(map[string]any{"status": status, "result": JSON{"outcome": outcome}}))
}

// CloseBatchItems 收口所有未执行的提案，不修改已提交的执行结果。
func (service *Service) CloseBatchItems(ctx context.Context, owner, conversation, batch int64, status string) error {
	return service.repo.WithBatch(ctx).Model(&Request{}).
		Where("owner_id = ? AND conversation_id = ? AND batch_id = ? AND status = 'pending'", owner, conversation, batch).
		Updates(map[string]any{"status": status, "result": JSON{"outcome": "not_executed"}}).Error
}

func requireBatchRow(update *gorm.DB) error {
	if update.Error != nil {
		return update.Error
	}
	if update.RowsAffected != 1 {
		return ErrNotFound
	}
	return nil
}
