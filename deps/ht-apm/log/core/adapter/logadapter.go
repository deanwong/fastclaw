package adapter

import (
	"fmt"
	"log"
	"strconv"

	"go.uber.org/zap/zapcore"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/apmcore"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/common/tracecontext"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core/api"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core/encoder"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core/model"
	pb "gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/proto"
)

// LogAdapter 负责日志业务的批处理逻辑
type LogAdapter struct {
	sdkConf        *apmcore.SdkConfig
	logReportLevel zapcore.Level
	writer         api.Writer
}

// NewLogAdapter 创建日志适配器
func NewLogAdapter(writer api.Writer, sdkConf *apmcore.SdkConfig, level zapcore.Level) *LogAdapter {
	return &LogAdapter{
		sdkConf:        sdkConf,
		logReportLevel: level,
		writer:         writer,
	}
}

// Write 批量写入日志
func (a *LogAdapter) Write(messages []*model.LogMessage) error {
	var entries []*pb.Entry
	for _, message := range messages {
		if message == nil || message.Entry.Message == "" {
			continue
		}
		if a.logReportLevel > message.Entry.Level {
			continue
		}
		entry, err := a.buildEntry(message)
		if err != nil {
			log.Printf("failed to build entry: %v\n", err)
			continue
		}
		entries = append(entries, entry)
	}
	if len(entries) > 0 {
		return a.writer.WriteLogs(entries)
	}
	return nil
}

// buildEntry 构造 pb.Entry
func (a *LogAdapter) buildEntry(msg *model.LogMessage) (*pb.Entry, error) {
	var fs []zapcore.Field
	var traceID, chainID, spanID string

	for _, field := range msg.Fields {
		if field.Key == tracecontext.Key().String() && field.Type == zapcore.ObjectMarshalerType {
			if ti, ok := field.Interface.(*tracecontext.TraceContext); ok {
				traceID = ti.TraceID
				chainID = ti.ChainID
				spanID = ti.SpanID
			}
		} else {
			fs = append(fs, field)
		}
	}

	logContent, err := encoder.EncodeLogEntryToString(msg.Entry, fs)
	if err != nil {
		return nil, fmt.Errorf("failed to encode log entry: %v", err)
	}

	tagInfos := model.GetTagInfos()
	if len(spanID) > 0 {
		tagInfos = append(tagInfos, &pb.TagInfo{
			TagKey:   apmcore.Ptr(apmcore.SpanIdKey),
			TagValue: apmcore.Ptr(spanID),
		})
	}

	pbEntry := &pb.Entry{
		Sysno:        &a.sdkConf.Sysno,
		Host:         apmcore.Ptr(apmcore.GetLocalIP().String()),
		LogTime:      apmcore.Ptr(msg.Entry.Time.UnixMilli()),
		LogLevel:     apmcore.Ptr(pb.LogLevel(msg.Entry.Level + 2)),
		ClassPackage: apmcore.Ptr(msg.Entry.Caller.TrimmedPath()),
		LogContent:   apmcore.Ptr(logContent),
		MethodName:   &msg.Entry.Caller.Function,
		LineNumber:   apmcore.Ptr(strconv.Itoa(msg.Entry.Caller.Line)),
		TraceId:      &traceID,
		ChainId:      &chainID,
		PathName:     &msg.Entry.Caller.File,
		TagInfo:      tagInfos,
	}
	return pbEntry, nil
}
