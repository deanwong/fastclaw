package apm

import (
	"fmt"
	"runtime"
	"runtime/debug"
	"strings"
	"time"
)

const banner = `
  _   _  _____      _     ____   __  __ 
 | | | ||_   _|    / \   |  _ \ |  \/  |
 | |_| |  | |     / _ \  | |_) || |\/| |
 |  _  |  | |    / ___ \ |  __/ | |  | |
 |_| |_|  |_|   /_/   \_\|_|    |_|  |_|
`

// printBanner 打印项目 banner 信息
func printBanner() {
	// 获取版本信息
	appVersion := AppVersion()
	sdkVersion := SdkVersion()

	// 准备 banner 信息
	var b strings.Builder
	b.WriteString("\n")
	b.WriteString(banner)
	b.WriteString("\n")

	// 添加基本信息
	b.WriteString(fmt.Sprintf(":: HT APM SDK :: (v%s)\n\n", sdkVersion))

	// 添加系统信息
	b.WriteString(fmt.Sprintf("Go Version: %s\n", runtime.Version()))
	b.WriteString(fmt.Sprintf("OS/Arch: %s/%s\n", runtime.GOOS, runtime.GOARCH))
	b.WriteString(fmt.Sprintf("CPUs: %d\n", runtime.NumCPU()))
	b.WriteString(fmt.Sprintf("Start Time: %s\n", time.Now().Format("2006-01-02 15:04:05")))

	// 添加 Go 内存信息
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	b.WriteString(fmt.Sprintf("Memory Allocated: %.2f MB\n", float64(m.Alloc)/1024/1024))

	// 获取当前工作目录
	if info, ok := debug.ReadBuildInfo(); ok {
		b.WriteString(fmt.Sprintf("Module Path: %s (%s)\n", info.Path, appVersion))
		// 添加依赖信息统计
		dependencyCount := len(info.Deps)
		b.WriteString(fmt.Sprintf("Dependencies: %d\n", dependencyCount))
	}

	// 添加分隔线
	b.WriteString("\n")
	b.WriteString(strings.Repeat("-", 60))
	b.WriteString("\n")

	// 打印完整的 banner
	fmt.Print(b.String())
}
