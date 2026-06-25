package apmcore

import (
	"os"
	"strings"
	"testing"
)

func TestGetLocalIP(t *testing.T) {
	// 第一次调用
	ip1 := GetLocalIP()
	if ip1 == nil {
		t.Error("GetLocalIP() returned nil")
	}

	// 验证IP格式是否正确
	if ip4 := ip1.To4(); ip4 == nil {
		t.Error("GetLocalIP() did not return an IPv4 address")
	}

	// 验证不是回环地址
	if ip1.IsLoopback() {
		t.Error("GetLocalIP() returned loopback address")
	}

	// 验证缓存机制 - 连续调用应该返回相同的IP
	ip2 := GetLocalIP()
	if !ip1.Equal(ip2) {
		t.Errorf("Cache mechanism failed: got different IPs: %v and %v", ip1, ip2)
	}
}

func TestGetRegion(t *testing.T) {
	// 重置配置管理器
	resetConfigManager()

	// 保存原始命令行参数和环境变量
	originalArgs := os.Args
	originalEnv := os.Environ()
	defer func() {
		os.Args = originalArgs
		os.Clearenv()
		for _, env := range originalEnv {
			pair := strings.SplitN(env, "=", 2)
			os.Setenv(pair[0], pair[1])
		}
	}()

	// 设置必需的配置
	os.Args = []string{
		"cmd",
		"--htapm-apollo-env=testEnv",
		"--htapm-sysno=123@AppName",
	}
	os.Clearenv()

	// 初始化配置管理器
	_, err := NewConfigManager()
	if err != nil {
		t.Errorf("Failed to create configuration manager: %v", err)
		return
	}

	dc := GetDataCenter()
	if dc != DataCenterUnknown {
		t.Errorf("Expected data center to be '%s', got '%s'", DataCenterUnknown, dc)
	}
}

func TestGetArg(t *testing.T) {
	// 设置命令行参数
	originalArgs := os.Args
	defer func() { os.Args = originalArgs }()

	os.Args = []string{"cmd", "--param1=value1", "--param2=value2"}

	tests := []struct {
		paramName string
		expected  string
	}{
		{"param1", "value1"},
		{"param2", "value2"},
		{"param3", ""},
	}

	for _, test := range tests {
		result := GetArg(test.paramName)
		if result != test.expected {
			t.Errorf("GetArg(%s) = %s; expected %s", test.paramName, result, test.expected)
		}
	}
}

func TestGetEnv(t *testing.T) {
	// 保存原始环境变量
	originalEnv := os.Environ()
	defer func() {
		os.Clearenv()
		for _, env := range originalEnv {
			pair := strings.SplitN(env, "=", 2)
			os.Setenv(pair[0], pair[1])
		}
	}()

	// 清除并设置测试环境变量
	os.Clearenv()
	os.Setenv("ENV1", "value1")
	os.Setenv("ENV2", "value2")

	tests := []struct {
		paramName string
		expected  string
	}{
		{"ENV1", "value1"},
		{"ENV2", "value2"},
		{"ENV3", ""},
	}

	for _, test := range tests {
		result := GetEnv(test.paramName)
		if result != test.expected {
			t.Errorf("GetEnv(%s) = %s; expected %s", test.paramName, result, test.expected)
		}
	}
}

func TestGetArgsOrEnv(t *testing.T) {
	// 保存原始状态
	originalArgs := os.Args
	originalEnv := os.Environ()
	defer func() {
		os.Args = originalArgs
		os.Clearenv()
		for _, env := range originalEnv {
			pair := strings.SplitN(env, "=", 2)
			os.Setenv(pair[0], pair[1])
		}
	}()

	// 设置命令行参数和环境变量
	os.Args = []string{"cmd", "--param1=value1"}
	os.Clearenv()
	os.Setenv("PARAM2", "value2")

	tests := []struct {
		paramName string
		expected  string
	}{
		{"param1", "value1"}, // 优先从命令行参数获取
		{"PARAM2", "value2"}, // 从环境变量获取
		{"param3", ""},       // 不存在
	}

	for _, test := range tests {
		result := GetArgsOrEnv(test.paramName)
		if result != test.expected {
			t.Errorf("GetArgsOrEnv(%s) = %s; expected %s", test.paramName, result, test.expected)
		}
	}
}

func TestGetArgIgnoreCase(t *testing.T) {
	// 保存原始参数
	originalArgs := os.Args
	defer func() { os.Args = originalArgs }()

	// 设置命令行参数
	os.Args = []string{"cmd", "--Param1=value1", "--PARAM2=value2"}

	tests := []struct {
		paramName string
		expected  string
	}{
		{"param1", "value1"},
		{"param2", "value2"},
		{"param3", ""},
	}

	for _, test := range tests {
		result := GetArgIgnoreCase(test.paramName)
		if result != test.expected {
			t.Errorf("GetArgIgnoreCase(%s) = %s; expected %s", test.paramName, result, test.expected)
		}
	}
}

func TestGetEnvIgnoreCase(t *testing.T) {
	// 保存原始环境变量
	originalEnv := os.Environ()
	defer func() {
		os.Clearenv()
		for _, env := range originalEnv {
			pair := strings.SplitN(env, "=", 2)
			os.Setenv(pair[0], pair[1])
		}
	}()

	// 清除并设置测试环境变量
	os.Clearenv()
	os.Setenv("ENV1", "value1")
	os.Setenv("ENV2", "value2")

	tests := []struct {
		paramName string
		expected  string
	}{
		{"env1", "value1"},
		{"env2", "value2"},
		{"env3", ""},
	}

	for _, test := range tests {
		result := GetEnvIgnoreCase(test.paramName)
		if result != test.expected {
			t.Errorf("GetEnvIgnoreCase(%s) = %s; expected %s", test.paramName, result, test.expected)
		}
	}
}

func TestGetArgsOrEnvIgnoreCase(t *testing.T) {
	// 保存原始状态
	originalArgs := os.Args
	originalEnv := os.Environ()
	defer func() {
		os.Args = originalArgs
		os.Clearenv()
		for _, env := range originalEnv {
			pair := strings.SplitN(env, "=", 2)
			os.Setenv(pair[0], pair[1])
		}
	}()

	// 设置命令行参数和环境变量
	os.Args = []string{"cmd", "--Param1=value1"}
	os.Clearenv()
	os.Setenv("PARAM2", "value2")

	tests := []struct {
		paramName string
		expected  string
	}{
		{"param1", "value1"}, // 优先从命令行参数获取
		{"param2", "value2"}, // 从环境变量获取
		{"param3", ""},       // 不存在
	}

	for _, test := range tests {
		result := GetArgsOrEnvIgnoreCase(test.paramName)
		if result != test.expected {
			t.Errorf("GetArgsOrEnvIgnoreCase(%s) = %s; expected %s", test.paramName, result, test.expected)
		}
	}
}

func TestGetDMZVirtualHostDataCenter(t *testing.T) {
	// 保存原始环境变量
	originalEnv := os.Getenv("VIRTUAL_HOST")
	defer os.Setenv("VIRTUAL_HOST", originalEnv)

	// 测试 at 数据中心
	os.Setenv("VIRTUAL_HOST", "at")
	if dc := GetDataCenter(); dc != DataCenterUnknown {
		t.Errorf("Expected data center to be '%s', got '%s'", DataCenterUnknown, dc)
	}

	// 测试 js 数据中心
	os.Setenv("VIRTUAL_HOST", "js")
	if dc := GetDataCenter(); dc != DataCenterUnknown {
		t.Errorf("Expected data center to be '%s', got '%s'", DataCenterUnknown, dc)
	}

	// 测试其他值
	os.Setenv("VIRTUAL_HOST", "other")
	if dc := GetDataCenter(); dc != DataCenterUnknown {
		t.Errorf("Expected data center to be '%s', got '%s'", DataCenterUnknown, dc)
	}
}
