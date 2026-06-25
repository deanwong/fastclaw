package exporters

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/api"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/model"
)

// 确保 ConsoleExporter 实现了 api.SpanExporter 接口
var _ api.SpanExporter = (*ConsoleExporter)(nil)

// ConsoleExporter 是一个将Span导出到控制台的导出器
type ConsoleExporter struct {
	mu     sync.Mutex
	writer *os.File
	pretty bool
	closed bool
}

// ConsoleExporterOption 定义了配置ConsoleExporter的函数类型
type ConsoleExporterOption func(*ConsoleExporter)

// WithPrettyPrint 设置是否美化输出
func WithPrettyPrint(pretty bool) ConsoleExporterOption {
	return func(e *ConsoleExporter) {
		e.pretty = pretty
	}
}

// WithWriter 设置输出写入器
func WithWriter(writer *os.File) ConsoleExporterOption {
	return func(e *ConsoleExporter) {
		e.writer = writer
	}
}

// NewConsoleExporter 创建一个新的控制台导出器
func NewConsoleExporter(options ...ConsoleExporterOption) *ConsoleExporter {
	exporter := &ConsoleExporter{
		writer: os.Stdout,
		pretty: true,
	}

	// 应用选项
	for _, option := range options {
		option(exporter)
	}

	return exporter
}

// ExportSpans 导出多个Span数据到控制台
func (e *ConsoleExporter) ExportSpans(ctx context.Context, spans []model.SpanData) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	if e.closed {
		return nil
	}

	for _, span := range spans {
		var data []byte
		var err error

		if e.pretty {
			data, err = json.MarshalIndent(span, "", "  ")
		} else {
			data, err = json.Marshal(span)
		}

		if err != nil {
			continue
		}

		_, err = fmt.Fprintln(e.writer, string(data))
		if err != nil {
			return err
		}
	}

	return nil
}

// Shutdown 关闭导出器
func (e *ConsoleExporter) Shutdown(ctx context.Context) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	e.closed = true
	return nil
}
