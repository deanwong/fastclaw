package core

import (
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func WrapCore() zap.Option {
	return zap.WrapCore(func(core zapcore.Core) zapcore.Core {
		return NewCore(core, MustNewHandlerChain())
	})
}
