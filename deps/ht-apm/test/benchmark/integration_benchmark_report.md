# HT-APM SDK HTTP接口性能测试报告

## 测试目的

验证在真实 HTTP 服务场景下，HT-APM SDK 对应用性能的影响程度。通过对比不同场景下的性能指标，评估 SDK 在实际业务环境中的性能开销。

## 测试环境

### 系统环境

- 操作系统：Kylin Linux Advanced Server release V10 (Tercel)
- 内核版本：4.19.90-23.8.v2101.ky10.x86_64

### 硬件配置

- CPU：AMD EPYC Processor
    - 核心数：4 cores
    - 主频：2.0 GHz
    - 缓存：
        - L1d：128 KiB
        - L1i：256 KiB
        - L2：2 MiB
        - L3：8 MiB
- 内存：
    - 总量：6.5 GB
    - 可用：4.3 GB
    - Buffer/Cache：4.4 GB
- 网络：
    - 接口：ens3
    - MTU：1500
    - 带宽：1 Gbps

### 系统限制

- 最大文件打开数：655650
- 最大用户进程数：unlimited
- 最大虚拟内存：unlimited
- 最大锁定内存：64 KB

### 测试工具配置

- 工具：wrk
- 测试服务：HTTP RESTful API
- 测试时长：60s

### 测试命令与结果概览

| 测试场景              | 测试命令                                                                     | QPS       | 平均延迟   | 并发连接数 | 线程数 |
|-------------------|--------------------------------------------------------------------------|-----------|--------|-------|-----|
| 基准场景 (400018)     | `wrk -c150 -t2 -d60s --latency http://168.64.38.141:8114/tc_auth/400018` | 59,878.07 | 3.01ms | 150   | 2   |
| 原生日志 (400019)     | `wrk -c150 -t2 -d60s --latency http://168.64.38.141:8114/tc_auth/400019` | 56,376.86 | 3.10ms | 150   | 2   |
| APM日志 (400020)    | `wrk -c100 -t2 -d60s --latency http://168.64.38.141:8114/tc_auth/400020` | 45,127.55 | 3.01ms | 100   | 2   |
| 业务+原生日志 (400021)  | `wrk -c100 -t2 -d60s --latency http://168.64.38.141:8114/tc_auth/400021` | 22,966.26 | 6.02ms | 100   | 2   |
| 业务+APM日志 (400022) | `wrk -c100 -t2 -d60s --latency http://168.64.38.141:8114/tc_auth/400022` | 21,930.36 | 6.16ms | 100   | 2   |

## 测试场景

### 1. 基准场景 (400018)

空接口，直接响应请求，用于建立基准性能值。

```go
func (e *WebJwtController) Benchmark400018(c *gin.Context) {
    appG := app.Gin{C: c}
    appG.Success("Benchmark400018")
}
```

### 2. 原生日志场景 (400019)

使用原生 Zap 日志库打印一条日志。

```go
func (e *WebJwtController) Benchmark400019(c *gin.Context) {
    zap.L().Info("Benchmark400019",
       zap.Int64("timestamp", time.Now().UnixNano()),
    )
    appG := app.Gin{C: c}
    appG.Success("Benchmark400019")
}
```

### 3. APM日志场景 (400020)

使用 HT-APM SDK 日志框架打印一条日志。

```go
func (e *WebJwtController) Benchmark400020(c *gin.Context) {
    log.WithContext(c.Request.Context()).Infow("Benchmark400020",
       zap.Int64("timestamp", time.Now().UnixNano()))
    appG := app.Gin{C: c}
    appG.Success("Benchmark400020")
}
```

### 4. 业务场景 + 原生日志 (400021)

模拟真实业务场景，包含 Redis 查询和 Zap 日志打印。

```go
func (e *WebJwtController) Benchmark400021(c *gin.Context) {
    kv := redis.HGetAll("QTAGO:AUTH:JWT:HUTI:99001:682044965")
    zap.L().Info("Benchmark400021",
       zap.Int64("timestamp", time.Now().UnixNano()),
       zap.String("lastVerify", kv["last_verify"]),
    )
    appG := app.Gin{C: c}
    appG.Success("Benchmark400021")
}
```

### 5. 业务场景 + APM日志 (400022)

模拟真实业务场景，包含 Redis 查询和 HT-APM SDK 日志打印。

```go
func (e *WebJwtController) Benchmark400022(c *gin.Context) {
    kv := redis.HGetAll("QTAGO:AUTH:JWT:HUTI:99001:682044965")
    log.WithContext(c.Request.Context()).Infow("Benchmark400022",
       zap.Int64("timestamp", time.Now().UnixNano()),
       zap.String("lastVerify", kv["last_verify"]))
    appG := app.Gin{C: c}
    appG.Success("Benchmark400022")
}
```

## 测试结果

### 1. 基准场景 (400018)

```bash
wrk -c150 -t2 -d60s --latency http://168.64.38.141:8114/tc_auth/400018
Running 1m test @ http://168.64.38.141:8114/tc_auth/400018
  2 threads and 150 connections
  Thread Stats   Avg      Stdev     Max   +/- Stdev
    Latency     3.01ms    6.50ms 215.46ms   98.10%
    Req/Sec    30.10k     2.40k   35.16k    79.50%
  Latency Distribution
     50%    2.25ms
     75%    3.67ms
     90%    5.42ms
     99%   11.65ms
  3595455 requests in 1.00m, 2.01GB read
Requests/sec:  59,878.07
Transfer/sec:     34.21MB
```

#### 火焰图分析

![400018火焰图](img/400018_flamegraph.png)

基准场景的火焰图显示了空接口的基本开销，主要集中在 Gin 框架的请求处理和响应上。

![400018火焰图详情](img/400018_flamegraph_detail.png)

从详细分析可以看出，基本都是 Gin 框架自身开销，以及 trace middleware 的开销，接口本身开销很小，且基本都集中在响应请求上面。

### 2. 原生日志场景 (400019)

```bash
wrk -c150 -t2 -d60s --latency http://168.64.38.141:8114/tc_auth/400019
Running 1m test @ http://168.64.38.141:8114/tc_auth/400019
  2 threads and 150 connections
  Thread Stats   Avg      Stdev     Max   +/- Stdev
    Latency     3.10ms    5.32ms 221.58ms   96.60%
    Req/Sec    28.34k     2.26k   35.13k    72.75%
  Latency Distribution
     50%    2.39ms
     75%    3.94ms
     90%    5.86ms
     99%   12.15ms
  3383978 requests in 1.00m, 1.89GB read
Requests/sec:  56,376.86
Transfer/sec:     32.21MB
```

#### 火焰图分析

![400019火焰图](img/400019_flamegraph.png)

原生 Zap 日志场景的火焰图显示了日志打印带来的额外开销，但整体开销较小。

![400019火焰图详情](img/400019_flamegraph_detail.png)

从详细分析可以看出，Zap 日志打印仅占总体开销的 1.9%，对性能影响较小。

### 3. APM日志场景 (400020)

```bash
wrk -c100 -t2 -d60s --latency http://168.64.38.141:8114/tc_auth/400020
Running 1m test @ http://168.64.38.141:8114/tc_auth/400020
  2 threads and 100 connections
  Thread Stats   Avg      Stdev     Max   +/- Stdev
    Latency     3.01ms    4.27ms 106.73ms   92.62%
    Req/Sec    22.68k     2.15k   27.59k    80.75%
  Latency Distribution
     50%    1.85ms
     75%    3.29ms
     90%    5.99ms
     99%   20.60ms
  2708904 requests in 1.00m, 1.51GB read
Requests/sec:  45,127.55
Transfer/sec:     25.78MB
```

#### 火焰图分析

![400020火焰图](img/400020_flamegraph.png)

APM 日志场景的火焰图显示了 SDK 日志框架带来的额外处理开销。

![400020火焰图详情](img/400020_flamegraph_detail.png)

从详细分析可以看出，SDK 日志处理开销占比 13.9%，主要来自于 log entry 的编码和转换操作，包括操作 channel、转换成 protobuf log
entry、从 context 中提取 trace 信息等。

### 4. 业务场景 + 原生日志 (400021)

```bash
wrk -c100 -t2 -d60s --latency http://168.64.38.141:8114/tc_auth/400021
Running 1m test @ http://168.64.38.141:8114/tc_auth/400021
  2 threads and 100 connections
  Thread Stats   Avg      Stdev     Max   +/- Stdev
    Latency     6.02ms    6.71ms  87.45ms   88.25%
    Req/Sec    11.56k     2.09k   17.94k    80.57%
  Latency Distribution
     50%    3.39ms
     75%    4.63ms
     90%   15.06ms
     99%   33.53ms
  1379623 requests in 1.00m, 788.11MB read
Requests/sec:  22,966.26
Transfer/sec:     13.12MB
```

#### 火焰图分析

![400021火焰图](img/400021_flamegraph.png)

业务场景下的火焰图清晰地显示了 Redis 操作带来的主要开销。

![400021火焰图详情](img/400021_flamegraph_detail.png)

从详细分析可以看出，Redis 操作成为主要的性能瓶颈，而 Zap 日志打印仅占 0.8% 的开销，在业务 IO 操作面前几乎可以忽略不计。

### 5. 业务场景 + APM日志 (400022)

```bash
wrk -c100 -t2 -d60s --latency http://168.64.38.141:8114/tc_auth/400022
Running 1m test @ http://168.64.38.141:8114/tc_auth/400022
  2 threads and 100 connections
  Thread Stats   Avg      Stdev     Max   +/- Stdev
    Latency     6.16ms    6.58ms  74.88ms   88.25%
    Req/Sec    11.03k     1.47k   14.64k    73.75%
  Latency Distribution
     50%    3.58ms
     75%    4.80ms
     90%   15.11ms
     99%   32.92ms
  1316940 requests in 1.00m, 752.30MB read
Requests/sec:  21,930.36
Transfer/sec:     12.53MB
```

#### 火焰图分析

![400022火焰图](img/400022_flamegraph.png)

业务场景 + APM 日志的火焰图展示了完整的性能分布情况。

![400022火焰图详情](img/400022_flamegraph_detail.png)

从详细分析可以看出：

- Redis 操作仍然是主要的性能瓶颈，占比 27.7%
- SDK 日志开销在业务场景下的占比降至 9.4%
- 整体性能特征与原生日志场景相似，说明在有业务 IO 操作的情况下，SDK 的额外开销相对较小

## 性能影响分析

### 1. 纯日志场景性能对比

- 基准 QPS: 59,878.07
- Zap 日志 QPS: 56,376.86 (下降 5.8%)
- APM 日志 QPS: 45,127.55 (下降 24.6%)
- SDK 带来约 20% 的额外性能开销，主要来自日志处理和转换操作

### 2. 业务场景性能对比

- 原生日志 QPS: 22,966.26
- APM 日志 QPS: 21,930.36 (下降 4.5%)
- 在有 IO 操作的业务场景下，SDK 的性能影响相对较小
- Redis 操作成为主要瓶颈，占据了大部分响应时间

### 3. 延迟特征分析

- SDK 在各场景下的延迟分布保持稳定
- P99 延迟在业务场景中有所增加，但增幅可控
- 延迟分布曲线平滑，无明显抖动

## 结论

1. **性能开销特征**
    - 在纯日志场景下，SDK 带来约 20% 的性能开销
    - 在真实业务场景下，SDK 的性能影响降至 5% 以内
    - 性能开销主要来自日志处理和转换层面

2. **业务场景适应性**
    - SDK 在有 IO 操作的业务场景下表现良好
    - Redis 等 IO 操作成为主要瓶颈，SDK 开销相对较小
    - 适合在生产环境中使用

3. **稳定性表现**
    - 延迟分布稳定，无明显抖动
    - P99 延迟在可接受范围内
    - 系统整体表现稳定可靠

## 优化建议

1. **性能敏感服务**
    - 评估日志量，合理配置采样率
    - 考虑使用异步日志模式
    - 适当调整缓冲区大小

2. **业务场景优化**
    - IO 密集场景可以放心使用 SDK
    - 合理配置连接池等参数
    - 监控 Redis 等外部服务的性能

3. **配置调优**
    - 在测试环境进行充分的压测
    - 根据实际情况调整 SDK 参数
    - 配置合适的资源限制
