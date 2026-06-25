package apmcore

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
)

// SDK 版本号，需要与 git tag 保持一致
const Version = "2.0.2"

// SystemInfo 系统信息，存储所有在启动时就确定且不再变化的系统信息
type SystemInfo struct {
	// 版本信息
	AppVersion string // 应用版本
	SdkVersion string // SDK版本
	GoVersion  string // Go版本

	// 进程信息
	Pid         int    // 进程ID
	ProcessName string // 进程名称
	WorkDir     string // 工作目录
	Hostname    string // 主机名

	// 系统信息
	OS           string // 操作系统
	Architecture string // 系统架构
	NumCPU       int    // CPU核心数

	// 网络信息
	LocalIP    net.IP // 本机IP
	DataCenter string // 数据中心

	// 运行时信息
	MaxProcs int // GOMAXPROCS
}

var (
	sysInfo     *SystemInfo
	sysInfoOnce sync.Once
)

// initSystemInfo 初始化所有系统信息
func initSystemInfo() {
	sysInfoOnce.Do(func() {
		// 初始化本机IP，因为后续计算数据中心需要用到
		localIP := initLocalIP()

		sysInfo = &SystemInfo{
			// 版本信息
			AppVersion: initAppVersion(),
			SdkVersion: Version,
			GoVersion:  runtime.Version(),

			// 进程信息
			Pid:         os.Getpid(),
			ProcessName: filepath.Base(os.Args[0]),
			WorkDir:     initWorkDir(),
			Hostname:    initHostname(),

			// 系统信息
			OS:           runtime.GOOS,
			Architecture: runtime.GOARCH,
			NumCPU:       runtime.NumCPU(),

			// 网络信息
			LocalIP:    localIP,
			DataCenter: initDataCenter(localIP),

			// 运行时信息
			MaxProcs: runtime.GOMAXPROCS(0),
		}
	})
}

// initWorkDir 初始化工作目录
func initWorkDir() string {
	dir, err := os.Getwd()
	if err != nil {
		return ""
	}
	return dir
}

// initHostname 初始化主机名
func initHostname() string {
	name, err := os.Hostname()
	if err != nil {
		return ""
	}
	return name
}

// initDataCenter 初始化数据中心信息
func initDataCenter(ip net.IP) string {
	if ip4 := ip.To4(); ip4 != nil {
		if ip[0] == 168 && ip[1] == 7 {
			subnet := ip[2] & 0xfc
			if subnet == 8 || subnet == 16 || subnet == 68 || subnet == 72 || subnet == 76 || subnet == 80 || subnet == 124 {
				return DataCenterAt
			} else if subnet == 192 || subnet == 196 || subnet == 200 || subnet == 204 || subnet == 208 || subnet == 252 {
				return DataCenterJs
			}
		}
	}
	return DataCenterUnknown
}

// initAppVersion 初始化应用版本信息
func initAppVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		// 获取当前模块版本（通常是 git tag）
		version := info.Main.Version
		// 查找 vcs.revision（通常是 git commit）
		var revision string
		for _, setting := range info.Settings {
			if setting.Key == "vcs.revision" {
				revision = setting.Value[:8] // 只使用前8位
				break
			}
		}

		if revision != "" {
			return fmt.Sprintf("%s-%s", version, revision)
		}
		return version
	}
	return "unknown"
}

// initLocalIP 初始化本机IP
func initLocalIP() net.IP {
	// 方法1: 遍历网卡获取第一个非回环的IPv4地址
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}

	for _, addr := range addrs {
		if ipnet, ok := addr.(*net.IPNet); ok {
			if ip4 := ipnet.IP.To4(); ip4 != nil && !ip4.IsLoopback() {
				return ip4
			}
		}
	}

	// 方法1失败后的备选方案
	conn, err := net.Dial("udp", "114.114.114.114:80")
	if err != nil {
		return nil
	}
	defer conn.Close()

	if localAddress, ok := conn.LocalAddr().(*net.UDPAddr); ok {
		return localAddress.IP
	}

	return nil
}

// GetAppVersion 返回应用版本信息
func GetAppVersion() string {
	return sysInfo.AppVersion
}

// GetSdkVersion 返回SDK版本
func GetSdkVersion() string {
	return sysInfo.SdkVersion
}

// GetGoVersion 返回Go版本
func GetGoVersion() string {
	return sysInfo.GoVersion
}

// GetPid 返回进程ID
func GetPid() int {
	return sysInfo.Pid
}

// GetProcessName 返回进程名称
func GetProcessName() string {
	return sysInfo.ProcessName
}

// GetWorkDir 返回工作目录
func GetWorkDir() string {
	return sysInfo.WorkDir
}

// GetHostname 返回主机名
func GetHostname() string {
	return sysInfo.Hostname
}

// GetOS 返回操作系统
func GetOS() string {
	return sysInfo.OS
}

// GetArchitecture 返回系统架构
func GetArchitecture() string {
	return sysInfo.Architecture
}

// GetNumCPU 返回CPU核心数
func GetNumCPU() int {
	return sysInfo.NumCPU
}

// GetLocalIP 返回本机IP
func GetLocalIP() net.IP {
	return sysInfo.LocalIP
}

// GetDataCenter 返回数据中心
func GetDataCenter() string {
	return sysInfo.DataCenter
}

// GetMaxProcs 返回GOMAXPROCS设置
func GetMaxProcs() int {
	return sysInfo.MaxProcs
}

// GetSystemInfo 返回系统信息实例
func GetSystemInfo() *SystemInfo {
	return sysInfo
}

// String 返回系统信息的字符串表示
func (s *SystemInfo) String() string {
	var info strings.Builder
	info.WriteString(fmt.Sprintf("App Version: %s\n", s.AppVersion))
	info.WriteString(fmt.Sprintf("SDK Version: %s\n", s.SdkVersion))
	info.WriteString(fmt.Sprintf("Go Version: %s\n", s.GoVersion))
	info.WriteString(fmt.Sprintf("Process: %s (PID: %d)\n", s.ProcessName, s.Pid))
	info.WriteString(fmt.Sprintf("Work Dir: %s\n", s.WorkDir))
	info.WriteString(fmt.Sprintf("Hostname: %s\n", s.Hostname))
	info.WriteString(fmt.Sprintf("OS/Arch: %s/%s\n", s.OS, s.Architecture))
	info.WriteString(fmt.Sprintf("CPU Cores: %d (GOMAXPROCS: %d)\n", s.NumCPU, s.MaxProcs))
	info.WriteString(fmt.Sprintf("Local IP: %s\n", s.LocalIP))
	info.WriteString(fmt.Sprintf("Data Center: %s\n", s.DataCenter))
	return info.String()
}
