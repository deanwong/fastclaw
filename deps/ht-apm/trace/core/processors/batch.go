package processors

import (
	"context"
	"sync"
	"time"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/tools"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/api"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/core"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/trace/model"
)

// 确保 batchSpanProcessor 实现了 api.SpanProcessor 接口
var _ api.SpanProcessor = (*batchSpanProcessor)(nil)

// batchSpanProcessor 实现了批处理Span的处理器
type batchSpanProcessor struct {
	mu            sync.Mutex
	exporter      api.SpanExporter
	batchSize     int
	scheduleDelay time.Duration
	maxBatchSize  int
	buffer        *tools.RingBuffer[model.SpanData]
	done          chan struct{}
	timer         *time.Timer
	stopped       bool
}

// 默认配置
const (
	defaultMaxQueueSize  = 20480
	defaultBatchSize     = 128
	defaultScheduleDelay = 2 * time.Second
	defaultMaxBatchSize  = 128
)

// NewBatchSpanProcessor 创建一个新的批处理Span处理器
func NewBatchSpanProcessor(exporter api.SpanExporter, options ...api.BatchProcessorOption) api.SpanProcessor {
	config := &api.BatchProcessorConfig{
		MaxQueueSize:       defaultMaxQueueSize,
		BatchSize:          defaultBatchSize,
		ScheduleDelay:      int(defaultScheduleDelay / time.Millisecond),
		MaxExportBatchSize: defaultMaxBatchSize,
		Exporter:           exporter,
	}

	// 应用选项
	for _, option := range options {
		option(config)
	}

	bsp := &batchSpanProcessor{
		exporter:      config.Exporter,
		batchSize:     config.BatchSize,
		scheduleDelay: time.Duration(config.ScheduleDelay) * time.Millisecond,
		maxBatchSize:  config.MaxExportBatchSize,
		buffer:        tools.NewRingBuffer[model.SpanData](config.MaxQueueSize),
		done:          make(chan struct{}),
	}

	// 启动定时导出
	bsp.timer = time.NewTimer(bsp.scheduleDelay)
	go bsp.worker()

	return bsp
}

// OnStart 处理Span开始事件
func (bsp *batchSpanProcessor) OnStart(span api.Span) {
	// 批处理器在Span开始时不做任何操作
}

// OnEnd 处理Span结束事件
func (bsp *batchSpanProcessor) OnEnd(span api.Span) {
	// 尝试从Span获取SpanData
	if provider, ok := span.(core.SpanDataProvider); ok {
		data := provider.SpanData()
		// 确保必填字段都已填充
		if isValidSpanData(data) {
			bsp.addSpan(data)
		}
	}
}

// isValidSpanData 检查SpanData是否有效
func isValidSpanData(data model.SpanData) bool {
	// 检查必填字段
	if data.TraceID == "" || data.ChainID == "" {
		return false
	}

	// 检查开始和结束时间
	if data.StartTime == 0 || data.EndTime == 0 {
		return false
	}

	// 确保至少有消费者或提供者主机信息
	if data.ConsumerHost == "" && data.ProviderHost == "" {
		return false
	}

	return true
}

// addSpan 将Span添加到队列
func (bsp *batchSpanProcessor) addSpan(spanData model.SpanData) {
	if bsp.stopped {
		return
	}

	// 写入Span到环形缓冲区
	count := bsp.buffer.Write(spanData)

	bsp.mu.Lock()
	defer bsp.mu.Unlock()
	if count >= bsp.batchSize {

		if !bsp.timer.Stop() {
			select {
			case <-bsp.timer.C:
			default:
			}
		}
		bsp.timer.Reset(0) // 立即触发导出
	}
}

// worker 处理buffer中的Span
func (bsp *batchSpanProcessor) worker() {
	for {
		select {
		case <-bsp.timer.C:
			// 导出Span
			bsp.exportSpans()
			// 重置定时器
			bsp.timer.Reset(bsp.scheduleDelay)
		case <-bsp.done:
			// 处理器已关闭
			return
		}
	}
}

// exportSpans 导出Span
func (bsp *batchSpanProcessor) exportSpans() {
	// 读取要导出的Span
	spans := bsp.buffer.Read(bsp.maxBatchSize)
	if len(spans) == 0 {
		return
	}

	// 执行导出
	err := bsp.exporter.ExportSpans(context.Background(), spans)
	if err != nil {
	}
}

// ForceFlush 强制刷新所有待处理的Span
func (bsp *batchSpanProcessor) ForceFlush(ctx context.Context) error {
	// 读取所有待导出的Span
	spans := bsp.buffer.ReadAll()
	if len(spans) == 0 {
		return nil
	}

	// 执行导出
	return bsp.exporter.ExportSpans(ctx, spans)
}

// Shutdown 关闭处理器
func (bsp *batchSpanProcessor) Shutdown(ctx context.Context) error {
	bsp.mu.Lock()

	// 处理器已停止
	if bsp.stopped {
		bsp.mu.Unlock()
		return nil
	}

	// 标记为已停止
	bsp.stopped = true

	// 停止定时器
	if bsp.timer != nil {
		if !bsp.timer.Stop() {
			select {
			case <-bsp.timer.C:
			default:
			}
		}
	}

	// 关闭通道
	close(bsp.done)

	bsp.mu.Unlock()

	// 关闭导出器
	return bsp.exporter.Shutdown(ctx)
}
