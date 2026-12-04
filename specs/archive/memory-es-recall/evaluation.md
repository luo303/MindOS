# 长期记忆召回验收记录（2026-12-04）

## 检索对照

在独立 PostgreSQL 测试库和 Elasticsearch 8.15.3（`analysis-smartcn`）测试索引中写入 4 条人工标注的合成记忆。PG 和 ES 使用同一组 `BAAI/bge-m3` 查询向量；每次最多取 6 条。另用固定向量复验，不依赖外部模型。可复现用例见 [es_comparison_test.go](../../../backend/internal/memory/es_comparison_test.go)；配置 `MINDOS_TEST_DSN`、`MINDOS_TEST_ES_URL` 后执行 `go test -race -count=1 -v ./internal/memory -run '^TestMemoryESRecallComparison$'`。真实向量子用例另需 `MINDOS_TEST_MEMORY_EMBEDDING_BASE`、`MINDOS_TEST_MEMORY_EMBEDDING_KEY`、`MINDOS_TEST_MEMORY_EMBEDDING_MODEL`。

| 查询类型 | PG 目标排名 | ES 目标排名 | PG 多余结果 | ES 多余结果 |
| --- | ---: | ---: | ---: | ---: |
| 词面专名 | 1 | 1 | 0 | 0 |
| 改写 | 1 | 1 | 3 | 3 |
| 中英混合 | 1 | 1 | 2 | 3 |
| 泛问 | 1 | 1 | 2 | 2 |
| 自然无关问句 | 无目标 | 无目标 | 0 | 1 |
| 无共享词对照 | 无目标 | 无目标 | 0 | 0 |

两路在这组样本中均未漏掉标注目标，ES 在中英混合和自然无关问句上各多返回 1 条。固定向量也复现了自然无关问句的多余命中。样本规模不足以支持调整候选窗口、分词或相似度，不改排序参数，不把结果外推到生产。切换前另对 12 条本机已有记忆做只读词面抽查：以正文短片段检索，PG 前 6 命中 11 条、ES 前 6 命中 12 条，ES 首位 12 条；没有输出记忆正文或调用外部向量服务。

## 可见性和聊天

- 隔离环境中，一条合成记忆从 PG 保存返回，经手动触发 Outbox Relay、真实 RabbitMQ 投递到 ES，至 BM25 可搜实测 **664 ms**。包括 `refresh=wait_for`，不含周期轮询等待与积压，不是端到端时延承诺。见 [es_live_test.go](../../../backend/internal/memory/es_live_test.go)。
- [聊天集成](../../../backend/internal/chat/memory_es_integration_test.go) 使用真实 PG/ES、本地 HTTP 模型替身与原生 Agent：模型收到 `search_memory` 的命中；记忆在审批暂停期间归档后，恢复不重放旧结果，新的搜索也不返回它；注入 ES 失败后工具报告失败，不回退 PG。另用本机已配置的真实对话模型跑了独立合成会话，模型确实调用工具、取回 ES 命中并回复正确的验收编号。
- 本机历史回填 39 条，开启 `MEMORY_ES_RECALL_ENABLED=true` 后复核 `missing=behind=ahead=failed=0`。运行数据、开关和凭据不纳入提交。
