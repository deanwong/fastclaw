package writer

import (
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core/api"
	pb "gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/proto"
)

// NoopWriter 空写入器实现，用于禁用日志上报
type NoopWriter struct{}

func (w *NoopWriter) WriteLogs(entries []*pb.Entry) error {
	return nil
}

// Write 实现 Writer 接口
func (w *NoopWriter) Write(entry *pb.Entry) error {
	return nil
}

// Close 实现 Writer 接口
func (w *NoopWriter) Close() error {
	return nil
}

// NewNoopWriter 创建一个空写入器
func NewNoopWriter() api.Writer {
	return &NoopWriter{}
}
