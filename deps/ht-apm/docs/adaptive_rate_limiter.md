# AdaptiveRateLimiter

## 简介

AdaptiveRateLimiter 是一个自适应限流器，使用指数退避算法来处理失败情况。当操作失败时，它会自动增加等待时间，以减少对系统的压力。主要用于处理临时故障和需要自动恢复的场景，如
Kafka 消息发送等网络操作。

## 特性

- 指数退避算法实现自适应限流
- 自动失败计数和重置机制
- 线程安全的并发操作
- 可配置的最大重试次数

## 使用方法

### 基础用法

```go
// 创建默认限流器
limiter := NewDefaultAdaptiveRateLimiter()

// 使用限流器执行操作
err := limiter.Do(func() error {
    // 业务逻辑
    return nil
})
```

### 实际应用场景

在项目中主要用于以下场景：

1. Kafka 日志写入限流

```go
func (w *KafkaWriter) Write(entry *pb.Entry) (err error) {
    if w.EnableAdaptive {
        return w.RateLimiter.Do(func() error {
            return w.writeEntry(entry)
        })
    }
    return w.writeEntry(entry)
}
```

2. Trace 数据报告限流

```go
func (k *KafkaReporter) Report(span *Span) error {
    if k.EnableAdaptive {
        return k.RateLimiter.Do(func() error {
            return k.writeSpan(span)
        })
    }
    return k.writeSpan(span)
}
```

## 工作原理

### 退避算法

失败后的等待时间计算公式：

```
delay = lastFailTime + (2^failCount) * 1000 milliseconds
```

示例：

- 第一次失败：等待 2 秒
- 第二次失败：等待 4 秒
- 第三次失败：等待 8 秒

### 重置条件

以下情况会重置状态：

1. 操作成功执行
2. 失败次数达到 BackOffLimit（默认为10）

## 配置说明

### 默认配置

```go
limiter := NewDefaultAdaptiveRateLimiter()  // BackOffLimit = 10
```

### 自定义配置

```go
limiter := &AdaptiveRateLimiter{
    BackOffLimit: 5,  // 自定义最大重试次数
}
```

## 最佳实践

### 1. BackOffLimit 配置建议

- 短期操作（如 HTTP 请求）：使用较小的值（3-5）
- 长期操作（如消息队列写入）：使用较大的值（10-15）

### 2. 错误处理

```go
err := limiter.Do(func() error {
    if err := someOperation(); err != nil {
        if isTemporaryError(err) {
            return err  // 触发退避
        }
    }
    return nil
})
```

### 3. 启用自适应限流

```go
writer := &KafkaWriter{
    RateLimiter:    apmcore.NewDefaultAdaptiveRateLimiter(),
    EnableAdaptive: true,
}
```

## 限制说明

1. 最小退避时间为 1 秒
2. 退避算法使用固定的指数增长公式
3. 不支持自定义退避时间计算方式
4. 不支持每次操作的超时设置

## 线程安全

通过 sync.RWMutex 实现线程安全，可以在并发环境中安全使用。

## 性能影响

- 锁操作在高并发场景下可能造成轻微性能开销
- 内存占用极小
- 异步操作不会阻塞主业务流程 