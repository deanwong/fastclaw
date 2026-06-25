<p align="center">
    <img src="https://cdn.jsdelivr.net/gh/devicons/devicon/icons/grafana/grafana-original.svg" align="center" width="30%">
</p>
<p align="center"><h1 align="center">HT-APM</h1></p>
<p align="center">
	<em>高性能应用性能监控SDK，为Go应用提供分布式追踪、日志聚合和性能数据采集功能</em>
</p>
<p align="center">
	<img src="https://img.shields.io/badge/license-MIT-blue.svg?logo=gitlab" alt="license">
	<img src="https://img.shields.io/badge/last%20commit-recent-blue.svg?logo=gitlab" alt="last-commit">
	<img src="https://img.shields.io/badge/language-Go-blue.svg?logo=go" alt="repo-top-language">
	<img src="https://img.shields.io/badge/languages-1-blue.svg?logo=gitlab" alt="repo-language-count">
</p>
<p align="center"><!-- default option, no dependency badges. -->
</p>
<p align="center">
	<!-- default option, no dependency badges. -->
</p>
<br>

## 🔗 Table of Contents

- [📍 Overview](#-overview)
- [👾 Features](#-features)
- [📁 Project Structure](#-project-structure)
    - [📂 Project Index](#-project-index)
- [🚀 Getting Started](#-getting-started)
    - [☑️ Prerequisites](#-prerequisites)
    - [⚙️ Installation](#-installation)
    - [🤖 Usage](#🤖-usage)
    - [🧪 Testing](#🧪-testing)
- [📌 Project Roadmap](#-project-roadmap)
- [🔰 Contributing](#-contributing)
- [🎗 License](#-license)
- [🙌 Acknowledgments](#-acknowledgments)

---

## 📍 Overview

HT-APM 是一个轻量级的应用性能监控SDK，专为Go应用设计。它可以无缝集成到您的应用中，提供分布式追踪、日志聚合和性能数据采集功能。主要特点：

- 轻量级设计，异步处理，对应用性能影响最小
- 提供分布式追踪能力，帮助定位跨服务调用问题
- 集成 Kafka 实现可靠的遥测数据传输
- 自适应限流保护，确保数据采集不影响主业务
- 支持多环境配置，适配不同部署场景
- 与 Zap 日志框架的优雅集成

SDK采用模块化设计，各组件松耦合，便于扩展和定制。通过简单的配置即可快速接入您的应用，帮助您实现应用性能的可观测性。

---

## 👾 Features

- **分布式追踪**
    - 跨服务调用链路追踪，自动关联上下游服务
    - 支持 HTTP、RPC 等多种协议的上下文传播
    - 灵活的采样策略：百分比采样、错误强制采样
    - 异步 Span 上报，对业务无性能影响
    - 支持自定义 Span 属性扩展

- **日志增强**
    - 与 Zap 日志框架的无缝集成
    - 自动注入调用链路上下文（TraceID、ChainID）
    - 支持结构化日志和自定义字段
    - 基于内存池的高性能日志处理
    - 支持日志级别过滤和错误日志强制上报

- **高可用设计**
    - 基于 Kafka 的可靠异步传输
    - Protocol Buffers 高效序列化
    - 自适应限流保护，防止系统过载
    - 优雅的降级机制和空实现支持
    - 支持多集群和多数据中心配置

- **易用性**
    - 简单的 SDK 初始化和配置方式
    - 支持环境变量和命令行参数配置
    - 提供优雅的接口封装
    - 完善的单元测试和基准测试
    - 详细的使用文档和示例

---

## 📁 Project Structure

```sh
└── ht-apm/
    ├── apm.go
    ├── apmcore
    │   ├── adaptive_rate_limiter.go
    │   ├── adaptive_rate_limiter_test.go
    │   ├── apmcore.go
    │   ├── config.go
    │   ├── config_test.go
    │   ├── constant.go
    │   ├── default_configs.go
    │   ├── mode.go
    │   ├── util.go
    │   └── util_test.go
    ├── apmzap
    │   ├── apmzap.go
    │   ├── entry_adapter.go
    │   ├── kafka_writer.go
    │   ├── noop_writer.go
    │   ├── writer.go
    │   └── zapcore_decorator.go
    ├── banner.go
    ├── doc
    │   └── img_1.png
    ├── go.mod
    ├── go.sum
    ├── internal
    │   └── log
    ├── log
    │   ├── config.go
    │   ├── fast_logger.go
    │   ├── log.go
    │   ├── log_test.go
    │   ├── logger.go
    │   ├── logger_interface.go
    │   ├── options.go
    │   └── utils.go
    ├── logentrypb
    │   ├── logentry.pb.go
    │   └── logentry.proto
    ├── trace
    │   ├── constant.go
    │   ├── context.go
    │   ├── header.go
    │   ├── kafka_reporter.go
    │   ├── noop_reporter.go
    │   ├── options.go
    │   ├── writer.go
    │   ├── span.go
    │   ├── spanx.go
    │   ├── trace.go
    │   └── tracer.go
    └── version.go
```

### 📂 Project Index

<details open>
	<summary><b><code>HT-APM/</code></b></summary>
	<details> <!-- __root__ Submodule -->
		<summary><b>__root__</b></summary>
		<blockquote>
			<table>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/go.mod'>go.mod</a></b></td>
				<td>Go模块定义文件，指定项目依赖及其版本</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/version.go'>version.go</a></b></td>
				<td>包含APM系统的版本信息和构建详情</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/go.sum'>go.sum</a></b></td>
				<td>依赖校验文件，确保依赖完整性</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/apm.go'>apm.go</a></b></td>
				<td>APM系统的主入口，提供系统初始化和设置功能</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/banner.go'>banner.go</a></b></td>
				<td>包含启动标语和版本显示功能</td>
			</tr>
			</table>
		</blockquote>
	</details>
	<details> <!-- apmzap Submodule -->
		<summary><b>apmzap</b></summary>
		<blockquote>
			<table>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/apmzap/writer.go'>writer.go</a></b></td>
				<td>定义日志写入器接口和通用写入器功能</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/apmzap/noop_writer.go'>noop_writer.go</a></b></td>
				<td>用于测试场景的空操作写入器实现</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/apmzap/entry_adapter.go'>entry_adapter.go</a></b></td>
				<td>日志条目适配器，用于处理和转发日志</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/apmzap/kafka_writer.go'>kafka_writer.go</a></b></td>
				<td>Kafka日志写入器实现，用于发送日志到Kafka</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/apmzap/apmzap.go'>apmzap.go</a></b></td>
				<td>与Zap日志框架的集成和核心日志功能</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/apmzap/zapcore_decorator.go'>zapcore_decorator.go</a></b></td>
				<td>Zap核心装饰器，为日志添加APM功能</td>
			</tr>
			</table>
		</blockquote>
	</details>
	<details> <!-- trace Submodule -->
		<summary><b>trace</b></summary>
		<blockquote>
			<table>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/trace/context.go'>context.go</a></b></td>
				<td>分布式追踪的上下文管理</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/trace/reporter.go'>reporter.go</a></b></td>
				<td>追踪报告器接口和基础实现</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/trace/header.go'>header.go</a></b></td>
				<td>HTTP头部管理，用于追踪上下文传播</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/trace/spanx.go'>spanx.go</a></b></td>
				<td>扩展的追踪范围功能</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/trace/options.go'>options.go</a></b></td>
				<td>追踪范围和报告器的配置选项</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/trace/noop_reporter.go'>noop_reporter.go</a></b></td>
				<td>用于测试和开发的空操作报告器</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/trace/tracer.go'>tracer.go</a></b></td>
				<td>核心追踪功能和追踪器实现</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/trace/constant.go'>constant.go</a></b></td>
				<td>追踪系统使用的常量定义</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/trace/kafka_reporter.go'>kafka_reporter.go</a></b></td>
				<td>Kafka追踪报告器实现，用于发送追踪数据到Kafka</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/trace/trace.go'>trace.go</a></b></td>
				<td>基础追踪类型和初始化逻辑</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/trace/span.go'>span.go</a></b></td>
				<td>用于跟踪单个操作的追踪范围实现</td>
			</tr>
			</table>
		</blockquote>
	</details>
	<details> <!-- log Submodule -->
		<summary><b>log</b></summary>
		<blockquote>
			<table>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/log/fast_logger.go'>fast_logger.go</a></b></td>
				<td>经过性能优化的高速日志记录器实现</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/log/logger_interface.go'>logger_interface.go</a></b></td>
				<td>所有日志记录器实现的通用接口</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/log/config.go'>config.go</a></b></td>
				<td>日志系统的配置结构和处理</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/log/logger.go'>logger.go</a></b></td>
				<td>具有完整功能的标准日志记录器实现</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/log/log.go'>log.go</a></b></td>
				<td>核心日志功能和初始化</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/log/options.go'>options.go</a></b></td>
				<td>日志记录器自定义配置选项</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/log/utils.go'>utils.go</a></b></td>
				<td>日志操作的工具函数</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/log/log_test.go'>log_test.go</a></b></td>
				<td>日志功能的测试套件</td>
			</tr>
			</table>
		</blockquote>
	</details>
	<details> <!-- apmcore Submodule -->
		<summary><b>apmcore</b></summary>
		<blockquote>
			<table>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/apmcore/mode.go'>mode.go</a></b></td>
				<td>运行模式定义和管理（普通/空操作）</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/apmcore/util.go'>util.go</a></b></td>
				<td>APM系统通用工具函数</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/apmcore/config.go'>config.go</a></b></td>
				<td>核心配置结构和处理</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/apmcore/constant.go'>constant.go</a></b></td>
				<td>APM系统使用的核心常量</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/apmcore/adaptive_rate_limiter_test.go'>adaptive_rate_limiter_test.go</a></b></td>
				<td>自适应限流功能的测试</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/apmcore/util_test.go'>util_test.go</a></b></td>
				<td>核心工具函数的测试</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/apmcore/apmcore.go'>apmcore.go</a></b></td>
				<td>APM核心功能和初始化</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/apmcore/adaptive_rate_limiter.go'>adaptive_rate_limiter.go</a></b></td>
				<td>性能控制的自适应限流实现</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/apmcore/config_test.go'>config_test.go</a></b></td>
				<td>配置处理的测试</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/apmcore/default_configs.go'>default_configs.go</a></b></td>
				<td>不同环境的默认配置值</td>
			</tr>
			</table>
		</blockquote>
	</details>
	<details> <!-- internal Submodule -->
		<summary><b>internal</b></summary>
		<blockquote>
			<details>
				<summary><b>log</b></summary>
				<blockquote>
					<table>
					<tr>
						<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/internal/log/log.go'>log.go</a></b></td>
						<td>APM系统内部日志工具</td>
					</tr>
					<tr>
						<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/internal/log/log_test.go'>log_test.go</a></b></td>
						<td>内部日志功能的测试</td>
					</tr>
					</table>
				</blockquote>
			</details>
		</blockquote>
	</details>
	<details> <!-- logentrypb Submodule -->
		<summary><b>logentrypb</b></summary>
		<blockquote>
			<table>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/logentrypb/logentry.pb.go'>logentry.pb.go</a></b></td>
				<td>日志条目定义的Protocol Buffers生成代码</td>
			</tr>
			<tr>
				<td><b><a href='http://gitlab.htzq.htsc.com.cn/pub/ht-apm/blob/master/logentrypb/logentry.proto'>logentry.proto</a></b></td>
				<td>日志条目数据结构的Protocol Buffers模式定义</td>
			</tr>
			</table>
		</blockquote>
	</details>
</details>

---

## 🚀 Getting Started

### ☑️ Prerequisites

Before getting started with ht-apm, ensure your runtime environment meets the following requirements:

- **Programming Language:** Go
- **Package Manager:** Go modules

### ⚙️ Installation

Install ht-apm using one of the following methods:

**Build from source:**

1. Clone the ht-apm repository:

```sh
❯ git clone http://gitlab.htzq.htsc.com.cn/pub/ht-apm
```

2. Navigate to the project directory:

```sh
❯ cd ht-apm
```

3. Install the project dependencies:

**Using `go modules`**
&nbsp; [<img align="center" src="https://img.shields.io/badge/Go-00ADD8.svg?style={badge_style}&logo=go&logoColor=white" />](https://golang.org/)

```sh
❯ go build
```

### 🤖 Usage

Run ht-apm using the following command:
**Using `go modules`**
&nbsp; [<img align="center" src="https://img.shields.io/badge/Go-00ADD8.svg?style={badge_style}&logo=go&logoColor=white" />](https://golang.org/)

```sh
❯ go run {entrypoint}
```

### 🧪 Testing

Run the test suite using the following command:
**Using `go modules`**
&nbsp; [<img align="center" src="https://img.shields.io/badge/Go-00ADD8.svg?style={badge_style}&logo=go&logoColor=white" />](https://golang.org/)

```sh
❯ go test ./...
```

---

## 📌 Project Roadmap

- [X] **`Task 1`**: <strike>Implement feature one.</strike>
- [ ] **`Task 2`**: Implement feature two.
- [ ] **`Task 3`**: Implement feature three.

---

## 🎗 License

本项目为华泰证券内部项目，版权所有。未经授权，禁止对外分享和使用。

---

## 🙌 Acknowledgments

感谢以下开源项目和内部组件的支持：

- **日志相关**
    - [zap](https://github.com/uber-go/zap) - 高性能日志库
    - [lumberjack](https://github.com/natefinch/lumberjack) - 日志切割组件

- **消息队列**
    - [kafka-go](https://github.com/segmentio/kafka-go) - Kafka 客户端

- **序列化**
    - [Protocol Buffers](https://developers.google.com/protocol-buffers) - 高效的序列化协议

- **工具库**
    - [uuid](https://github.com/google/uuid) - UUID 生成

- **内部依赖**
    - Apollo 配置中心
    - 华泰 Kafka 集群
    - 监控平台

特别感谢所有为本项目做出贡献的团队成员。

---

## 使用退出钩子保证数据上报完整性

当应用调用`os.Exit(-1)`或者收到操作系统信号（SIGTERM、SIGINT、SIGHUP）退出前，可以确保所有已采集但尚未上报的APM数据能够被完整发送，避免数据丢失。

### 自动注册（推荐）

在初始化SDK时，会自动注册退出钩子，不需要额外操作：

```go
import "gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/apm"

func main() {
    apm.Init() // 会自动注册退出钩子
    // ...
}
```

### 手动刷新（针对os.Exit的场景）

由于Go语言的限制，`os.Exit()`调用无法被拦截。如果应用中直接调用了`os.Exit()`，需要在退出前手动调用刷新函数：

```go
import (
    "os"
    "gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/apm"
)

func someFunction() {
    // 发生错误，需要退出程序
    if err != nil {
        // 先刷新APM数据
        apm.FlushApmData()
        // 然后退出程序
        os.Exit(-1)
    }
}
```

### 注册自定义TracerProvider

如果您实现了自己的TracerProvider，可以将其注册到全局管理表，以确保程序退出时也能正确刷新：

```go
import (
    "gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace"
    "gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/api"
)

func InitCustomTracer() {
    // 创建自定义的TracerProvider
    myProvider := NewCustomTracerProvider()
    
    // 注册到全局管理表，确保程序退出时能被自动刷新
    trace.RegisterTracerProvider(myProvider)
    
    // 如果需要，也可以在不再使用时移除注册
    // trace.UnregisterTracerProvider(myProvider)
}
```

### 处理超时

默认情况下，刷新操作会有5秒的超时时间，以避免在网络问题时阻塞程序退出。超时后程序会继续退出流程，可能会丢失部分数据。

### 工作原理

退出钩子机制基于以下流程工作：

1. SDK初始化时自动注册信号处理器，监听系统终止信号
2. 当收到终止信号或应用调用`FlushApmData()`时，触发数据刷新流程
3. 系统会并行处理以下数据：
    - 收集所有已注册的TracerProvider（包括默认、开发模式和自定义的Provider）
    - 收集所有已注册的Logger（包括默认和自定义的Logger）
4. 并行调用每个Provider的`ForceFlush`和`Shutdown`方法，确保所有缓冲数据被发送
5. 并行调用每个Logger的`Sync`方法，确保所有缓冲日志被写入
6. 设置超时保护，避免在网络问题时无限阻塞

注意：为了确保最佳性能，只有在程序退出前才会执行强制刷新操作，正常情况下依靠批处理器定时发送数据。

### 自定义日志刷新

如果您实现了自己的日志系统，也可以将其注册到全局管理器，确保程序退出时日志能被正确刷新：

```go
import "gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log"

// 自定义实现Sync方法的类型
type CustomLogger struct {
    // ...
}

func (l *CustomLogger) Sync() error {
    // 实现日志刷新逻辑
    return nil
}

// 将自定义Logger注册到全局管理表
log.RegisterLogFlusher(customLogger)
```
