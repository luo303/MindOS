package agent

import (
	"context"
	"strings"
	"time"
)

// sqlInput 是 query_knowledge 的参数。
type sqlInput struct {
	SQL string `json:"sql"`
}

// sqlOutput 是给模型的查询结果。单元格统一转成字符串，避免 JSON 里混入
// time.Time / []byte 这类模型不认识的编码。
type sqlOutput struct {
	Columns   []string   `json:"columns"`
	Rows      [][]string `json:"rows"`
	RowCount  int        `json:"row_count"`
	Truncated bool       `json:"truncated"`
	LatencyMS int64      `json:"latency_ms"`
}

// auditLog 在本轮工具循环中顺序收集 SQL 审计。
type auditLog struct {
	items []SQLAudit
}

func (l *auditLog) add(item SQLAudit) {
	l.items = append(l.items, item)
}

func (l *auditLog) all() []SQLAudit {
	out := make([]SQLAudit, len(l.items))
	copy(out, l.items)
	return out
}

// sqlToolDescription 同时承担"说明"与"路由"：模型必须知道有哪些列、
// 哪些事不能做，否则它会写 SELECT *，然后被权限拒绝、反复重试。
const sqlToolDescription = `只读统计或筛选当前用户的文档元数据，不读正文或待办。允许单条 SELECT/WITH，显式指定列，不用 SELECT *。

可用表与列：
- documents: id, title, source_type, mime, collection, tags, status, chunk_count, size_bytes, embed_status, embed_model, embed_dimensions, embedded_chunks, embedded_at, created_at, updated_at, owner_id
- document_chunks: id, document_id, seq, heading, start_offset, end_offset, token_count, embed_model, embedded_at, created_at

collection 为分类；embed_status 为向量化状态（pending/running/done/failed/skipped）。文档总数用 COUNT(*)，不用 row_count。上限 200 行、3 秒；truncated=true 表示结果不完整。`

// queryKnowledge 使用宿主绑定的租户 ID 查询元数据并记录审计。
func queryKnowledge(ctx context.Context, in sqlInput, runner SQLRunner, tenantID int64, audits *auditLog) (sqlOutput, error) {
	query := strings.TrimSpace(in.SQL)
	start := time.Now()

	result, err := runner.Run(ctx, tenantID, query)
	audit := SQLAudit{
		Kind:      "sql",
		Digest:    sqlDigest(query),
		LatencyMS: time.Since(start).Milliseconds(),
	}
	if err != nil {
		audit.Error = truncateRunes(err.Error(), 200)
		audits.add(audit)
		return sqlOutput{}, err
	}

	audit.RowCount = len(result.Rows)
	audit.Truncated = result.Truncated
	audits.add(audit)

	return sqlOutput{
		Columns:   result.Columns,
		Rows:      result.Rows,
		RowCount:  len(result.Rows),
		Truncated: result.Truncated,
		LatencyMS: result.Latency.Milliseconds(),
	}, nil
}

// 编译期确认执行器满足工具依赖。
var _ SQLRunner = (*SQLExecutor)(nil)
