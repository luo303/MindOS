# Outbox 与知识库 ES 可靠同步：任务

Status: Implemented

依据：[需求](requirements.md) · [设计](design.md)。审核通过后按顺序执行，每项先覆盖失败测试，通过后再勾选。

- [x] T-01：让 RabbitMQ 发布返回已确认的结果。
  - 对应需求：`R-01`、`R-02`、`NFR-01`、`NFR-02`。
  - 改动文件：`backend/internal/platform/rabbit.go`、`backend/internal/platform/rabbit_test.go`；真实 Broker 用例放 `backend/internal/platform/rabbit_integration_test.go`。
  - 验收：在 `backend/` 运行 `go test -race -count=1 ./internal/platform`；覆盖 ACK、NACK、强制投递退回后仍收到 ACK、超时、迟到结果、通道关闭和取消。用 `MINDOS_TEST_RABBIT_URL` 在授权测试 Broker 上测试正常发送和临时队列被删除的情况，不操作应用队列。
- [x] T-02：保护确认结果写回，不覆盖更新的业务重试。
  - 对应需求：`R-01`、`R-02`、`R-03`、`NFR-01`、`NFR-02`。
  - 改动文件：`backend/internal/outbox/relay.go`、`backend/internal/outbox/repository.go`、`backend/internal/outbox/relay_test.go`、`backend/internal/outbox/repository_integration_test.go`。
  - 验收：运行 `go test -race -count=1 ./internal/outbox ./internal/dispatch`；用 `MINDOS_TEST_DSN` 在临时测试库复现先重排后确认，确认旧的成功、重排、放弃均不覆盖新状态；确认普通发布失败仍走既有退避和次数上限。
- [x] T-03：明确消费确认，PG 未记录时 NACK 重新入队。
  - 对应需求：`R-05`、`NFR-02`。
  - 改动文件：`backend/internal/dispatch/{consumer,store,consumer_test}.go`、`backend/internal/platform/rabbit.go`、`backend/internal/outbox/repository.go`、`backend/cmd/server/{main,document_worker,document_worker_test}.go`、`backend/migrations/0032_consumption_failure.{up,down}.sql`。
  - 验收：`go test -race -count=1 ./internal/dispatch ./internal/platform ./internal/outbox`，分别验证持久成功、持久重试、终止和 PG 失败。
- [x] T-04：持久化知识库投影状态，补扫、重放和版本保护。
  - 对应需求：`R-06`、`R-07`。
  - 改动文件：`backend/migrations/0033_document_search_sync.{up,down}.sql`、`backend/internal/migrate/integration_test.go`、`backend/internal/knowledge/{repository,indexer,indexer_integration_test,es_index,es_search,projection,projection_test}.go`、`backend/cmd/{server,knowledge-index-reconcile}/main.go`。
  - 验收：`go test -race -count=1 ./internal/knowledge`；隔离环境验证迁移回填、更新与删除、丢失通知、部分写入、乱序重放。
- [x] T-05：验证共享链路并同步运维说明。
  - 对应需求：`R-01`、`R-02`、`R-04`、`R-05`、`R-06`、`R-07`。
  - 改动文件：`README.md`、`docs/architecture.md`、`docs/history.md`。回归覆盖既有 `backend/internal/memory/es_live_test.go` 的真实投递链路。
  - 验收：运行 `go build ./...`、`go vet ./...`、`go test -race -count=1 ./...`；在隔离基础设施验证确认后可消费和未确认不标 `sent`。文档明确发布确认不是 ES 或其他业务的执行结果，不对应用库迁移或重放历史消息。

本机验收（2026-12-02）：`go build ./...`、`go vet ./...`、`go test -race -count=1 ./...` 通过。真实 PostgreSQL、RabbitMQ、Elasticsearch 验收使用隔离的测试库、队列和索引，覆盖确认后消费、不可路由不标 `sent`、NACK 重投、历史分块回填、部分写入补跑、索引重建和删除后旧版本重放。未迁移应用库、未切换线上索引，也未做部署环境的断网或吞吐演练。
