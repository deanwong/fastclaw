## 介绍

`Retryer` 适用于单个操作的失败重试。

## 特性

- 支持跳过和等待重试执行：
    - 新增 `SkipOnFail` 配置，默认 `false`，表示失败时等待而不是跳过。
    - 如果 `SkipOnFail=true`，保持原行为（跳过执行）；否则阻塞等待直到可以重试。
    - 适用于重试场景（如日志写入）和限流场景（如 API 调用）。

- 最大重试限制：
    - 新增 `MaxAttempts` 配置，控制最大尝试次数。
    - 当达到 `MaxAttempts` 时，返回最后一次错误，不再重试。
    - 如果 `MaxAttempts=0`，则无限制重试。
- 锁竞争：
    - 使用 `RWMutex`，读锁检查状态（`RLock`），写锁更新状态（`Lock`）。
    - 减少写锁范围，仅在状态更新时使用，提升并发性能。
- `Factor`和`Jitter`灵活性：
    - 新增 `MinBackoff`、`MaxBackoff` 和 `Factor` 配置，允许自定义退避范围和增长速率。
    - 支持抖动（`Jitter`），通过随机化延迟时间避免并发高峰。
    - 示例：
        - `MinBackoff=100ms`，`Factor=2.0`，`MaxBackoff=10s`：
            - 尝试 1：100ms
            - 尝试 2：200ms
            - 尝试 3：400ms
            - ……直到达到 10s

## 使用示例

### 重试场景（如 Kafka 写入）

```go
retryer := NewRetryer(Config{
	MinBackoff:  100 * time.Millisecond,
	MaxBackoff:  5 * time.Second,
	MaxAttempts: 3,
	Factor:      2.0,
	SkipOnFail:  false, // 失败时等待重试
	Jitter:      true,
})

err := retryer.Do(func() error {
	return kafkaWriter.WriteMessages(ctx, msg) // 假设 kafkaWriter 已定义
})
if err != nil {
	fmt.Printf("Failed after retries: %v\n", err)
}
```

### 限流场景（如 API 调用）

```go
retryer := NewRetryer(Config{
	MinBackoff:  50 * time.Millisecond,
	MaxBackoff:  2 * time.Second,
	MaxAttempts: 0, // 无限制
	Factor:      1.5,
	SkipOnFail:  true, // 失败时跳过
	Jitter:      false,
})

err := retryer.Do(func() error {
	return callExternalAPI()
})
if err != nil {
	fmt.Printf("API call failed: %v\n", err)
}
```