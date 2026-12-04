# RabbitMQ 自动恢复：任务

Status: Implemented

依据：[需求](requirements.md) · [设计](design.md)。

- [x] T-01：连接管理器、限时拨号和重连测试。
  - 需求：`R-01`、`R-02`、`R-03`、`NFR-01`。文件：`backend/internal/platform/rabbit*.go`。
  - 验收：模拟首次连接失败、运行中连接/发布通道关闭、确认超时、迟到结果和取消；使用真实 Broker 测自动恢复（环境就绪时）。
- [x] T-02：服务装配、Outbox 边界回归和文档。
  - 需求：`R-01`、`R-02`、`R-03`、`NFR-01`。文件：`backend/cmd/server/main*.go`、`README.md`、`docs/{architecture,history}.md`。
  - 验收：确认同一消息 ID 恢复投递、连接不可用不扣次数；运行 `go build ./...`、`go vet ./...`、`go test -race -count=1 ./...`。

## 验证记录

- 2026-12-04：用真实 RabbitMQ 的隔离队列断开客户端连接，验证自动重连、发布确认和恢复消费；可控测试覆盖首次拨号失败、握手取消、发布超时/取消和断线时已开始的业务处理可继续落库。未重启共享 Broker。
- `go build ./...`、`go vet ./...`、`go test -race -count=1 ./...` 通过；使用隔离 PostgreSQL 测试库和 RabbitMQ 测试队列，未执行应用库迁移。未设置独立 ES 或 MinIO 测试环境。
