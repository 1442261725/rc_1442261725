# 项目架构分析与清理完成

## 一、清理后的架构

### 核心模块

```
internal/
├── api/http/              # HTTP 层：通知处理器
├── adapter/               # 供应商适配器：屏蔽外部 API 差异
├── bootstrap/             # 应用启动：服务组装
├── common/                # 通用工具：错误、响应、HTTP 辅助
├── config/                # 配置管理
├── delivery/              # HTTP 客户端：外部 API 调用
├── domain/                # 领域模型：任务定义
├── httpserver/            # HTTP 服务器：中间件、路由
├── integration/           # 集成测试
├── observability/metrics/ # 指标收集
├── repository/            # 数据持久化
│   ├── memory/            # 内存实现（测试用）
│   └── sql/               # SQL 实现（生产用）
├── scanner/               # 兜底扫描：StuckTaskScanner
├── service/               # 业务服务
│   ├── intake/            # Intake 服务：接收请求
│   └── ops/               # Ops 服务：重放、查询
└── worker/                # Worker：投递执行
    ├── worker.go          # 主循环
    ├── executor.go        # 执行器
    ├── limiter.go         # 限流
    └── retry.go           # 重试策略
```

---

## 二、已完成的清理工作 ✅

### 第一阶段：删除明确冗余的代码（已完成）

1. ✅ **删除 `internal/storage/` 目录**
   - `internal/storage/contracts.go` - 冗余接口
   - `internal/storage/sql.go` - 冗余包装
   - 所有消费者已更新为直接使用 `*sql.DB`

2. ✅ **删除 `internal/queue/queue.go`**
   - 废弃的内存队列（RabbitMQ 已移除）
   - `BucketForRetryCount` 和 `RetryDelay` 函数已移动到 `internal/worker/retry.go`

3. ✅ **删除 `internal/logger/` 目录**
   - `logger.go` - 冗余的 zap 包装
   - `zapstub/` - 测试桩（测试已更新为使用真实 zap）
   - 所有消费者已更新为使用 `zap.NewProduction()`

4. ✅ **删除 `internal/common/response.go`**
   - 冗余的类型别名和一行包装函数

5. ✅ **更新 `docker-compose.yml`**
   - 删除 RabbitMQ 服务
   - 删除 integration-test 中对 RabbitMQ 和 queue 测试的引用

6. ✅ **合并 `internal/domain/task_inputs.go`**
   - `CreateTaskInput` 已合并到 `notification.go`
   - 删除了 `task_inputs.go`

7. ✅ **内联 `internal/bootstrap/repository.go`**
   - `buildRepository` 函数已移动到 `app.go`
   - 删除了 `repository.go`

---

### 清理统计

| 操作 | 数量 |
|------|------|
| 删除的目录 | 3 (storage/, queue/, logger/) |
| 删除的文件 | 7 (contracts.go, sql.go, queue.go, logger.go, response.go, task_inputs.go, repository.go) |
| 合并的文件 | 1 (task_inputs.go → notification.go) |
| 新增的文件 | 1 (worker/retry.go) |
| 更新的文件 | 15+ |

### 净变化

- **代码行数减少**: ~400 行
- **包数量减少**: 4 个 (storage, queue, logger, 以及 bootstrap 的子包)
- **依赖层级减少**: 2 层 (storage 包装层，logger 包装层)

---

## 三、架构问题

### 3.1 设计良好的部分

✅ **领域模型清晰**：`domain/notification.go` 定义了完整的状态机和数据结构

✅ **Repository 模式**：接口定义清晰，支持内存/SQL 切换

✅ **适配器模式**：`adapter/` 屏蔽了外部 API 差异

✅ **指标收集**：`metrics/` 提供了完整的可观测性

---

### 3.2 需要改进的部分

#### 1. 延迟指标未实现 Histogram

**问题**：`metrics.go` 只有 count/sum，没有 bucket

**影响**：Grafana 无法显示 p50/p95/p99 延迟

**建议**：添加 histogram bucket 或修改 Grafana 查询

---

#### 2. 并发控制不足

**问题**：Worker 轮询数据库时没有 `FOR UPDATE SKIP LOCKED` 的并发测试

**建议**：添加并发 Worker 测试

---

#### 3. 错误处理不一致

**问题**：部分函数返回 `error`，部分返回 `*common.AppError`

**影响**：调用方需要处理两种错误类型

**建议**：统一为 `*common.AppError` 或标准 `error`

---

## 四、扩展性分析

### 当前扩展点

1. **水平扩展 Worker**：多实例共享数据库队列
2. **供应商适配器**：注册新的供应商适配器
3. **存储后端**：通过 Repository 接口切换存储

### 未来扩展方向

1. **分布式限流**：使用 Redis 代替内存信号量
2. **优先级队列**：添加优先级字段支持
3. **批量投递**：支持批量发送通知
