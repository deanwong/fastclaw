package core

import (
	"go.uber.org/zap/zapcore"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core/api"
	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core/model"
)

// Core 实现 zapcore.Core 接口，包装原始的 Core 并添加日志处理功能
type Core struct {
	zapcore.Core
	entryHandler api.EntryHandler[*model.LogMessage]
}

// NewCore 创建新的 Core 实例
func NewCore(core zapcore.Core, handler api.EntryHandler[*model.LogMessage]) *Core {
	return &Core{
		Core:         core,
		entryHandler: handler,
	}
}

// With 添加字段时创建新的 Core
func (c *Core) With(fields []zapcore.Field) zapcore.Core {
	return &Core{
		Core:         c.Core.With(fields),
		entryHandler: c.entryHandler,
	}
}

// Check 实现 zapcore.Core 接口
func (c *Core) Check(entry zapcore.Entry, ce *zapcore.CheckedEntry) *zapcore.CheckedEntry {
	if c.Enabled(entry.Level) {
		return ce.AddCore(entry, c)
	}
	return ce
}

// Write 实现 zapcore.Core 接口，处理日志写入
func (c *Core) Write(entry zapcore.Entry, fields []zapcore.Field) error {
	// 异步处理日志上报
	if err := c.entryHandler.Handle(&model.LogMessage{
		Entry:  entry,
		Fields: fields,
	}); err != nil {

	}
	return c.Core.Write(entry, fields)
}

// Sync 实现 zapcore.Core 接口
func (c *Core) Sync() error {
	if err := c.entryHandler.Flush(); err != nil {
		return err
	}
	return c.Core.Sync()
}
