package apmcore

import (
	"bytes"
	"math/rand"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

func Ptr[T any](v T) *T {
	return &v
}

// GenerateRangeNum 生成随机数
func GenerateRangeNum(min, max int) int {
	rand.Seed(time.Now().Unix())
	randNum := rand.Intn(max-min) + min
	return randNum
}

// GetArgIgnoreCase 从命令行参数中获取值（不区分大小写）
func GetArgIgnoreCase(paramName string) string {
	paramNameLower := strings.ToLower(paramName)
	for _, arg := range os.Args[1:] {
		argLower := strings.ToLower(arg)
		if strings.HasPrefix(argLower, "--"+paramNameLower+"=") {
			parts := strings.SplitN(arg, "=", 2)
			if len(parts) == 2 {
				return parts[1]
			}
		}
	}
	return ""
}

// GetEnvIgnoreCase 从环境变量中获取值（不区分大小写）
func GetEnvIgnoreCase(paramName string) string {
	paramNameLower := strings.ToLower(paramName)
	for _, env := range os.Environ() {
		envLower := strings.ToLower(env)
		if strings.HasPrefix(envLower, paramNameLower+"=") {
			parts := strings.SplitN(env, "=", 2)
			if len(parts) == 2 {
				return parts[1]
			}
		}
	}
	return ""
}

// GetArgsOrEnvIgnoreCase 获取配置值（不区分大小写）
// 优先从命令行参数获取，其次从环境变量获取
func GetArgsOrEnvIgnoreCase(paramName string) string {
	if value := GetArgIgnoreCase(paramName); value != "" {
		return value
	}
	return GetEnvIgnoreCase(paramName)
}

// GetArg 从命令行参数中获取值（大小写敏感）
func GetArg(paramName string) string {
	for _, arg := range os.Args[1:] {
		if strings.HasPrefix(arg, "--"+paramName+"=") {
			parts := strings.SplitN(arg, "=", 2)
			if len(parts) == 2 {
				return parts[1]
			}
		}
	}
	return ""
}

// GetEnv 从环境变量中获取值（大小写敏感）
func GetEnv(paramName string) string {
	return os.Getenv(paramName)
}

// GetArgsOrEnv 获取配置值（大小写敏感）
// 优先从命令行参数获取，其次从环境变量获取
func GetArgsOrEnv(paramName string) string {
	if value := GetArg(paramName); value != "" {
		return value
	}
	return GetEnv(paramName)
}

func GetGid() (gid uint64) {
	b := make([]byte, 64)
	b = b[:runtime.Stack(b, false)]
	b = bytes.TrimPrefix(b, []byte("goroutine "))
	b = b[:bytes.IndexByte(b, ' ')]
	n, err := strconv.ParseUint(string(b), 10, 64)
	if err != nil {
		panic(err)
	}
	return n
}

// IsTruePointer checks if a pointer to a boolean is not nil and true.
func IsTruePointer(b *bool) bool {
	return b != nil && *b
}

// GetIntPointer returns the value of an int pointer or 0 if nil
func GetIntPointer(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// DefaultString 返回非空字符串或默认值
func DefaultString(value, defaultValue string) string {
	if value == "" {
		return defaultValue
	}
	return value
}
