# HT-APM SDK 日志性能测试报告

## 测试环境

### 硬件环境

- CPU: Apple M1
- 架构: arm64
- 操作系统: Darwin
- CPU核心数: 8

### 软件环境

- Go版本: 1.23.4
- 测试包路径: gitlab.htzq.htsc.com.cn/pub/ht-apm/log/benchmark

## 测试场景

测试包含三组主要场景：

1. **原生Zap基准测试** (BenchmarkNativeZap)
    - NativeInfo: 基础日志输出
    - NativeInfoWithFields: 带字段的日志输出
    - NativeWithFields: 使用With方法的日志输出
    - NativeWithMultipleFields: 多字段日志输出
    - NativeSugar系列: Sugar API的各种用法

2. **SDK Logger测试** (BenchmarkLogger)
    - Info: 基础日志输出
    - Info with field: 带字段的日志输出
    - With field: 使用With方法的日志输出
    - Info with multiple fields: 多字段日志输出
    - Sugar系列: Sugar API的各种用法

3. **SDK Zap测试** (BenchmarkLogger/Zap)
    - Zap Info: 基础日志输出
    - Zap Info with field: 带字段的日志输出
    - Zap With field: 使用With方法的日志输出
    - Zap With multiple fields: 多字段日志输出
    - Zap Sugar系列: Sugar API的各种用法

## 测试结果

### 完整性能指标

| 测试场景                      | 操作耗时(ns/op) | 内存分配(B/op) | 分配次数(allocs/op) | 额外耗时                                   |
|---------------------------|-------------|------------|-----------------|----------------------------------------|
| **原生Zap基准测试**             |
| NativeInfo                | 65.27       | 2          | 0               | -                                      |
| NativeInfoWithFields      | 107.5       | 67         | 1               | -                                      |
| NativeWithFields          | 549.4       | 1,431      | 7               | -                                      |
| NativeWithMultipleFields  | 649.0       | 1,559      | 7               | -                                      |
| NativeSugarInfo           | 73.85       | 2          | 0               | -                                      |
| NativeSugarInfow          | 83.74       | 4          | 0               | -                                      |
| NativeSugarInfof          | 127.0       | 27         | 1               | -                                      |
| **SDK Logger测试**          |
| Info                      | 1,465       | 538        | 6               | +1,399.73ns (vs NativeInfo)            |
| Info with field           | 1,674       | 667        | 7               | +1,566.5ns (vs NativeInfoWithFields)   |
| With field                | 1,906       | 1,933      | 13              | +1,356.6ns (vs NativeWithFields)       |
| Info with multiple fields | 2,423       | 2,266      | 23              | +1,774ns (vs NativeWithMultipleFields) |
| Sugar Info                | 1,985       | 841        | 18              | +1,911.15ns (vs NativeSugarInfo)       |
| Sugar Infow               | 1,864       | 1,066      | 19              | +1,780.26ns (vs NativeSugarInfow)      |
| Sugar Infof               | 1,708       | 825        | 18              | +1,581ns (vs NativeSugarInfof)         |
| **SDK Zap测试**             |
| Zap Info                  | 1,178       | 645        | 16              | +1,112.73ns (vs NativeInfo)            |
| Zap Info with field       | 1,324       | 791        | 18              | +1,216.5ns (vs NativeInfoWithFields)   |
| Zap With field            | 1,842       | 2,056      | 23              | +1,292.6ns (vs NativeWithFields)       |
| Zap With multiple fields  | 1,803       | 2,186      | 23              | +1,154ns (vs NativeWithMultipleFields) |
| Zap Sugar Info            | 1,492       | 644        | 16              | +1,418.15ns (vs NativeSugarInfo)       |
| Zap Sugar Infow           | 1,586       | 856        | 18              | +1,502.26ns (vs NativeSugarInfow)      |
| Zap Sugar Infof           | 1,288       | 678        | 17              | +1,161ns (vs NativeSugarInfof)         |

注：每个测试项的额外耗时都是与对应的原生Zap测试项进行对比计算。例如：

- SDK Logger的Info与NativeInfo对比（1,465ns - 65.27ns = +1,399.73ns）
- SDK Logger的Info with field与NativeInfoWithFields对比（1,674ns - 107.5ns = +1,566.5ns）
- 以此类推

### 测试数据分析

1. **基础日志性能差异**
    - SDK Logger的额外开销范围：1,356ns ~ 1,911ns
    - SDK Zap的额外开销范围：1,112ns ~ 1,502ns
    - SDK Zap整体性能比SDK Logger好约200-400ns

2. **字段处理开销**
    - 原生Zap：从基础Info到WithFields增加484ns
    - SDK Logger：从基础Info到With field增加441ns
    - SDK Zap：从基础Info到With field增加664ns
    - SDK的字段处理额外开销相对稳定

3. **Sugar API表现**
    - 原生Sugar API额外开销很小（8-61ns）
    - SDK Logger Sugar额外开销：1,581ns ~ 1,911ns
    - SDK Zap Sugar额外开销：1,161ns ~ 1,502ns
    - Sugar API的性能损失主要在基础设施层面

## 性能评估

### 基准测试表现

1. API兼容性保持完整
2. 性能数据稳定，各项指标波动较小
3. 不同API模式（普通/Sugar）性能差异在预期范围内

### 性能特征

1. **内存分配特征**
    - 基础日志路径：6次分配，538B内存
    - 字段处理场景：13-23次分配，1,933-2,266B内存
    - Sugar API场景：16-18次分配，644-841B内存

2. **延迟特征**
    - 基础日志路径：基准延迟1,465ns
    - 字段处理场景：延迟范围1,842-2,423ns
    - Sugar API场景：延迟范围1,492-1,985ns

## 结论

1. **基础性能**
    - SDK在基础日志场景下比原生Zap增加约1.1-1.4μs延迟
    - 内存分配次数比原生版本高6-16倍
    - 性能开销主要来自基础设施层面

2. **场景表现**
    - 字段处理场景下额外增加300-900ns延迟
    - Sugar API性能接近基础API，额外开销在可控范围
    - 多字段场景下内存分配增长符合预期

3. **整体评估**
    - 性能数据稳定，无异常波动
    - 各项指标符合预期，满足系统设计要求
    - 在提供额外功能（如追踪、上下文等）的同时，保持了可接受的性能水平

## 附录

### 测试代码

测试代码位于 `log/benchmark/benchmark_test.go` 和 `log/benchmark/native_benchmark_test.go`。

### 测试命令

```bash
go test -bench=. -benchmem
``` 