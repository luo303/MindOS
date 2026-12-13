package chat

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"go.uber.org/zap"

	"github.com/luo303/mindos/backend/internal/agent"
	"github.com/luo303/mindos/backend/internal/chatmodel"
)

const (
	maxQuestionRunes = 4000
	historyLimit     = 16
	refusalAnswer    = "根据现有知识库无法回答该问题。可以换个问法，或者先把相关资料导入知识库。"
)

var (
	// ErrEmptyQuestion 表示问题为空。
	ErrEmptyQuestion = errors.New("question is empty")
	// ErrQuestionTooLong 表示问题超过 maxQuestionRunes。
	ErrQuestionTooLong     = errors.New("question is too long")
	ErrExternalUnavailable = errors.New("external tools unavailable")
)

// AskInput 是一次问答的输入。
type AskInput struct {
	Question         string
	ChatModelID      *int64
	MCPConnectionIDs []int64
	UseEnabledMCP    bool
}

// Ask 跑一次单轮问答：不读历史，也不写 messages。
func (s *Service) Ask(ctx context.Context, ownerID int64, in AskInput, emit Emitter) error {
	question, err := validateQuestion(in.Question)
	if err != nil {
		return err
	}
	resolved, err := s.models.Resolve(ctx, ownerID, in.ChatModelID)
	if err != nil {
		return err
	}
	return s.execute(ctx, ownerID, question, resolved, nil, nil, 0, false, nil, emit)
}

// AskInConversation 在指定会话里跑一轮：先落 user 消息，再带最近 historyLimit 条历史。
func (s *Service) AskInConversation(ctx context.Context, ownerID, conversationID int64, in AskInput, emit Emitter) error {
	question, err := validateQuestion(in.Question)
	if err != nil {
		return err
	}
	if s.convs == nil {
		return ErrConversationNotFound
	}
	// 先确认会话属于当前用户：不存在/越权都返回同一个 404。
	if _, err := s.convs.Get(ctx, ownerID, conversationID); err != nil {
		return err
	}
	var tools []agent.ExternalTool
	switch {
	case in.UseEnabledMCP && s.external != nil:
		tools, err = s.external.Load(ctx, ownerID, nil)
	case len(in.MCPConnectionIDs) != 0:
		if s.external == nil {
			return ErrExternalUnavailable
		}
		tools, err = s.external.Load(ctx, ownerID, in.MCPConnectionIDs)
	}
	if err != nil {
		return err
	}
	resolved, err := s.models.Resolve(ctx, ownerID, in.ChatModelID)
	if err != nil {
		return err
	}

	var extractModelID int64
	usePreferences := s.memoryEnabled(ctx, ownerID, conversationID)
	if usePreferences {
		extractModelID = resolved.ID
	}
	userMsg, err := s.batches.prepareAsk(ctx, ownerID, conversationID, question, extractModelID)
	if err != nil {
		return err
	}

	// 热层保留最近 historyLimit 条；冷层只看比热层更早的 seq。
	hotStart := max(userMsg.Seq-historyLimit, 1)
	history := make([]agent.HistoryMessage, 0, historyLimit+1)
	if msgs, err := s.convs.MessagesBefore(ctx, ownerID, conversationID, userMsg.Seq, historyLimit); err != nil {
		// 历史读失败不该让这一轮直接失败：至少还能回答当前问题。
		s.log.Warn("load conversation history failed", zap.Int64("conversation_id", conversationID), zap.Error(err))
	} else {
		for _, msg := range msgs {
			history = append(history, agent.HistoryMessage{Role: msg.Role, Content: msg.Content})
		}
	}
	if block := s.memory.Context(ctx, ownerID, conversationID, hotStart, question); block != "" {
		history = append([]agent.HistoryMessage{{Role: "system", Content: block}}, history...)
	}
	if usePreferences {
		memoryGuidance := "长期记忆由独立后台流程处理。不要在聊天中声称已经保存，也不要保证会出现建议。"
		if defaults, prefErr := s.preferences.Context(ctx, ownerID); prefErr != nil {
			s.log.Warn("load long-term preferences failed", zap.Error(prefErr))
		} else if defaults != "" {
			memoryGuidance += "\n" + defaults
		}
		history = append([]agent.HistoryMessage{{Role: "system", Content: memoryGuidance, MemoryDefaults: true}}, history...)
	}

	return s.execute(ctx, ownerID, question, resolved, history, &conversationID, userMsg.ID, usePreferences, tools, emit)
}

func validateQuestion(raw string) (string, error) {
	question := strings.TrimSpace(raw)
	if question == "" {
		return "", ErrEmptyQuestion
	}
	if utf8.RuneCountInString(question) > maxQuestionRunes {
		return "", ErrQuestionTooLong
	}
	return question, nil
}

// execute 是两种入口共用的执行体。
//
// 单轮传 conversationID=nil；多轮传会话 id 与已落库的 user 消息 id，
// 成功后会把 assistant 消息也写进 messages。
func (s *Service) execute(
	ctx context.Context, ownerID int64, question string, resolved *chatmodel.Resolved,
	history []agent.HistoryMessage, conversationID *int64, userMessageID int64, memoryEnabled bool, tools []agent.ExternalTool, emit Emitter,
) error {
	start := time.Now()

	// 写工具使用宿主绑定的会话、账号和模型。
	meta := agent.RunMeta{OwnerID: ownerID, CheckpointID: uuid.NewString(), UserMessageID: userMessageID, ChatModelID: resolved.ID, MemoryEnabled: memoryEnabled, ExternalTools: tools}
	if conversationID != nil {
		meta.ConversationID = *conversationID
	}
	// 单次外部调用设超时，整轮随请求取消。
	runCtx := agent.WithProgress(ctx, emit.AgentStatus)

	registry := agent.NewRegistry()

	onHits := func(hits []agent.Numbered) {
		if err := emit.Retrieval(retrievalPayload(hits)); err != nil {
			// 客户端可能已经断开；真正的停止由 onDelta 返回错误负责。
			s.log.Warn("emit retrieval failed", zap.Error(err))
		}
	}
	msgs := append(append(make([]agent.HistoryMessage, 0, len(history)+1), history...), agent.HistoryMessage{Role: RoleUser, Content: question})
	var answer strings.Builder
	onDelta := func(delta string) error {
		answer.WriteString(delta)
		return emit.Delta(delta)
	}
	runner := s.builder.Build(resolved, meta, registry, question, onHits)
	runErr := startSSE(emit)
	var state *agent.State
	var result *agent.Result
	if runErr == nil {
		state, result, runErr = runner.Run(runCtx, msgs, s.batches.journal(meta, nil), onDelta)
	}
	if runErr == nil && result == nil {
		persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		done, err := s.batches.pause(persistCtx, meta, nil, state)
		if err == nil {
			return emit.Done(done)
		}
		runErr = err
	}
	if runErr != nil {
		return s.finishFailed(ctx, ownerID, emit, start, question, resolved, answer.String(), state, runErr, conversationID, userMessageID)
	}
	citations := citationsFromAnswer(result.Answer, registry)
	finalAnswer := result.Answer
	if strings.TrimSpace(finalAnswer) == "" {
		finalAnswer = refusalAnswer
	}

	_ = emit.Verdict(VerdictAnswered, "")
	if len(citations) > 0 {
		_ = emit.Citation(citations)
	}

	persistCtx, persistCancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer persistCancel()

	// 多轮：把 assistant 消息也写进会话。写失败只记日志，不把已经生成的回答报成失败。
	var assistantMessageID int64
	if conversationID != nil {
		saved, saveErr := s.convs.appendMessage(
			persistCtx, ownerID, *conversationID, RoleAssistant, finalAnswer, marshalJSON(citations), traceJSON(state), nil, nil, 0,
			turnCompletion{userMessageID: userMessageID, eligible: true})
		if saveErr != nil {
			s.log.Warn("save assistant message failed",
				zap.Int64("conversation_id", *conversationID), zap.Error(saveErr))
		} else {
			assistantMessageID = saved.ID
			if err := s.convs.MaybeEnqueueSummary(persistCtx, ownerID, *conversationID); err != nil {
				s.log.Warn("enqueue summary failed", zap.Int64("conversation_id", *conversationID), zap.Error(err))
			}
		}
	}

	run := &Run{
		OwnerID:          ownerID,
		ConversationID:   conversationID,
		Question:         question,
		Answer:           finalAnswer,
		RawAnswer:        new(result.Answer),
		Verdict:          VerdictAnswered,
		Citations:        marshalJSON(citations),
		Retrieved:        marshalJSON(retrievedPayload(registry.All(), result.SQLAudits)),
		ChatModelID:      new(resolved.ID),
		Model:            new(resolved.Model),
		PromptTokens:     result.PromptTokens,
		CompletionTokens: result.CompletionTokens,
		LatencyMS:        int(time.Since(start).Milliseconds()),
	}
	runID := s.saveRun(persistCtx, run)

	done := DonePayload{
		RunID:              runID,
		ChatModelID:        resolved.ID,
		PromptTokens:       result.PromptTokens,
		CompletionTokens:   result.CompletionTokens,
		LatencyMS:          int64(run.LatencyMS),
		UserMessageID:      userMessageID,
		AssistantMessageID: assistantMessageID,
		Trace:              traceFromState(state),
	}
	if conversationID != nil {
		done.ConversationID = *conversationID
	}
	_ = emit.Done(done)

	if err := s.models.Touch(persistCtx, ownerID, resolved.ID); err != nil {
		s.log.Warn("touch chat model failed", zap.Int64("chat_model_id", resolved.ID), zap.Error(err))
	}
	return nil
}
