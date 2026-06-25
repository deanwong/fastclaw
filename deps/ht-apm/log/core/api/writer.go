package api

import (
	pb "gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/proto"
)

// Writer 定义日志写入器接口
type Writer interface {
	// Write 写入日志条目
	Write(entry *pb.Entry) error

	// WriteLogs 批量写入日志条目
	WriteLogs(entries []*pb.Entry) error

	// Close 关闭写入器
	Close() error
}
