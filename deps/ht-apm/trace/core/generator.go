package core

import (
	"fmt"
	"math/rand"
	"time"

	"github.com/google/uuid"

	"gitlab.htzq.htsc.com.cn/pub/ht-apm/v2/common/tracecontext"
)

// 初始化设置默认的TraceID生成器
func init() {
	tracecontext.GenerateTraceID = GenerateUUID
}

// GenerateUUID 使用UUID生成TraceID
func GenerateUUID() string {
	return uuid.New().String()
}

func GenerateTimestampAndRandom() string {
	return fmt.Sprintf("%d-%d", time.Now().UnixNano(), rand.Int63())
}

// SetTraceIDGenerator 设置自定义的TraceID生成器
func SetTraceIDGenerator(generator func() string) {
	tracecontext.GenerateTraceID = generator
}
