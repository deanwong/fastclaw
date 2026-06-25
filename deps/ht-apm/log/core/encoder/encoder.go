package encoder

import (
	"sync"

	"go.uber.org/zap/buffer"
	"go.uber.org/zap/zapcore"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/log/core/conf"
)

var (
	// 编码器对象池
	encoderPool = sync.Pool{
		New: func() interface{} {
			return zapcore.NewJSONEncoder(conf.DefaultEncoderConfig)
		},
	}

	// 缓冲区对象池
	bufferPool = buffer.NewPool()
)

// GetEncoder 从对象池获取一个JSON编码器
func GetEncoder() zapcore.Encoder {
	return encoderPool.Get().(zapcore.Encoder)
}

// PutEncoder 将编码器放回对象池
func PutEncoder(enc zapcore.Encoder) {
	encoderPool.Put(enc)
}

// GetBuffer 从对象池获取一个缓冲区
func GetBuffer() *buffer.Buffer {
	return bufferPool.Get()
}

// EncodeLogEntry 使用标准编码器编码日志条目
// 这是一个全局工具方法，替代原来的stringEncoder.EncodeEntry
// 注意：调用者负责在使用完后调用返回的buffer的Free()方法释放资源
func EncodeLogEntry(entry zapcore.Entry, fields []zapcore.Field) (*buffer.Buffer, error) {
	enc := GetEncoder()
	buf, err := enc.EncodeEntry(entry, fields)
	PutEncoder(enc)
	return buf, err
}

// EncodeLogEntryToString 编码日志条目并返回字符串内容
// 此函数会在内部管理缓冲区的生命周期，调用者无需关心缓冲区的释放
func EncodeLogEntryToString(entry zapcore.Entry, fields []zapcore.Field) (string, error) {
	enc := GetEncoder()
	buf, err := enc.EncodeEntry(entry, fields)
	PutEncoder(enc)

	if err != nil {
		return "", err
	}

	// 获取字符串内容
	content := buf.String()
	// 释放缓冲区
	buf.Free()

	return content, nil
}
