package encoder

import (
	"fmt"
	"math"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func TestStringEncoder_EncodeEntry(t *testing.T) {
	tests := []struct {
		name   string
		entry  zapcore.Entry
		fields []zapcore.Field
	}{
		{
			name: "基本消息测试",
			entry: zapcore.Entry{
				Level:      zapcore.InfoLevel,
				Time:       time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC),
				LoggerName: "test",
				Message:    "这是一条测试消息",
				Caller: zapcore.EntryCaller{
					Defined:  true,
					File:     "/path/to/file.go",
					Line:     100,
					Function: "TestFunc",
				},
			},
			fields: []zapcore.Field{
				zap.String("key1", "value1"),
				zap.Int("key2", 123),
			},
		},
		{
			name: "包含堆栈信息的消息",
			entry: zapcore.Entry{
				Level:      zapcore.ErrorLevel,
				Time:       time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC),
				LoggerName: "test",
				Message:    "发生错误",
				Stack:      "goroutine 1 [running]:\nmain.main()\n\t/main.go:10",
				Caller: zapcore.EntryCaller{
					Defined:  true,
					File:     "/path/to/file.go",
					Line:     200,
					Function: "ErrorFunc",
				},
			},
			fields: []zapcore.Field{
				zap.String("error", "database connection failed"),
			},
		},
		{
			name: "特殊字符测试",
			entry: zapcore.Entry{
				Level:      zapcore.WarnLevel,
				Time:       time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC),
				LoggerName: "test",
				Message:    "包含特殊字符: \n\t\"引号\" \\反斜杠\\",
				Caller: zapcore.EntryCaller{
					Defined:  true,
					File:     "/path/to/file.go",
					Line:     300,
					Function: "SpecialFunc",
				},
			},
			fields: nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			enc := getStringEncoder()
			buf, err := enc.EncodeEntry(tt.entry, tt.fields)
			if err != nil {
				t.Errorf("Failed to encode entry: %v", err)
			} else {
				fmt.Printf("\n=== %s ===\n%s\n", tt.name, buf.String())
			}
			putStringEncoder(enc)
		})
	}
}

func TestStringEncoder_AppendTypes(t *testing.T) {
	tests := []struct {
		name  string
		setup func(*stringEncoder)
	}{
		{
			name: "基本类型",
			setup: func(enc *stringEncoder) {
				enc.AppendBool(true)
				enc.AppendByte(' ')
				enc.AppendString("hello")
				enc.AppendByte(' ')
				enc.AppendInt(123)
				enc.AppendByte(' ')
				enc.AppendFloat64(3.14)
			},
		},
		{
			name: "复杂类型",
			setup: func(enc *stringEncoder) {
				enc.AppendComplex128(1 + 2i)
				enc.AppendByte(' ')
				enc.AppendDuration(time.Hour)
				enc.AppendByte(' ')
				enc.AppendTime(time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC))
			},
		},
		{
			name: "特殊值",
			setup: func(enc *stringEncoder) {
				enc.AppendInterface(nil)
				enc.AppendByte(' ')
				enc.AppendInterface([]string{"a", "b"})
				enc.AppendByte(' ')
				enc.AppendFloat64(math.NaN())
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			enc := getStringEncoder()
			if enc.buf.Len() > 0 {
				enc.buf.Reset()
			}
			tt.setup(enc)
			fmt.Printf("\n=== %s ===\n%s\n", tt.name, enc.buf.String())
			putStringEncoder(enc)
		})
	}
}

// 添加性能测试
func BenchmarkStringEncoder_EncodeEntry(b *testing.B) {
	entry := zapcore.Entry{
		Level:      zapcore.InfoLevel,
		Time:       time.Now(),
		LoggerName: "benchmark",
		Message:    "这是一条性能测试消息",
		Caller: zapcore.EntryCaller{
			Defined:  true,
			File:     "/path/to/file.go",
			Line:     100,
			Function: "BenchFunc",
		},
	}
	fields := []zapcore.Field{
		zap.String("key1", "value1"),
		zap.Int("key2", 123),
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		enc := getStringEncoder()
		buf, _ := enc.EncodeEntry(entry, fields)
		_ = buf.String()
		putStringEncoder(enc)
	}
}
