package apmcore

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"unicode"
)

// KeyFormatter 定义了不同配置来源的key格式转换接口
type KeyFormatter interface {
	// FormatKey 根据配置来源格式化key
	FormatKey(key string, source ConfigSource) string
}

// ConfigSource 配置来源
type ConfigSource int

const (
	SourceStruct ConfigSource = iota // 结构体字段
	SourceEnv                        // 环境变量
	SourceFlag                       // 命令行参数
)

// DefaultKeyFormatter 默认的key格式转换实现
type DefaultKeyFormatter struct {
	EnvPrefix  string // 环境变量前缀
	FlagPrefix string // 命令行参数前缀
}

// FormatKey 根据配置来源格式化key
func (f *DefaultKeyFormatter) FormatKey(key string, source ConfigSource) string {
	switch source {
	case SourceStruct:
		return key // 保持原样，不做任何转换
	case SourceEnv:
		// 转换为下划线格式
		var result []rune
		for i, r := range key {
			if i > 0 && unicode.IsUpper(r) && ((i+1 < len(key) && unicode.IsLower(rune(key[i+1]))) || unicode.IsLower(rune(key[i-1]))) {
				result = append(result, '_')
			}
			result = append(result, unicode.ToUpper(r))
		}

		// 添加前缀
		envKey := string(result)
		if f.EnvPrefix != "" {
			envKey = f.EnvPrefix + "_" + envKey
		}
		return envKey
	case SourceFlag:
		// 转换为中划线格式
		var result []rune
		for i, r := range key {
			if i > 0 && unicode.IsUpper(r) && ((i+1 < len(key) && unicode.IsLower(rune(key[i+1]))) || unicode.IsLower(rune(key[i-1]))) {
				result = append(result, '-')
			}
			result = append(result, unicode.ToLower(r))
		}
		flagKey := string(result)
		if f.FlagPrefix != "" {
			flagKey = strings.ToLower(f.FlagPrefix) + "-" + flagKey
		}
		return flagKey
	default:
		return key
	}
}

// ValueProvider 是一个通用的配置值提供器，它按照以下优先级获取配置值：
// 1. 结构体字段值（如果提供）- 注意：key必须与结构体字段名完全一致（区分大小写）
// 2. 命令行参数 - 会自动转换为小写中划线格式，例如：MyField -> my-field
// 3. 环境变量 - 会自动转换为大写下划线格式，例如：MyField -> MY_FIELD
// 4. 默认值
type ValueProvider struct {
	structValue any // 保持 any (interface{}) 以保持通用性，但内部实现应该有类型检查
	formatter   KeyFormatter
}

// NewValueProvider 创建一个新的值提供器
func NewValueProvider(structValue interface{}, opts ...Option) *ValueProvider {
	p := &ValueProvider{
		structValue: structValue,
		formatter:   &DefaultKeyFormatter{EnvPrefix: "HTAPM", FlagPrefix: "htapm"},
	}

	for _, opt := range opts {
		opt(p)
	}

	return p
}

// Option 定义ValueProvider的配置选项
type Option func(*ValueProvider)

// WithKeyFormatter 设置key格式转换器
func WithKeyFormatter(formatter KeyFormatter) Option {
	return func(p *ValueProvider) {
		p.formatter = formatter
	}
}

// WithEnvPrefix 设置环境变量前缀
func WithEnvPrefix(prefix string) Option {
	return func(p *ValueProvider) {
		if f, ok := p.formatter.(*DefaultKeyFormatter); ok {
			f.EnvPrefix = prefix
		}
	}
}

// WithFlagPrefix 设置命令行参数前缀
func WithFlagPrefix(prefix string) Option {
	return func(p *ValueProvider) {
		if f, ok := p.formatter.(*DefaultKeyFormatter); ok {
			f.FlagPrefix = prefix
		}
	}
}

// GetString 获取字符串类型的配置值
func (p *ValueProvider) GetString(key string, defaultValue string) string {
	// 1. 尝试从结构体获取
	if p.structValue != nil {
		structKey := p.formatter.FormatKey(key, SourceStruct)
		if val := p.getStructFieldString(structKey); val != "" {
			return val
		}
	}

	// 2. 尝试从命令行参数获取
	flagKey := p.formatter.FormatKey(key, SourceFlag)
	if val := GetArg(flagKey); val != "" {
		return val
	}

	// 3. 尝试从环境变量获取
	envKey := p.formatter.FormatKey(key, SourceEnv)
	if val := GetEnv(envKey); val != "" {
		return val
	}

	// 4. 返回默认值
	return defaultValue
}

// GetInt 获取整数类型的配置值
func (p *ValueProvider) GetInt(key string, defaultValue int) int {
	// 1. 尝试从结构体获取
	if p.structValue != nil {
		structKey := p.formatter.FormatKey(key, SourceStruct)
		if val, ok := p.getStructFieldInt(structKey); ok {
			return val
		}
	}

	// 2. 尝试从命令行参数获取
	flagKey := p.formatter.FormatKey(key, SourceFlag)
	if val := GetArg(flagKey); val != "" {
		if intVal, err := strconv.Atoi(val); err == nil {
			return intVal
		}
	}

	// 3. 尝试从环境变量获取
	envKey := p.formatter.FormatKey(key, SourceEnv)
	if val := GetEnv(envKey); val != "" {
		if intVal, err := strconv.Atoi(val); err == nil {
			return intVal
		}
	}

	// 4. 返回默认值
	return defaultValue
}

// GetBool 获取布尔类型的配置值
func (p *ValueProvider) GetBool(key string, defaultValue bool) bool {
	// 1. 尝试从结构体获取
	if p.structValue != nil {
		structKey := p.formatter.FormatKey(key, SourceStruct)
		if val, ok := p.getStructFieldBool(structKey); ok {
			return val
		}
	}

	// 2. 尝试从命令行参数获取
	flagKey := p.formatter.FormatKey(key, SourceFlag)
	if val := GetArg(flagKey); val != "" {
		if boolVal, err := strconv.ParseBool(val); err == nil {
			return boolVal
		}
	}

	// 3. 尝试从环境变量获取
	envKey := p.formatter.FormatKey(key, SourceEnv)
	if val := GetEnv(envKey); val != "" {
		if boolVal, err := strconv.ParseBool(val); err == nil {
			return boolVal
		}
	}

	// 4. 返回默认值
	return defaultValue
}

// getStructFieldString 从结构体中获取字符串字段值
func (p *ValueProvider) getStructFieldString(key string) string {
	val := reflect.ValueOf(p.structValue)
	if val.Kind() == reflect.Ptr {
		val = val.Elem()
	}
	if val.Kind() != reflect.Struct {
		return ""
	}

	field := val.FieldByName(key)
	if !field.IsValid() {
		return ""
	}

	switch field.Kind() {
	case reflect.String:
		return field.String()
	case reflect.Ptr:
		if field.IsNil() {
			return ""
		}
		if field.Elem().Kind() == reflect.String {
			return field.Elem().String()
		}
		return ""
	default:
		return ""
	}
}

// getStructFieldBool 从结构体中获取布尔字段值
func (p *ValueProvider) getStructFieldBool(key string) (bool, bool) {
	val := reflect.ValueOf(p.structValue)
	if val.Kind() == reflect.Ptr {
		val = val.Elem()
	}
	if val.Kind() != reflect.Struct {
		return false, false
	}

	field := val.FieldByName(key)
	if !field.IsValid() {
		return false, false
	}

	switch field.Kind() {
	case reflect.Bool:
		return field.Bool(), true
	case reflect.Ptr:
		if field.IsNil() {
			return false, false
		}
		if field.Elem().Kind() == reflect.Bool {
			return field.Elem().Bool(), true
		}
		return false, false
	default:
		return false, false
	}
}

// getStructFieldInt 从结构体中获取整数字段值
func (p *ValueProvider) getStructFieldInt(key string) (int, bool) {
	val := reflect.ValueOf(p.structValue)
	if val.Kind() == reflect.Ptr {
		val = val.Elem()
	}
	if val.Kind() != reflect.Struct {
		return 0, false
	}

	field := val.FieldByName(key)
	if !field.IsValid() {
		return 0, false
	}

	switch field.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return int(field.Int()), true
	case reflect.Ptr:
		if field.IsNil() {
			return 0, false
		}
		if field.Elem().Kind() == reflect.Int ||
			field.Elem().Kind() == reflect.Int8 ||
			field.Elem().Kind() == reflect.Int16 ||
			field.Elem().Kind() == reflect.Int32 ||
			field.Elem().Kind() == reflect.Int64 {
			return int(field.Elem().Int()), true
		}
		return 0, false
	default:
		return 0, false
	}
}

// MustGetString 获取必需的字符串配置值，如果未找到则panic
func (p *ValueProvider) MustGetString(key string) string {
	val := p.GetString(key, "")
	if val == "" {
		panic(fmt.Sprintf("required configuration key not found: %s", key))
	}
	return val
}

// MustGetInt 获取必需的整数配置值，如果未找到则panic
func (p *ValueProvider) MustGetInt(key string) int {
	// 使用一个特殊值表示未找到配置
	const notFound = -999999
	val := p.GetInt(key, notFound)
	if val == notFound {
		panic(fmt.Sprintf("required configuration key not found: %s", key))
	}
	return val
}
