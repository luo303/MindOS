# RabbitMQ 自动恢复：设计

Status: Implemented

需求见 [requirements.md](requirements.md)。

## 方案与取舍

- 保留 `amqp091-go` 的 AMQP 收发，应用统一管理连接生命周期。仅打开 SDK 连接恢复不能接管首次拨号失败，也不能替代 Outbox 对发布结果未知的处理。
- 每次连接使用一个独立实例，记录该实例失效的信号。迟到的旧实例错误不会关闭新实例。正常消费失败只重新建立该 worker 的订阅。

## 接口与数据模型

- `platform.RabbitManager.Run(ctx, workers, handler)` 独占拨号循环；`PublishEnvelope` 使用当前实例，未就绪或结果未知返回 `ErrQueueClosed`，由 `cmd/server` 适配为 `outbox.ErrQueueUnavailable`。
- `platform.OpenRabbit` 保留给需要单次连接的调用方。Outbox、消息 ID、消费回执、重试计数及其事务边界不变，无迁移。

## 运行与异常流程

1. 后端后台拨号，单次建连和队列初始化最多等待 10 秒；失败按 1 秒起、封顶 15 秒退避。建连后声明队列、开启发布确认，再对发布端开放并恢复消费订阅。
2. 连接或发布通道关闭、发送 I/O 失败，或发布调用超时/取消时，撤下当前实例并关闭旧网络连接，解除阻塞收发。停止旧订阅接新消息，但只在服务停机时取消已在执行的业务处理；旧 worker 收尾后重新拨号。正常 Broker NACK 和不可路由仍走原 Outbox 重试；暂停期间不记 `sent`。
3. 结果未知的消息可能已送达，恢复后按当前规则再次发同一 ID，不承诺恰好一次。进程关停取消重连和消费，不更改现有业务恢复语义。

## 影响与边界

仅影响平台 RabbitMQ 适配和服务装配。README、架构及开发记录更新。验证用隔离队列和可控连接，不操作部署数据或重启共享服务。
