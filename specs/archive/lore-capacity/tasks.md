# Lore 上下文与调用上限实施任务

Status: Implemented

[需求](requirements.md) · [设计](design.md)

- [x] T-01 · 每次模型请求检查窗口，接通部署配置与模型窗口，验证旧累计预算被移除和输出配置兼容。R-01、R-02
- [x] T-02 · 提高 Agent 和审批容量，验证批量决定与审批恢复。R-03
- [x] T-03 · 对齐模型、MCP、HTTP 和浏览器时限，发送 SSE 心跳，验证慢调用、长工具结果与回执语义。R-04、R-05
- [x] T-04 · 验证前后端构建、测试、迁移和设置展示，记录部署方法。

## 验证记录

- `go build ./...`、`go vet ./...` 与 `MINDOS_TEST_DSN=... go test -race -count=1 ./...` 通过。集成测试使用独立临时 PostgreSQL 数据库。
- 前端 lint、128 项测试与生产构建通过。
- 未使用真实模型或 MCP 服务验证窗口声明和各服务端实际超时。`context_window` 默认为 128K，部署者可按实际模型规格覆盖。
