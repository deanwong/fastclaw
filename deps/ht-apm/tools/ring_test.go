package tools

import (
	"sync"
	"testing"
)

func TestNewRingBuffer(t *testing.T) {
	// 测试正常创建
	rb := NewRingBuffer[int](10)
	if rb.Capacity() != 10 {
		t.Errorf("期望容量为 10，实际为 %d", rb.Capacity())
	}
	if rb.Count() != 0 {
		t.Errorf("新创建的缓冲区应该为空，实际元素数量为 %d", rb.Count())
	}

	// 测试容量为1的情况
	rb = NewRingBuffer[int](1)
	if rb.Capacity() != 1 {
		t.Errorf("期望容量为 1，实际为 %d", rb.Capacity())
	}

	// 测试容量小于1的情况
	defer func() {
		if r := recover(); r == nil {
			t.Errorf("容量小于1应该触发panic")
		}
	}()
	_ = NewRingBuffer[int](0)
}

func TestRingBuffer_Write(t *testing.T) {
	// 测试基本写入功能
	rb := NewRingBuffer[int](3)

	count := rb.Write(1)
	if count != 1 {
		t.Errorf("写入后期望元素数量为 1，实际为 %d", count)
	}

	count = rb.Write(2)
	if count != 2 {
		t.Errorf("写入后期望元素数量为 2，实际为 %d", count)
	}

	count = rb.Write(3)
	if count != 3 {
		t.Errorf("写入后期望元素数量为 3，实际为 %d", count)
	}

	// 测试缓冲区已满时的覆盖行为
	count = rb.Write(4)
	if count != 3 {
		t.Errorf("缓冲区已满时写入，期望元素数量仍为 3，实际为 %d", count)
	}

	// 验证最旧的元素被覆盖
	items := rb.ReadAll()
	if len(items) != 3 || items[0] != 2 || items[1] != 3 || items[2] != 4 {
		t.Errorf("期望元素为 [2,3,4]，实际为 %v", items)
	}
}

func TestRingBuffer_Read(t *testing.T) {
	rb := NewRingBuffer[string](5)

	// 测试空缓冲区读取
	items := rb.Read(1)
	if items != nil {
		t.Errorf("空缓冲区读取应返回nil，实际返回 %v", items)
	}

	// 写入数据
	rb.Write("a")
	rb.Write("b")
	rb.Write("c")

	// 测试读取部分数据
	items = rb.Read(2)
	if len(items) != 2 || items[0] != "a" || items[1] != "b" {
		t.Errorf("期望读取 [a,b]，实际读取 %v", items)
	}

	// 验证剩余数据
	if rb.Count() != 1 {
		t.Errorf("读取后期望剩余元素数量为 1，实际为 %d", rb.Count())
	}

	// 测试读取超过可用数量的数据
	rb.Write("d")
	items = rb.Read(10)
	if len(items) != 2 || items[0] != "c" || items[1] != "d" {
		t.Errorf("期望读取 [c,d]，实际读取 %v", items)
	}

	// 验证缓冲区为空
	if rb.Count() != 0 {
		t.Errorf("读取所有元素后期望缓冲区为空，实际元素数量为 %d", rb.Count())
	}
}

func TestRingBuffer_ReadAll(t *testing.T) {
	rb := NewRingBuffer[int](3)

	// 测试空缓冲区
	items := rb.ReadAll()
	if items != nil {
		t.Errorf("空缓冲区读取应返回nil，实际返回 %v", items)
	}

	// 写入数据
	rb.Write(10)
	rb.Write(20)

	// 测试读取所有数据
	items = rb.ReadAll()
	if len(items) != 2 || items[0] != 10 || items[1] != 20 {
		t.Errorf("期望读取 [10,20]，实际读取 %v", items)
	}

	// 验证缓冲区已清空
	if rb.Count() != 0 {
		t.Errorf("ReadAll后期望缓冲区为空，实际元素数量为 %d", rb.Count())
	}

	// 测试读取后指针重置
	rb.Write(30)
	if rb.Count() != 1 {
		t.Errorf("指针重置后写入，期望元素数量为 1，实际为 %d", rb.Count())
	}
}

func TestRingBuffer_Wraparound(t *testing.T) {
	// 测试环形缓冲区的环绕行为
	rb := NewRingBuffer[int](3)

	// 填充缓冲区
	rb.Write(1)
	rb.Write(2)
	rb.Write(3)

	// 读取部分数据
	items := rb.Read(2)
	if len(items) != 2 || items[0] != 1 || items[1] != 2 {
		t.Errorf("期望读取 [1,2]，实际读取 %v", items)
	}

	// 写入更多数据，触发环绕
	rb.Write(4)
	rb.Write(5)

	// 验证数据
	items = rb.ReadAll()
	if len(items) != 3 || items[0] != 3 || items[1] != 4 || items[2] != 5 {
		t.Errorf("期望读取 [3,4,5]，实际读取 %v", items)
	}
}

func TestRingBuffer_Concurrent(t *testing.T) {
	// 测试并发读写
	rb := NewRingBuffer[int](1000)
	var wg sync.WaitGroup

	// 并发写入
	for i := 0; i < 1000; i++ {
		wg.Add(1)
		go func(val int) {
			defer wg.Done()
			rb.Write(val)
		}(i)
	}

	// 并发读取
	results := make([]int, 0)
	var mu sync.Mutex

	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			items := rb.Read(50)
			mu.Lock()
			for _, item := range items {
				results = append(results, item)
			}
			mu.Unlock()
		}()
	}

	wg.Wait()

	// 验证总元素数量
	remaining := rb.Count()
	if remaining+len(results) != 1000 {
		t.Errorf("期望总元素数量为1000，实际为 %d (缓冲区) + %d (已读) = %d",
			remaining, len(results), remaining+len(results))
	}
}

func TestRingBuffer_Types(t *testing.T) {
	// 测试不同类型
	rb1 := NewRingBuffer[int](5)
	rb1.Write(42)
	if rb1.Count() != 1 {
		t.Errorf("期望元素数量为 1，实际为 %d", rb1.Count())
	}

	rb2 := NewRingBuffer[string](5)
	rb2.Write("hello")
	if rb2.Count() != 1 {
		t.Errorf("期望元素数量为 1，实际为 %d", rb2.Count())
	}

	type Person struct {
		Name string
		Age  int
	}

	rb3 := NewRingBuffer[Person](5)
	rb3.Write(Person{Name: "张三", Age: 30})
	if rb3.Count() != 1 {
		t.Errorf("期望元素数量为 1，实际为 %d", rb3.Count())
	}

	items := rb3.ReadAll()
	if len(items) != 1 || items[0].Name != "张三" || items[0].Age != 30 {
		t.Errorf("期望读取 Person{张三, 30}，实际读取 %v", items)
	}
}

func BenchmarkRingBuffer_Write(b *testing.B) {
	rb := NewRingBuffer[int](1000)
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		rb.Write(i)
	}
}

func BenchmarkRingBuffer_Read(b *testing.B) {
	rb := NewRingBuffer[int](1000)
	for i := 0; i < 1000; i++ {
		rb.Write(i)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if i%100 == 0 {
			rb.Read(100)
		}
	}
}

func BenchmarkRingBuffer_Concurrent(b *testing.B) {
	rb := NewRingBuffer[int](1000)
	b.ResetTimer()

	b.RunParallel(func(pb *testing.PB) {
		counter := 0
		for pb.Next() {
			if counter%10 == 0 {
				rb.Read(10)
			} else {
				rb.Write(counter)
			}
			counter++
		}
	})
}
