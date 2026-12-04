# 长期记忆 Elasticsearch 召回：任务

Status: Implemented

依据：[需求](requirements.md) · [设计](design.md)。审核后按顺序一次实现一项；先补能复现差异的测试，通过本项验证才勾选。文件名是预定落点；实现中若须改变已审核方案，先修规格。

- [x] T-01：把 PG 权威复核移到 RRF 和条数截断之前，建立两路共用的过滤与输出逻辑。
  - 对应需求：`R-01`、`R-02`、`R-03`、`R-07`、`NFR-01`。
  - 改动文件：`backend/internal/memory/search.go`、`search_test.go`；回归 `backend/internal/agent`、`backend/internal/chat` 既有工具与恢复测试。
  - 验收：在 `backend/` 跑 `go test -race -count=1 ./internal/memory ./internal/agent ./internal/chat`。用固定候选证明头部失效不吞掉后排，混合版本只计有效路，关闭或校验失败不返回内容；PG 正常排序、默认条数、预算及审批恢复仍满足契约。必要的真 PG 用例显式配置 `MINDOS_TEST_DSN`。

- [x] T-02：建立独立 ES 读模型，把当前记忆版本及向量同步接入现有 Outbox 消费。
  - 对应需求：`R-04`、`R-07`、`NFR-01`、`NFR-02`。
  - 改动文件：`backend/internal/memory/{es_index,es_index_test}.go`（新），`{repository,service,vector_index,integration_test}.go`，`backend/cmd/server/main.go`；配置涉及 `backend/internal/config/{config,config_test}.go` 和 `backend/.env.example`。
  - 验收：跑 `go test -race -count=1 ./internal/memory ./internal/config ./cmd/server`；用真 PG 断言记忆与事件同事务、失败回滚、无变化不发；用独立 ES 索引验证先写文字、向量补齐、乱序/重投/并发/归档和同版本模型切换。证实原生模式不产生 ES 事件、ES 模式默认仍走 PG 召回。

- [x] T-03：接入 ES BM25、kNN、有界扩窗与独立切换，不用 PG 召回兜底。
  - 对应需求：`R-01`、`R-02`、`R-03`、`R-05`、`R-07`、`NFR-01`、`NFR-02`。
  - 改动文件：`backend/internal/memory/{es_search,es_search_test}.go`（新）、`{service,search,search_test}.go`、`backend/cmd/server/main.go`。
  - 验收：跑 `go test -race -count=1 ./internal/memory ./internal/agent ./internal/chat`；检查实际查询中 BM25 和 `knn.filter` 都含预过滤，拿到的只有 ID/版本。用 ES HTTP 测试替身验证超时、部分分片失败、单路成功、两路失败及取消；用真 ES + PG 验证错误版本/账号被拒绝、扩窗补位和关键门槛。对低相关查询不盲目扩窗，且 query embedding 最多调用一次。

- [x] T-04：实现回填/对账命令并验证缺口修复及独立开关。
  - 对应需求：`R-06`、`R-07`、`NFR-01`、`NFR-02`。
  - 改动文件：`backend/cmd/memory-index-reconcile/{main,main_test}.go`、`backend/internal/memory/{es_reconcile,es_reconcile_test}.go`（新）；同步 `README.md` 的命令与配置说明。
  - 验收：在隔离测试库和索引运行 dry-run/`--apply`，模拟空索引、漏投、重试耗尽、版本落后和归档；重复对账或与实时写入并行，断言不会倒退。实测先同步后切换，以及只关记忆开关即可回退且不影响知识库、会话冷层。

- [x] T-05：完成检索对照、端到端回归和文档收尾。
  - 对应需求：`R-01` 至 `R-07`，`NFR-01` 至 `NFR-03`。
  - 改动文件：`backend/internal/memory` 对照和 `backend/internal/chat` 集成夹具（仅合成或脱敏数据）；同步 `README.md`、`docs/architecture.md`、`docs/history.md`，验收后依仓库流程归档本规格。
  - 验收：对同一组查询记录 PG 与 ES 的有效命中和排名，报告 PG 提交到 BM25 可见的实测时差及环境；真环境验证聊天召回成功、归档不召回、故障降级及审批恢复。后端执行 `go build ./...`、`go vet ./...`、`go test -race -count=1 ./...`；真实依赖不可用的验证明确记为未跑，不提前勾选或标记 `Implemented`。
  - 验证记录：2026-12-04 完成本机 39 条回填及零差异复核；对照包含人工标注的六类查询，并使用真实向量服务、真实对话模型进行合成数据验收。覆盖 ES 失败不回退、归档不召回、审批恢复不重放失效结果。排名、误召回和时差见 [验收记录](evaluation.md)。
  - 真实依赖回归：`go build ./...`、`go vet ./...`、`go test -race -count=1 ./...` 均通过；PG、RabbitMQ、ES 指向本机，测试使用独立的库、队列和索引。
