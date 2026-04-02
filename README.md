# Reliable HTTP Notification Service

可靠的外部 HTTP 通知投递服务，为企业内部业务系统提供统一的外部 API 通知能力。

---

## 一、对问题的理解

### 1.1 系统本质抽象

从最本质来看，本系统是一个**接收器 + 发送器**的组合：

```
业务系统 → [接收器] → [持久化] → [发送器] → 外部供应商 API
```

**核心诉求**：可靠投递 —— 确保通知请求能够被稳定、可靠地送达外部供应商，不丢失、可追溯。

围绕这个核心诉求，需要从五个层面逐层剖析问题：

---

### 1.2 第一层：接收器面临的问题

接收器负责接收业务系统的通知请求，需要解决以下问题：

| 问题 | 描述 | 解决方案 | 涉及代码 |
|------|------|----------|----------|
| **重复提交** | 业务系统可能因网络超时等原因重复提交相同请求 | 基于 `(bizKey, vendorCode, eventType)` 唯一索引实现幂等，重复请求返回相同任务 ID | `internal/service/intake/service.go` 第 63-88 行 |
| **参数合法性** | 请求可能缺少必要参数或格式错误 | 严格校验 vendorCode、eventType、bizKey、payload 等必填字段及长度限制 | `internal/service/intake/service.go` 第 119-157 行 |
| **供应商合法性** | 请求的 vendorCode 可能未配置或不存在 | 通过供应商注册表校验 vendorCode 是否被支持 | `internal/service/intake/service.go` 第 132-134 行 |
| **请求多样性** | 不同业务系统的 payload 格式各异 | 使用 `map[string]any` 灵活存储，不解释内容，只透传 | `internal/domain/notification.go` |
| **并发压力** | 大量业务系统同时提交请求 | 快速入队，异步处理，Intake 层只做验证和持久化 | `internal/service/intake/service.go` 第 90-102 行 |

---

### 1.3 第二层：发送器面临的问题

发送器负责将通知投递到外部供应商 API，需要解决以下问题：

| 问题 | 描述 | 解决方案 | 涉及代码 |
|------|------|----------|----------|
| **网络不稳定** | HTTP 调用可能超时、连接失败 | 自动重试，6 档指数退避：1m, 5m, 15m, 1h, 6h, 24h | `internal/queue/helpers.go` 第 18-33 行 |
| **供应商差异** | 不同供应商的 API 格式、认证方式不同 | 适配器模式屏蔽差异，统一内部接口 | `internal/adapter/` 目录 |
| **供应商限流** | 供应商可能有 QPS 或并发限制 | 每供应商独立的信号量并发控制 | `internal/worker/limiter.go` |
| **供应商长期不可用** | 供应商可能长时间故障或下线 | 超过 6 次重试后进入死信队列，等待人工介入 | `internal/worker/executor.go` |
| **错误分类** | 不是所有错误都值得重试 | 区分 retryable(5xx/网络错误) 和 non-retryable(4xx) | `internal/worker/executor.go` |

---

### 1.4 第三层：系统级问题

系统作为一个整体，需要解决以下问题：

| 问题 | 描述 | 解决方案 | 涉及代码 |
|------|------|----------|----------|
| **消息丢失** | 服务崩溃可能导致内存中消息丢失 | 持久化存储（PostgreSQL）+ 数据库状态机 | `internal/repository/sql/repository.go` |
| **重复消费** | 数据库轮询可能重复获取任务 | Worker 总是 Ack，由 Executor 负责状态机转换，避免重复处理 | `internal/worker/worker.go` 第 108-124 行 |
| **状态不一致** | DB 写入成功但入队失败，或 Worker 崩溃 | StuckTaskScanner 定期扫描超时任务并恢复 | `internal/scanner/stuck_task_scanner.go` |
| **可观测性** | 需要监控投递状态和系统健康 | Prometheus 指标 + Grafana 面板 + 健康检查接口 | `internal/observability/metrics` |

---

### 1.5 第四层：系统边界

基于以上问题分析，明确界定本系统的边界：

**本系统解决的问题**：

| 问题 | 解决方式 |
|------|---------|
| 业务系统需要等待外部 API 响应 | 异步投递，立即返回 |
| 外部 API 超时或失败 | 自动重试，最多 6 次 |
| 供应商长期不可用 | 死信队列，人工介入 |
| 服务崩溃导致消息丢失 | 持久化存储 + 兜底扫描 |
| 不同供应商格式差异 | 适配器模式屏蔽差异 |
| 供应商并发限制 | 每供应商独立的限流控制 |

**本系统不解决的问题**：

| 问题 | 不解决的原因 |
|------|-------------|
| 外部 API 的业务语义校验 | 只负责投递，不解释 payload 内容 |
| 分布式事务一致性 | 业务系统不需要外部 API 的返回值 |
| 通知的精确一次投递 | 选择 at-least-once 而非 exactly-once，简化实现 |
| 供应商认证管理 | 假设业务系统已处理好认证信息 |
| 通知模板管理 | payload 由业务系统决定，本系统只透传 |
| **API 访问鉴权** | MVP 阶段假设调用方为可信内部系统，未实现（生产环境需添加 API Key 或 JWT 中间件） |

---

### 1.6 第五层：投递语义选择

**选择：At-least-once（至少一次）**

| 语义 | 优点 | 缺点 | 选择 |
|------|------|------|------|
| At-most-once | 简单，无重复 | 可能丢失消息 | ❌ |
| Exactly-once | 精确一次 | 实现复杂，需要外部系统配合 | ❌ |
| At-least-once | 实现简单，不丢失 | 可能重复，需外部系统幂等 | ✅ |

**决策依据**：
- 业务需求明确说明"不需要关心外部 API 的返回值，只需确保通知请求能够被稳定、可靠地送达"
- Exactly-once 需要外部供应商配合实现幂等接口，成本高
- At-least-once 实现简单，且外部系统通常本身需要支持幂等（业务层面）

---

### 1.7 外部系统失败处理策略

| 失败类型 | 处理策略 |
|----------|---------|
| HTTP 4xx（客户端错误） | 不可重试，标记为 FAILED |
| HTTP 5xx（服务端错误） | 可重试，进入重试队列 |
| 网络超时/连接错误 | 可重试，进入重试队列 |
| 供应商限流（429） | 可重试，进入重试队列 |
| 超过最大重试次数 | 进入死信队列，等待人工处理 |

---

## 二、整体架构与核心设计

### 2.1 架构概览

```
┌─────────────────┐     ┌─────────────────┐     ┌─────────────────┐
│  Business System│────▶│   Intake API    │────▶│  Persistence    │
│                 │     │                 │     │  (PostgreSQL)   │
└─────────────────┘     └─────────────────┘     └─────────────────┘
                                │
                                │ (状态轮询)
                                ▼
                        ┌─────────────────┐
                        │     Worker      │
                        │  (数据库轮询)    │
                        └─────────────────┘
                                │
                                ▼
                        ┌─────────────────┐
                        │  Vendor API     │
                        │  (External)     │
                        └─────────────────┘
                                │
                                ▼
                        ┌─────────────────┐
                        │ Stuck Scanner   │
                        │ (兜底恢复)       │
                        └─────────────────┘
```

### 2.2 核心模块

| 模块 | 文件位置 | 职责 |
|------|---------|------|
| Intake Service | `internal/service/intake/service.go` | 接收请求、幂等检查、参数验证、标记为 QUEUED 状态 |
| Worker | `internal/worker/worker.go` | 并发轮询数据库 QUEUED 状态任务、执行投递、Vendor 限流 |
| Executor | `internal/worker/executor.go` | 状态机转换、重试/死信决策 |
| Adapter | `internal/adapter/` | 供应商协议适配，屏蔽外部 API 差异 |
| Repository | `internal/repository/sql/repository.go` | 数据持久化，支持内存/PostgreSQL 切换 |
| Queue | `internal/queue/` | 简化队列抽象，支持内存模式（生产环境使用数据库轮询） |
| StuckTaskScanner | `internal/scanner/stuck_task_scanner.go` | 扫描卡住的任务并恢复 |

### 2.3 状态机设计

**7 个状态定义**：

```
ACCEPTED → QUEUED → PROCESSING → SUCCESS
                          │
                          ├──→ RETRY_WAIT ────→ (达到 ReadyAt 后) ────→ QUEUED
                          ├──→ FAILED (非重试错误)
                          └──→ DEAD (超过最大重试次数)
```

| 状态 | 含义 | 触发条件 |
|------|------|---------|
| ACCEPTED | 已接收，等待入队 | Intake 服务创建任务 |
| QUEUED | 已入队，等待消费 | Worker 轮询时可获取 |
| PROCESSING | 正在处理 | Worker 出队并开始投递 |
| RETRY_WAIT | 等待重试 | 投递失败，设置 next_retry_at 时间 |
| SUCCESS | 投递成功 | 收到供应商 2xx 响应 |
| FAILED | 投递失败 | 不可重试的错误 |
| DEAD | 死信 | 超过最大重试次数 |

**涉及代码**：
- 状态定义：`internal/domain/notification.go` 第 5-15 行
- 状态转换实现：`internal/repository/sql/repository.go` 第 223-311 行
- 数据库轮询实现：`internal/repository/sql/repository.go` DequeueNextQueuedTask/DequeueNextRetryTask

### 2.4 重试策略

**6 档指数退避**：

| 重试次数 | 延迟时间 | 适用场景 |
|----------|---------|---------|
| 1 | 1 分钟 | 临时网络抖动 |
| 2 | 5 分钟 | 供应商短时不可用 |
| 3 | 15 分钟 | 供应商维护中 |
| 4 | 1 小时 | 较长时间故障 |
| 5 | 6 小时 | 长时间故障 |
| 6 | 24 小时 | 最终尝试 |

**设计考虑**：
- 覆盖短期、中期、长期故障场景
- 给供应商足够恢复时间
- 避免过于频繁的重试造成压力

**涉及代码**：
- 桶选择逻辑：`internal/queue/helpers.go` 第 18-33 行
- 延迟计算：`internal/queue/contracts.go` 第 60-78 行

### 2.5 兜底恢复机制

**问题**：数据库写入成功但入队失败，或 Worker 处理中崩溃，任务会卡住。

**解决方案**：StuckTaskScanner 定期扫描超时任务并恢复。

| 扫描状态 | 超时阈值 | 恢复操作 |
|----------|---------|---------|
| ACCEPTED | 5 分钟 | 重新入队，递增重试计数 |
| PROCESSING | 5 分钟 | 重新入队，递增重试计数 |

**涉及代码**：
- Scanner 实现：`internal/scanner/stuck_task_scanner.go`

---

## 三、关键工程决策与取舍说明

### 3.1 存储选型：PostgreSQL vs 其他

**选择：PostgreSQL**

| 方案 | 优势 | 劣势 | 结论 |
|------|------|------|------|
| PostgreSQL | ACID 事务、JSONB 支持、复杂查询 | 运维成本中等 | ✅ 最适合 |
| MySQL | 广泛使用、运维成熟 | JSON 支持较弱 | ❌ 次选 |
| MongoDB | 灵活 schema | 事务支持较重量 | ❌ 不适合强一致性 |
| Redis | 高性能 | 持久化异步、不支持复杂查询 | ❌ 不适合主存储 |

**决策依据**：
- 状态机需要强一致性 → PostgreSQL 完整 ACID 支持
- 幂等性需要唯一约束 → PostgreSQL 唯一索引成熟
- 动态 payload 存储 → PostgreSQL JSONB 类型

**替代方案**：
- 开发/测试环境：内存存储（零依赖）
- 生产环境：PostgreSQL

**涉及代码**：
- 存储配置：`internal/config/config.go` 第 35-38 行、第 59-62 行

### 3.2 队列选型：数据库队列

**选择：基于数据库状态轮的队列实现**

| 方案 | 优势 | 劣势 | 使用场景 |
|------|------|------|---------|
| 内存队列 | 零依赖、开箱即用、性能高 | 服务重启消息丢失、无法多实例共享 | 开发/测试 |
| RabbitMQ | 消息持久化、高可用、支持 Ack/Nack | 需要额外部署、运维复杂 | 已移除 |
| Kafka | 高吞吐、持久化、支持多消费者 | 运维复杂、不支持延迟队列、需要 ZooKeeper | ❌ 过度设计 |
| Temporal | 工作流编排、内置重试、状态管理 | 额外依赖、学习曲线、资源消耗大 | ❌ 过度设计 |
| 数据库队列 | 零额外依赖、利用 DB 事务保证、支持多实例共享 | 轮询有延迟、DB 压力较大 | ✅ 生产环境 |

**为什么不使用 Kafka：**

| 考虑因素 | Kafka | 数据库队列 | 决策 |
|---------|-------|-----------|------|
| 运维复杂度 | 需要 ZooKeeper、多节点集群 | 已有 PostgreSQL，零额外依赖 | 数据库队列 ✅ |
| 延迟队列 | 不支持，需要额外组件 | 原生支持 next_retry_at 字段 | 数据库队列 ✅ |
| 吞吐量 | 百万级/秒 | 千级/秒（足够） | 数据库队列 ✅ |
| 状态追踪 | 需要额外 DB 记录状态 | 状态机直接在 DB 中 | 数据库队列 ✅ |
| 多实例共享 | 支持 | 支持 | 平手 |

**为什么不使用 Temporal：**

| 考虑因素 | Temporal | 自研状态机 | 决策 |
|---------|----------|-----------|------|
| 运维复杂度 | 需要 Temporal 集群、MySQL/Cassandra | 已有 PostgreSQL，零额外依赖 | 自研 ✅ |
| 学习曲线 | 需要学习 Temporal SDK 和概念 | 简单直观，易维护 | 自研 ✅ |
| 资源消耗 | 额外服务占用内存和 CPU | 无额外开销 | 自研 ✅ |
| 工作流编排 | 强大，支持复杂编排 | 简单状态机 | 当前需求不需要 |
| 重试支持 | 内置重试策略 | 6 档指数退避已实现 | 自研 ✅ |
| 可控性 | 黑盒，定制困难 | 完全可控，便于定制 | 自研 ✅ |

**决策依据**：
- 移除 RabbitMQ 依赖，降低运维复杂度
- Kafka 对于当前规模过度设计，且不支持延迟队列
- Temporal 引入额外依赖和资源消耗，当前需求不需要复杂工作流编排
- 利用数据库状态机管理投递状态，不需要额外的消息队列
- Worker 通过轮询数据库 QUEUED 和 RETRY_WAIT 状态获取任务
- 使用 `FOR UPDATE SKIP LOCKED` 防止并发处理同一任务
- 内存存储作为开发/测试环境的零依赖选项

**涉及代码**：
- 数据库轮询：`internal/repository/sql/repository.go` DequeueNextQueuedTask/DequeueNextRetryTask
- Worker 轮询实现：`internal/worker/worker.go`

### 3.3 异步投递 vs 同步投递

**选择：异步投递**

| 方案 | 优势 | 劣势 |
|------|------|------|
| 同步 | 简单、实时知道结果 | 上游被阻塞、无法重试 |
| 异步 | 上游快速响应、支持重试 | 无法实时知道投递结果 |

**决策依据**：
- 业务需求明确"不需要关心外部 API 的返回值"
- 同步模式无法支持长时间的重试策略
- 异步可以削峰填谷，保护供应商

### 3.4 持久化优先于入队

**选择：先写数据库，再入队**

**方案对比**：

| 方案 | 流程 | 优点 | 缺点 |
|------|------|------|------|
| 队列优先 | 入队 → 写 DB | 队列是 source of truth | DB 状态可能滞后 |
| DB 优先 | 写 DB → 入队 | DB 是 source of truth | 入队失败需兜底恢复 |

**选择 DB 优先的原因**：
- 数据库是可靠的数据源
- 即使入队失败，StuckTaskScanner 可以恢复
- 实现简单，不需要 CDC 等复杂机制

**涉及代码**：
- Intake 服务：`internal/service/intake/service.go` 第 90-102 行

### 3.5 每供应商并发控制

**选择：支持每供应商独立的并发限制**

**决策依据**：
- 不同供应商有不同的 rate limit
- 统一并发限制会浪费部分供应商的容量
- 避免单个供应商故障影响全局

**涉及代码**：
- 限流器实现：`internal/worker/limiter.go`
- 配置解析：`internal/config/config.go` 第 96-102 行

### 3.6 AI 未采纳的建议

| AI 建议 | 未采纳原因 |
|---------|-----------|
| 事件溯源模式 | 增加复杂度，传统 CRUD 已足够 |
| CQRS 分离 | 当前读取压力不大，增加一致性复杂度 |
| Saga 分布式事务 | 业务系统不需要外部 API 返回值 |
| Kafka 替代 RabbitMQ | 过度设计，RabbitMQ 已足够，且支持延迟队列更直接 |
| Redis 作为主存储 | 持久化不如关系型数据库可靠 |

详见：[AI_USAGE.md](./AI_USAGE.md)

---

## 四、系统演进方向

### 4.1 当前阶段的取舍

**选择简单的设计**：
- 不支持分布式事务（业务不需要）
- 不支持精确一次投递（实现复杂，收益有限）
- 不支持动态供应商配置（硬编码在代码中）

**判断依据**：
- MVP 原则：先解决核心问题（可靠投递）
- 80/20 法则：20% 的功能解决 80% 的问题
- 技术债务可控：未来可以演进

### 4.2 未来演进方向

**如果流量显著增长**：

| 问题 | 演进方案 |
|------|---------|
| 单实例处理能力有限 | 水平扩展 Worker，共享队列 |
| PostgreSQL 写入瓶颈 | 分库分表、读写分离 |
| 队列积压严重 | 增加 Worker 数量、优化投递逻辑 |
| 供应商种类繁多 | 支持热加载适配器、配置化 |

**如果复杂度增长**：

| 问题 | 演进方案 |
|------|---------|
| 需要精确一次投递 | 引入外部幂等表、与供应商协调 |
| 需要工作流编排 | 引入 Saga 模式、状态机引擎 |
| 需要多租户 | 租户隔离、配额管理 |

---

## 五、快速开始

### 5.1 环境要求

- Go 1.22+
- PostgreSQL 14+ (可选，默认使用内存存储)

### 5.2 启动服务

**内存模式（默认，适合本地开发）**

```bash
go run ./cmd/notification-service
```

**PostgreSQL 模式（生产环境）**

```bash
# 设置环境变量
export STORAGE_DRIVER=postgres
export STORAGE_DSN="postgres://user:pass@localhost:5432/notification_db?sslmode=disable"

# 运行迁移
psql -f migrations/0001_create_notification_tables.up.sql

# 启动服务
go run ./cmd/notification-service
```

### 5.3 API 使用示例

**创建通知任务**

```bash
curl -X POST http://localhost:8080/api/v1/notifications \
  -H "Content-Type: application/json" \
  -d '{
    "vendorCode": "crm_supplier_a",
    "eventType": "subscription_paid",
    "bizKey": "subscription_10001_paid",
    "payload": {
      "userId": 123,
      "contactId": "C888",
      "status": "paid"
    }
  }'
```

**查询任务状态**

```bash
curl http://localhost:8080/api/v1/notifications/ntf_abc123
```

---

## 六、测试策略

本项目采用分层测试策略，覆盖单元测试、边界场景测试和安全性测试。

### 6.1 单元测试

**测试框架**：Go 原生 `testing` + 表驱动测试

**覆盖模块**：

| 模块 | 测试文件 | 测试重点 |
|------|---------|---------|
| Intake Service | `internal/service/intake/service_test.go` | 幂等性、参数校验、边界长度 |
| Worker Limiter | `internal/worker/limiter_test.go` | 供应商并发限制 |
| Adapter | `internal/adapter/adapter_test.go` | 供应商协议适配 |
| Repository (Memory) | `internal/repository/memory/*_test.go` | CRUD 操作、查询逻辑 |
| Repository (SQL) | `internal/repository/sql/*_test.go` | 数据库持久化、状态转换 |
| Metrics | `internal/observability/metrics/metrics_test.go` | 指标注册与上报 |
| HTTP Handler | `internal/api/http/notification_handler_test.go` | API 请求处理 |
| Config | `internal/config/config_test.go` | 配置解析 |
| Delivery | `internal/delivery/http_client_test.go` | HTTP 客户端超时控制 |

**测试示例**：

```go
// 幂等性测试：相同 (bizKey, vendorCode, eventType) 只入队一次
func TestServiceCreateIsIdempotentAndQueuesOnce(t *testing.T) {
    // 第一次创建 - 应该成功入队
    resp1, created1, _ := service.Create(ctx, req)
    // 第二次创建 - 应该返回相同任务 ID，不入队
    resp2, created2, _ := service.Create(ctx, req)
    // 验证：created2=false, taskID 相同，队列长度=1
}
```

### 6.2 边界场景测试（与 AI 探讨并约束）

在 AI 辅助下，重点测试了以下边界场景：

#### 6.2.1 输入参数边界

| 边界类型 | 测试值 | 预期结果 | AI 建议 |
|---------|-------|---------|--------|
| vendorCode 长度 | 64 字符（边界）| 接受 | AI 生成边界值 |
| vendorCode 长度 | 65 字符（越界）| 拒绝 | AI 生成边界值 |
| bizKey 长度 | 128 字符（边界）| 接受 | AI 生成边界值 |
| bizKey 长度 | 129 字符（越界）| 拒绝 | AI 生成边界值 |
| eventType 长度 | 64/65 字符 | 同上 | AI 生成边界值 |
| sourceSystem 长度 | 64/65 字符 | 同上 | AI 生成边界值 |
| traceID 长度 | 128/129 字符 | 同上 | AI 生成边界值 |
| payload | nil | 拒绝 | AI 建议增加校验 |

#### 6.2.2 状态机边界

| 边界场景 | 测试方法 | 验证点 |
|---------|---------|-------|
| 重试次数达到上限 | 模拟 7 次投递（1 初始 +6 重试） | 第 7 次后状态变为 DEAD |
| 并发状态更新 | 同时更新同一任务状态 | 乐观锁阻止（version 检查） |

#### 6.2.3 数据库轮询边界

| 边界场景 | 测试方法 | 验证点 |
|---------|---------|-------|
| 多 Worker 并发 | 多个 Worker 同时轮询 | `FOR UPDATE SKIP LOCKED` 防止重复处理 |
| 重试延迟 | 验证 RETRY_WAIT 状态任务的 next_retry_at | 到期后正确重投 |

#### 6.2.4 AI 辅助的边界发现

通过与 AI 探讨，发现并补充了以下边界测试：

1. **Intake 部分失败场景**： enqueue 成功但 MarkQueued 失败
   - AI 建议：返回成功，避免客户端重试导致重复
   - 测试验证：任务最终被 Scanner 恢复

2. **Worker 崩溃恢复**：Processing 状态任务卡住
   - AI 建议：StuckTaskScanner 扫描并恢复
   - 测试验证：5 分钟后自动重投

3. **数据库写入失败**：Repository 层异常处理
   - AI 建议：统一 error 返回，由上层决定重试策略
   - 测试验证：错误正确传递到调用方

### 6.4 安全性测试

**当前状态**：MVP 阶段，假设调用方为可信内部系统

**已实现的基础防护**：

| 防护措施 | 实现位置 | 说明 |
|---------|---------|------|
| 输入长度校验 | `service/intake/service.go` | 防止超长输入攻击 |
| 供应商白名单 | `adapter/registry.go` | 防止未授权供应商 |
| 参数合法性校验 | `service/intake/service.go` | 防止非法参数 |
| Panic 恢复 | `httpserver/middleware.go` | 防止服务崩溃 |
| 请求 ID 追踪 | `httpserver/middleware.go` | 便于审计追踪 |

**计划中的安全增强**（生产环境）：

| 安全功能 | 优先级 | 实现方案 |
|---------|-------|---------|
| API Key 鉴权 | P0 | 中间件校验 X-API-Key |
| 请求签名 | P1 | HMAC 签名防篡改 |
| 速率限制 | P1 | 每 IP/每 Key 限流 |
| 敏感数据脱敏 | P2 | 日志中脱敏 payload |

### 6.5 测试运行

```bash
# 运行所有测试
go test ./...

# 运行集成测试（需要 PostgreSQL）
go test ./internal/integration -v
go test ./internal/repository/sql -v

# 运行压力测试
./stress_test.sh

# 运行特定测试
go test ./internal/service/intake -run TestServiceCreateIsIdempotentAndQueuesOnce

# 带覆盖率报告
go test ./... -coverprofile=coverage.out
go tool cover -html=coverage.out
```

**集成测试说明**：

| 测试类型 | 说明 | 运行条件 |
|---------|------|---------|
| 单元测试 | 内存 Repository，零依赖 | 直接运行 |
| 集成测试 | PostgreSQL 持久化 | 需要运行 `docker-compose up -d postgres` |
| 压力测试 | 650 个通知投递 | 需要启动服务 + PostgreSQL |

---

## 七、监控与运维

### 6.1 健康检查

```bash
curl http://localhost:8080/healthz
```

### 6.2 Metrics 指标

```bash
curl http://localhost:8080/metrics
```

| 指标 | 说明 |
|------|------|
| `notification_intake_requests_total` | 接收请求总数 |
| `notification_accepted_total` | 接受任务总数 |
| `notification_delivery_success_total` | 投递成功数 |
| `notification_delivery_failure_total` | 投递失败数 |
| `notification_retry_total` | 重试次数 |
| `notification_dead_letter_total` | 死信数量 |

### 6.3 Grafana 监控面板

项目提供完整的 Grafana 监控面板，包括以下可视化：

| 面板 | 说明 |
|------|------|
| 请求速率 | intake 请求速率、接受任务速率 |
| 投递成功率 | 成功/失败/重试/死信趋势 |
| 延迟分布 | p50/p95/p99 投递延迟 |
| 供应商对比 | 各供应商的投递表现 |
| 队列状态 | 当前积压任务数 |

**导入方式**：

```bash
# Prometheus 数据源配置
# 编辑 deploy/prometheus.yml 后启动 Prometheus

# 方式 1：通过配置文件自动导入
# 将 deploy/grafana-dashboard.json 放置于 Grafana dashboards 目录
# 配置 deploy/grafana-dashboard-provider.yml 自动加载

# 方式 2：通过 API 导入
curl -X POST http://localhost:3000/api/dashboards/import \
  -u admin:admin \
  -H "Content-Type: application/json" \
  -d @deploy/grafana-dashboard-import.json
```

**Prometheus 配置**：
-  scrape 地址：`http://host.docker.internal:8080/metrics`
-  scrape 间隔：5 秒

**Grafana 数据源**：
-  类型：Prometheus
-  URL：`http://host.docker.internal:9090`

---

## 八、AI 使用说明

本项目在设计和实现过程中广泛使用了 AI 辅助工具（Claude Code）。

详细说明请参考：[AI_USAGE.md](./AI_USAGE.md)

**AI 使用概览**：

| 阶段 | AI 帮助内容 | 人工决策 |
|------|-----------|---------|
| 需求分析 | 需求拆解、模式参考 | 系统边界界定、语义选择 |
| 架构设计 | 模块划分建议、状态机方案 | 7 状态设计、6 档重试 |
| 代码实现 | 基础代码框架、测试模板 | 模块边界、错误分类逻辑 |
| Bug 修复 | Bug 诊断、修复建议 | 修复方案选择、优先级判断 |

**关键人工决策**：
1. 选择 7 状态状态机而非简化的 3 状态
2. 选择 6 档指数退避而非固定间隔
3. DB 优先于入队的 Outbox Pattern 简化版
4. 每供应商独立的并发控制

---

## License

Internal use only.
