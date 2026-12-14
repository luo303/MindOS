package chat

import (
	"regexp"
	"sort"
	"strconv"

	"github.com/luo303/mindos/backend/internal/agent"
)

// Emitter 将问答进度交给 SSE handler。正文和工具进度发送失败会中止执行。
type Emitter interface {
	Retrieval(items []RetrievalItem) error
	AgentStatus(progress agent.ToolProgress) error
	Delta(text string) error
	Verdict(status, reason string) error
	Citation(items []CitationItem) error
	Done(payload DonePayload) error
	Error(code, message string, retryable bool) error
}

func startSSE(emit Emitter) error {
	if starter, ok := emit.(interface{ Start() error }); ok {
		return starter.Start()
	}
	return nil
}

func emitRunError(emit Emitter, code, message, detail string, retryable bool) {
	if detailed, ok := emit.(interface {
		ErrorDetail(code, message, detail string, retryable bool) error
	}); ok {
		_ = detailed.ErrorDetail(code, message, detail, retryable)
		return
	}
	_ = emit.Error(code, message, retryable)
}

// RetrievalItem 是"本次依据"面板里的一条。
type RetrievalItem struct {
	N          int     `json:"n"`
	DocumentID int64   `json:"document_id"`
	ChunkID    int64   `json:"chunk_id"`
	Title      string  `json:"title"`
	Seq        int     `json:"seq"`
	Similarity float64 `json:"similarity"`
	RRFScore   float64 `json:"rrf_score"`
	Snippet    string  `json:"snippet"`
}

// CitationItem 是答案真正引用到的一条，带跳回原文所需的一切。
type CitationItem struct {
	N           int     `json:"n"`
	DocumentID  int64   `json:"document_id"`
	ChunkID     int64   `json:"chunk_id"`
	Title       string  `json:"title"`
	Seq         int     `json:"seq"`
	StartOffset int     `json:"start_offset"`
	EndOffset   int     `json:"end_offset"`
	Similarity  float64 `json:"similarity"`
}

// DonePayload 是收尾事件的内容。
type DonePayload struct {
	RunID            int64 `json:"run_id"`
	ChatModelID      int64 `json:"chat_model_id"`
	PromptTokens     int64 `json:"prompt_tokens"`
	CompletionTokens int64 `json:"completion_tokens"`
	LatencyMS        int64 `json:"latency_ms"`
	// 会话模式才有；一次性 /ask 时为零值，前端按 omitempty 忽略。
	ConversationID     int64 `json:"conversation_id,omitempty"`
	UserMessageID      int64 `json:"user_message_id,omitempty"`
	AssistantMessageID int64 `json:"assistant_message_id,omitempty"`
	// AwaitingApproval 为 true 时本轮停在 checkpoint，等待审批。
	AwaitingApproval bool  `json:"awaiting_approval,omitempty"`
	ApprovalBatchID  int64 `json:"approval_batch_id,omitempty"`
	// Trace 是本轮思考过程快照；没有过程项时省略（如普通直答或旧路径）。
	Trace *TracePayload `json:"trace,omitempty"`
}

// TracePayload 是思考时间线的最终快照；推理增量经 agent_status.thinking_delta 发送，整段落经 thinking 发送。
type TracePayload struct {
	Rounds    int               `json:"rounds"`
	ToolCalls int               `json:"tool_calls"`
	ElapsedMS int64             `json:"elapsed_ms"`
	Items     []agent.TraceItem `json:"items"`
}

const snippetRunes = 120

// 引用限 1～3 位数字，避免把较长的代码下标识别为引用。
var citationPattern = regexp.MustCompile(`\[(\d{1,3})\]`)

// citationsFromAnswer 输出本轮已登记的引用，正文中的其他编号保留为普通文本。
func citationsFromAnswer(answer string, registry *agent.Registry) []CitationItem {
	refs := parseCitations(answer)
	out := make([]CitationItem, 0, len(refs))
	for _, n := range refs {
		hit, ok := registry.Get(n)
		if !ok {
			continue
		}
		out = append(out, CitationItem{
			N:           n,
			DocumentID:  hit.DocumentID,
			ChunkID:     hit.ChunkID,
			Title:       hit.Title,
			Seq:         hit.Seq,
			StartOffset: hit.StartOffset,
			EndOffset:   hit.EndOffset,
			Similarity:  hit.Similarity,
		})
	}
	return out
}

// parseCitations 提取正文里出现过的编号，去重并按数字升序。
func parseCitations(answer string) []int {
	matches := citationPattern.FindAllStringSubmatch(answer, -1)
	seen := make(map[int]struct{}, len(matches))
	out := make([]int, 0, len(matches))
	for _, m := range matches {
		n, err := strconv.Atoi(m[1])
		if err != nil || n <= 0 {
			continue
		}
		if _, ok := seen[n]; ok {
			continue
		}
		seen[n] = struct{}{}
		out = append(out, n)
	}
	sort.Ints(out)
	return out
}

// retrievedPayload 保留片段的旧记录形状，追加仅含审计元数据的 SQL 条目。
func retrievedPayload(items []agent.Numbered, audits []agent.SQLAudit) []any {
	out := make([]any, 0, len(items)+len(audits))
	for _, item := range retrievalPayload(items) {
		out = append(out, item)
	}
	for _, audit := range audits {
		out = append(out, audit)
	}
	return out
}

func retrievalPayload(items []agent.Numbered) []RetrievalItem {
	out := make([]RetrievalItem, 0, len(items))
	for _, hit := range items {
		out = append(out, RetrievalItem{
			N:          hit.N,
			DocumentID: hit.DocumentID,
			ChunkID:    hit.ChunkID,
			Title:      hit.Title,
			Seq:        hit.Seq,
			Similarity: hit.Similarity,
			RRFScore:   hit.RRFScore,
			Snippet:    truncateRunes(hit.Content, snippetRunes),
		})
	}
	return out
}
