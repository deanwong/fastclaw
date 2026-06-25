package apmcore

import (
	"os"
	"testing"
)

type testConfig struct {
	StringValue    string
	IntValue       int
	BoolValue      bool
	PtrStringValue *string
	PtrIntValue    *int
	PtrBoolValue   *bool
	NonExistentKey string
}

func TestValueProvider(t *testing.T) {
	// 保存原始环境
	oldArgs := os.Args
	defer func() { os.Args = oldArgs }()

	// 准备测试数据
	strVal := "test"
	intVal := 42
	boolVal := true
	config := &testConfig{
		StringValue:    "struct_string",
		IntValue:       100,
		BoolValue:      true,
		PtrStringValue: &strVal,
		PtrIntValue:    &intVal,
		PtrBoolValue:   &boolVal,
	}

	t.Run("GetString with struct value", func(t *testing.T) {
		provider := NewValueProvider(config)
		os.Args = []string{"cmd"}  // 清除命令行参数
		os.Unsetenv("StringValue") // 清除环境变量
		if val := provider.GetString("StringValue", "default"); val != "struct_string" {
			t.Errorf("Expected struct_string, got %s", val)
		}
	})

	t.Run("GetString with command line arg", func(t *testing.T) {
		provider := NewValueProvider(nil, WithFlagPrefix("")) // 不使用结构体值
		os.Args = []string{"cmd", "--string-value=arg_string"}
		os.Unsetenv("STRING_VALUE") // 清除环境变量
		if val := provider.GetString("StringValue", "default"); val != "arg_string" {
			t.Errorf("Expected arg_string, got %s", val)
		}
	})

	t.Run("GetString with env value", func(t *testing.T) {
		provider := NewValueProvider(nil, WithEnvPrefix("")) // 不使用结构体值
		os.Args = []string{"cmd"}                            // 清除命令行参数
		os.Setenv("STRING_VALUE", "env_string")
		defer os.Unsetenv("STRING_VALUE")
		if val := provider.GetString("StringValue", "default"); val != "env_string" {
			t.Errorf("Expected env_string, got %s", val)
		}
	})

	t.Run("GetString with default value", func(t *testing.T) {
		provider := NewValueProvider(nil)
		os.Args = []string{"cmd"}  // 清除命令行参数
		os.Unsetenv("StringValue") // 清除环境变量
		if val := provider.GetString("NonExistentKey", "default"); val != "default" {
			t.Errorf("Expected default, got %s", val)
		}
	})

	t.Run("GetInt with struct value", func(t *testing.T) {
		provider := NewValueProvider(config)
		os.Args = []string{"cmd"} // 清除命令行参数
		os.Unsetenv("IntValue")   // 清除环境变量
		if val := provider.GetInt("IntValue", 0); val != 100 {
			t.Errorf("Expected 100, got %d", val)
		}
	})

	t.Run("GetInt with command line arg", func(t *testing.T) {
		provider := NewValueProvider(nil, WithFlagPrefix("")) // 不使用结构体值
		os.Args = []string{"cmd", "--int-value=200"}
		os.Unsetenv("INT_VALUE") // 清除环境变量
		if val := provider.GetInt("IntValue", 0); val != 200 {
			t.Errorf("Expected 200, got %d", val)
		}
	})

	t.Run("GetInt with env value", func(t *testing.T) {
		provider := NewValueProvider(nil, WithEnvPrefix("")) // 不使用结构体值
		os.Args = []string{"cmd"}                            // 清除命令行参数
		os.Setenv("INT_VALUE", "300")
		defer os.Unsetenv("INT_VALUE")
		if val := provider.GetInt("IntValue", 0); val != 300 {
			t.Errorf("Expected 300, got %d", val)
		}
	})

	t.Run("GetBool with struct value", func(t *testing.T) {
		provider := NewValueProvider(config)
		os.Args = []string{"cmd"} // 清除命令行参数
		os.Unsetenv("BoolValue")  // 清除环境变量
		if val := provider.GetBool("BoolValue", false); val != true {
			t.Errorf("Expected true, got false")
		}
	})

	t.Run("GetBool with command line arg", func(t *testing.T) {
		provider := NewValueProvider(nil, WithFlagPrefix("")) // 不使用结构体值
		os.Args = []string{"cmd", "--bool-value=false"}
		os.Unsetenv("BOOL_VALUE") // 清除环境变量
		if val := provider.GetBool("BoolValue", true); val != false {
			t.Errorf("Expected false, got true")
		}
	})

	t.Run("GetBool with env value", func(t *testing.T) {
		provider := NewValueProvider(nil, WithEnvPrefix("")) // 不使用结构体值
		os.Args = []string{"cmd"}                            // 清除命令行参数
		os.Setenv("BOOL_VALUE", "true")
		defer os.Unsetenv("BOOL_VALUE")
		if val := provider.GetBool("BoolValue", false); val != true {
			t.Errorf("Expected true, got false")
		}
	})

	t.Run("MustGetString with existing value", func(t *testing.T) {
		provider := NewValueProvider(config)
		os.Args = []string{"cmd"}  // 清除命令行参数
		os.Unsetenv("StringValue") // 清除环境变量
		defer func() {
			if r := recover(); r != nil {
				t.Errorf("MustGetString should not panic with existing value")
			}
		}()
		if val := provider.MustGetString("StringValue"); val != "struct_string" {
			t.Errorf("Expected struct_string, got %s", val)
		}
	})

	t.Run("MustGetString with non-existent value", func(t *testing.T) {
		provider := NewValueProvider(nil)
		os.Args = []string{"cmd"} // 清除命令行参数
		defer func() {
			if r := recover(); r == nil {
				t.Errorf("MustGetString should panic with non-existent value")
			}
		}()
		provider.MustGetString("NonExistentKey")
	})
}

func TestValueProviderWithNilStruct(t *testing.T) {
	provider := NewValueProvider(nil)

	t.Run("GetString with nil struct", func(t *testing.T) {
		if val := provider.GetString("AnyKey", "default"); val != "default" {
			t.Errorf("Expected default, got %s", val)
		}
	})

	t.Run("GetInt with nil struct", func(t *testing.T) {
		if val := provider.GetInt("AnyKey", 42); val != 42 {
			t.Errorf("Expected 42, got %d", val)
		}
	})

	t.Run("GetBool with nil struct", func(t *testing.T) {
		if val := provider.GetBool("AnyKey", true); !val {
			t.Errorf("Expected true, got false")
		}
	})
}

func TestValueProviderWithInvalidValues(t *testing.T) {
	provider := NewValueProvider(nil)

	t.Run("GetInt with invalid arg value", func(t *testing.T) {
		oldArgs := os.Args
		defer func() { os.Args = oldArgs }()
		os.Args = []string{"cmd", "IntValue=not_a_number"}
		if val := provider.GetInt("IntValue", 42); val != 42 {
			t.Errorf("Expected default value 42, got %d", val)
		}
	})

	t.Run("GetBool with invalid env value", func(t *testing.T) {
		os.Setenv("BoolValue", "not_a_bool")
		defer os.Unsetenv("BoolValue")
		if val := provider.GetBool("BoolValue", true); !val {
			t.Errorf("Expected default value true, got false")
		}
	})
}
