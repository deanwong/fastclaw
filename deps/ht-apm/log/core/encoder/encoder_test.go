package encoder

import (
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func TestEncodeLogEntry(t *testing.T) {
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
			buf, err := EncodeLogEntry(tt.entry, tt.fields)
			if err != nil {
				t.Errorf("EncodeLogEntry() error = %v", err)
				return
			}
			if buf == nil {
				t.Error("EncodeLogEntry() returned nil buffer")
				return
			}
			if buf.Len() == 0 {
				t.Error("EncodeLogEntry() returned empty buffer")
				return
			}
			t.Logf("Encoded log: %s", buf.String())

			// 释放缓冲区
			buf.Free()
		})
	}
}

func TestEncodeLogEntryToString(t *testing.T) {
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
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			content, err := EncodeLogEntryToString(tt.entry, tt.fields)
			if err != nil {
				t.Errorf("EncodeLogEntryToString() error = %v", err)
				return
			}
			if content == "" {
				t.Error("EncodeLogEntryToString() returned empty string")
				return
			}
			t.Logf("Encoded log: %s", content)
		})
	}
}

func BenchmarkEncodeLogEntry(b *testing.B) {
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
		buf, _ := EncodeLogEntry(entry, fields)
		_ = buf.String()
		buf.Free() // 确保释放缓冲区
	}
}

func BenchmarkEncodeLogEntryToString(b *testing.B) {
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
		_, _ = EncodeLogEntryToString(entry, fields)
	}
}
