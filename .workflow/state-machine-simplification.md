# 状态机简化方案

## 当前状态机（7 状态）

```
ACCEPTED → QUEUED → PROCESSING → SUCCESS
                            → RETRY_WAIT → QUEUED
                            → FAILED
                            → DEAD
```

## 问题

1. **ACCEPTED 和 QUEUED 可以合并** - 持久化后直接入队，不需要单独状态
2. **RETRY_WAIT 是不必要的** - 延迟队列的消息本来就不会被消费，任务状态保持 QUEUED 即可
3. **FAILED 和 DEAD 可以合并** - 都是通过 `retryCount >= maxRetryCount` 判断

## 简化后状态机（4 状态）

```
QUEUED → PROCESSING → SUCCESS
                   → FAILED (含重试中和最终失败)
```

## 状态定义

| 状态 | 说明 | 允许转换到 |
|------|------|-----------|
| QUEUED | 等待投递（包括首次和重试） | PROCESSING |
| PROCESSING | 正在投递 | SUCCESS / FAILED |
| SUCCESS | 投递成功 | - |
| FAILED | 投递失败（含重试中/最终失败/死信） | QUEUED (replay) |

## 改动范围

### 需要修改的文件

1. `internal/domain/notification.go` - 移除不必要的状态常量
2. `internal/service/intake/service.go` - 移除 ACCEPTED 状态
3. `internal/worker/executor.go` - 调整状态转换逻辑
4. `internal/repository/*/repository.go` - 更新状态验证
5. `internal/scanner/stuck_task_scanner.go` - 调整扫描逻辑
6. 数据库迁移文件 - 添加状态映射

### 向后兼容

为了平滑迁移，需要：
1. 保留旧状态常量的定义（标记为 deprecated）
2. 在 repository 层进行状态映射
3. 提供迁移脚本

## 实施步骤

1. 添加新状态常量
2. 更新 repository 状态验证逻辑
3. 更新 worker 状态转换
4. 更新 intake 服务
5. 更新 scanner 逻辑
6. 清理旧状态（可选）

## 判断依据

简化状态机的原因是：
- **ACCEPTED** 状态存在时间极短（毫秒级），没有独立存在的必要
- **RETRY_WAIT** 是队列层面的概念，不应反映在任务状态上
- **FAILED/DEAD** 的区别只在于是否超过最大重试次数，可以在查询时判断
