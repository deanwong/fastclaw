package model

import (
	"runtime"
	"sync"

	"go.uber.org/zap/zapcore"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/apmcore"
	pb "gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/proto"
)

// LogMessage 表示一条日志消息
type LogMessage struct {
	Entry      zapcore.Entry
	Fields     []zapcore.Field
	RetryCount int
}

var (
	entryPool = sync.Pool{
		New: func() interface{} {
			return &pb.Entry{
				TagInfo: make([]*pb.TagInfo, len(tagKeys)),
			}
		},
	}
	tagKeys = []string{
		"sdk_version",
		"app_version",
		"go_version",
		"app_no",
		"app_name",
	}
	tagInfos     []*pb.TagInfo
	tagInfosOnce sync.Once
)

// initTagInfos 初始化通用标签信息
func initTagInfos() []*pb.TagInfo {
	tagValues := []string{
		apmcore.GetSdkVersion(),
		apmcore.GetAppVersion(),
		runtime.Version(),
		apmcore.GetAppNo(),
		apmcore.GetAppName(),
	}
	tagInfos := make([]*pb.TagInfo, len(tagKeys))
	for i := range tagKeys {
		tagInfos[i] = &pb.TagInfo{
			TagKey:   &tagKeys[i],
			TagValue: &tagValues[i],
		}
	}
	return tagInfos
}

// GetTagInfos 获取标签信息
func GetTagInfos() []*pb.TagInfo {
	tagInfosOnce.Do(func() {
		tagInfos = initTagInfos()
	})
	return tagInfos
}

// GetEntryFromPool 从对象池获取Entry对象
func GetEntryFromPool() *pb.Entry {
	return entryPool.Get().(*pb.Entry)
}

// PutEntryToPool 将Entry对象放回对象池
func PutEntryToPool(entry *pb.Entry) {
	resetEntry(entry)
	entryPool.Put(entry)
}

// resetEntry 重置Entry对象的字段
func resetEntry(entry *pb.Entry) {
	entry.Sysno = nil
	entry.Host = nil
	entry.LogTime = nil
	entry.LogLevel = nil
	entry.ClassPackage = nil
	entry.LogContent = nil
	entry.MethodName = nil
	entry.LineNumber = nil
	entry.TraceId = nil
	entry.ChainId = nil
	entry.PathName = nil
}
