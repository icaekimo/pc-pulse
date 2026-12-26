package monitor

import (
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/net"
	"github.com/shirou/gopsutil/v4/sensors"
)

// DiskPartitionInfo describes a mounted storage partition.
type DiskPartitionInfo struct {
	Device      string  `json:"device"`
	Mountpoint  string  `json:"mountpoint"`
	Fstype      string  `json:"fstype"`
	TotalGB     float64 `json:"totalGB"`
	UsedGB      float64 `json:"usedGB"`
	FreeGB      float64 `json:"freeGB"`
	UsedPercent float64 `json:"usedPercent"`
}

// BatteryInfo describes system battery health and status if present.
type BatteryInfo struct {
	Present  bool    `json:"present"`
	Percent  float64 `json:"percent"`
	Status   string  `json:"status"`
	Label    string  `json:"label"`
}

// SystemSpecs captures static/semi-static hardware and OS inventory.
type SystemSpecs struct {
	Hostname        string              `json:"hostname"`
	OS              string              `json:"os"`
	Platform        string              `json:"platform"`
	PlatformVersion string              `json:"platformVersion"`
	KernelVersion   string              `json:"kernelVersion"`
	Arch            string              `json:"arch"`
	UptimeSec       uint64              `json:"uptimeSec"`
	CPUModel        string              `json:"cpuModel"`
	PhysicalCores   int                 `json:"physicalCores"`
	LogicalThreads  int                 `json:"logicalThreads"`
	CPUMHz          float64             `json:"cpuMhz"`
	TotalRAMGB      float64             `json:"totalRamGB"`
	TotalSwapGB     float64             `json:"totalSwapGB"`
	GPUs            []string            `json:"gpus"`
	Disks           []DiskPartitionInfo `json:"disks"`
	Battery         BatteryInfo         `json:"battery"`
}

// LiveMetrics captures 1-second real-time system telemetry.
type LiveMetrics struct {
	Timestamp     int64     `json:"timestamp"`
	CPUPercent    float64   `json:"cpuPercent"`
	PerCore       []float64 `json:"perCore"`
	RAMUsedGB     float64   `json:"ramUsedGB"`
	RAMTotalGB    float64   `json:"ramTotalGB"`
	RAMPercent    float64   `json:"ramPercent"`
	DiskReadMBs   float64   `json:"diskReadMBs"`
	DiskWriteMBs  float64   `json:"diskWriteMBs"`
	NetRecvKBs    float64   `json:"netRecvKBs"`
	NetSentKBs    float64   `json:"netSentKBs"`
	TempCelsius   float64   `json:"tempCelsius"`
	TempAvailable bool      `json:"tempAvailable"`
	TempSource    string    `json:"tempSource,omitempty"`
	Battery       BatteryInfo `json:"battery"`
	UptimeSec     uint64    `json:"uptimeSec"`
}

// Collector maintains delta counters for disk/network throughput rates.
type Collector struct {
	mu            sync.Mutex
	lastSample    time.Time
	lastDiskRead  uint64
	lastDiskWrite uint64
	lastNetRecv   uint64
	lastNetSent   uint64
	cachedGPUs    []string
	gpuDetected   bool
}

// NewCollector initializes a telemetry collector with baseline IO counters.
func NewCollector() *Collector {
	c := &Collector{}
	c.initBaselines()
	return c
}

func (c *Collector) initBaselines() {
	c.lastSample = time.Now()
	if ioMap, err := disk.IOCounters(); err == nil {
		var r, w uint64
		for _, v := range ioMap {
			r += v.ReadBytes
			w += v.WriteBytes
		}
		c.lastDiskRead = r
		c.lastDiskWrite = w
	}
	if netCounters, err := net.IOCounters(false); err == nil && len(netCounters) > 0 {
		c.lastNetRecv = netCounters[0].BytesRecv
		c.lastNetSent = netCounters[0].BytesSent
	}
}

func round1(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*10) / 10
}

func round2(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*100) / 100
}

// GetSpecs gathers hardware specifications, partitions, GPUs, and battery info.
func (c *Collector) GetSpecs() SystemSpecs {
	specs := SystemSpecs{
		OS:             runtime.GOOS,
		Arch:           runtime.GOARCH,
		LogicalThreads: runtime.NumCPU(),
		PhysicalCores:  runtime.NumCPU(),
	}

	if h, err := host.Info(); err == nil {
		specs.Hostname = h.Hostname
		specs.Platform = strings.TrimSpace(h.Platform)
		specs.PlatformVersion = strings.TrimSpace(h.PlatformVersion)
		specs.KernelVersion = strings.TrimSpace(h.KernelVersion)
		specs.UptimeSec = h.Uptime
	}
	if specs.Hostname == "" {
		specs.Hostname, _ = os.Hostname()
	}

	if infos, err := cpu.Info(); err == nil && len(infos) > 0 {
		specs.CPUModel = strings.TrimSpace(infos[0].ModelName)
		specs.CPUMHz = round1(infos[0].Mhz)
	}
	if specs.CPUModel == "" {
		specs.CPUModel = fmt.Sprintf("%s %s Processor", runtime.GOOS, runtime.GOARCH)
	}
	if phys, err := cpu.Counts(false); err == nil && phys > 0 {
		specs.PhysicalCores = phys
	}
	if logi, err := cpu.Counts(true); err == nil && logi > 0 {
		specs.LogicalThreads = logi
	}

	if vm, err := mem.VirtualMemory(); err == nil {
		specs.TotalRAMGB = round2(float64(vm.Total) / (1024 * 1024 * 1024))
	}
	if sw, err := mem.SwapMemory(); err == nil {
		specs.TotalSwapGB = round2(float64(sw.Total) / (1024 * 1024 * 1024))
	}

	specs.Disks = collectPartitions()
	specs.GPUs = c.detectGPUs()
	specs.Battery = detectBattery()

	return specs
}

// SampleMetrics returns a fresh 1-second snapshot of real-time system metrics.
func (c *Collector) SampleMetrics() LiveMetrics {
	now := time.Now()
	m := LiveMetrics{
		Timestamp: now.UnixMilli(),
	}

	// Non-blocking CPU utilization based on delta since last call
	if totalPct, err := cpu.Percent(0, false); err == nil && len(totalPct) > 0 {
		m.CPUPercent = round1(clamp(totalPct[0], 0, 100))
	}
	if perCore, err := cpu.Percent(0, true); err == nil && len(perCore) > 0 {
		m.PerCore = make([]float64, len(perCore))
		for i, v := range perCore {
			m.PerCore[i] = round1(clamp(v, 0, 100))
		}
	}

	if vm, err := mem.VirtualMemory(); err == nil {
		m.RAMTotalGB = round2(float64(vm.Total) / (1024 * 1024 * 1024))
		m.RAMUsedGB = round2(float64(vm.Used) / (1024 * 1024 * 1024))
		m.RAMPercent = round1(clamp(vm.UsedPercent, 0, 100))
	}

	c.mu.Lock()
	dt := now.Sub(c.lastSample).Seconds()
	if dt < 0.1 {
		dt = 1.0
	}
	if ioMap, err := disk.IOCounters(); err == nil {
		var r, w uint64
		for _, v := range ioMap {
			r += v.ReadBytes
			w += v.WriteBytes
		}
		if r >= c.lastDiskRead {
			m.DiskReadMBs = round2(float64(r-c.lastDiskRead) / (1024 * 1024) / dt)
		}
		if w >= c.lastDiskWrite {
			m.DiskWriteMBs = round2(float64(w-c.lastDiskWrite) / (1024 * 1024) / dt)
		}
		c.lastDiskRead = r
		c.lastDiskWrite = w
	}
	if netCounters, err := net.IOCounters(false); err == nil && len(netCounters) > 0 {
		recv := netCounters[0].BytesRecv
		sent := netCounters[0].BytesSent
		if recv >= c.lastNetRecv {
			m.NetRecvKBs = round1(float64(recv-c.lastNetRecv) / 1024.0 / dt)
		}
		if sent >= c.lastNetSent {
			m.NetSentKBs = round1(float64(sent-c.lastNetSent) / 1024.0 / dt)
		}
		c.lastNetRecv = recv
		c.lastNetSent = sent
	}
	c.lastSample = now
	c.mu.Unlock()

	temp, src, ok := detectTemperature()
	m.TempCelsius = round1(temp)
	m.TempSource = src
	m.TempAvailable = ok

	m.Battery = detectBattery()
	if up, err := host.Uptime(); err == nil {
		m.UptimeSec = up
	}

	return m
}

func clamp(v, lo, hi float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func collectPartitions() []DiskPartitionInfo {
	parts, err := disk.Partitions(false)
	if err != nil {
		return nil
	}
	seen := make(map[string]bool)
	var out []DiskPartitionInfo
	for _, p := range parts {
		if seen[p.Mountpoint] {
			continue
		}
		// Skip pseudo/loop/snap filesystems on Linux
		if runtime.GOOS == "linux" {
			if strings.HasPrefix(p.Device, "/dev/loop") ||
				strings.HasPrefix(p.Mountpoint, "/snap") ||
				strings.HasPrefix(p.Mountpoint, "/boot/efi") {
				continue
			}
		}
		usage, err := disk.Usage(p.Mountpoint)
		if err != nil || usage.Total == 0 {
			continue
		}
		seen[p.Mountpoint] = true
		out = append(out, DiskPartitionInfo{
			Device:      p.Device,
			Mountpoint:  p.Mountpoint,
			Fstype:      p.Fstype,
			TotalGB:     round1(float64(usage.Total) / (1024 * 1024 * 1024)),
			UsedGB:      round1(float64(usage.Used) / (1024 * 1024 * 1024)),
			FreeGB:      round1(float64(usage.Free) / (1024 * 1024 * 1024)),
			UsedPercent: round1(clamp(usage.UsedPercent, 0, 100)),
		})
	}
	return out
}

func detectTemperature() (float64, string, bool) {
	temps, err := sensors.SensorsTemperatures()
	if err == nil && len(temps) > 0 {
		best := 0.0
		bestName := ""
		// Prefer CPU/Package/Tctl/Core sensors
		for _, t := range temps {
			if t.Temperature <= 0 || t.Temperature > 130 {
				continue
			}
			key := strings.ToLower(t.SensorKey)
			isCPU := strings.Contains(key, "package") ||
				strings.Contains(key, "tctl") ||
				strings.Contains(key, "tdie") ||
				strings.Contains(key, "core") ||
				strings.Contains(key, "cpu")
			if isCPU && t.Temperature > best {
				best = t.Temperature
				bestName = t.SensorKey
			}
		}
		if best > 0 {
			return best, bestName, true
		}
		// Fallback to any sane sensor
		for _, t := range temps {
			if t.Temperature > 5 && t.Temperature < 120 {
				return t.Temperature, t.SensorKey, true
			}
		}
	}
	return 0, "", false
}

func detectBattery() BatteryInfo {
	info := BatteryInfo{
		Present: false,
		Status:  "AC",
		Label:   "電源直供 / 無電池",
	}

	switch runtime.GOOS {
	case "linux":
		matches, _ := filepath.Glob("/sys/class/power_supply/BAT*")
		if len(matches) > 0 {
			batDir := matches[0]
			capBytes, err := os.ReadFile(filepath.Join(batDir, "capacity"))
			if err == nil {
				if pct, err := strconv.ParseFloat(strings.TrimSpace(string(capBytes)), 64); err == nil {
					info.Present = true
					info.Percent = clamp(pct, 0, 100)
					statBytes, _ := os.ReadFile(filepath.Join(batDir, "status"))
					info.Status = strings.TrimSpace(string(statBytes))
					info.Label = fmt.Sprintf("%.0f%% (%s)", info.Percent, translateBatStatus(info.Status))
				}
			}
		}
	case "darwin":
		out := runQuickCmd("pmset", "-g", "batt")
		if strings.Contains(out, "InternalBattery") {
			for _, token := range strings.Fields(out) {
				if strings.HasSuffix(token, "%;") || strings.HasSuffix(token, "%") {
					clean := strings.TrimRight(token, "%;")
					if pct, err := strconv.ParseFloat(clean, 64); err == nil {
						info.Present = true
						info.Percent = clamp(pct, 0, 100)
						status := "Discharging"
						if strings.Contains(out, "charging;") && !strings.Contains(out, "discharging;") {
							status = "Charging"
						} else if strings.Contains(out, "charged;") {
							status = "Full"
						}
						info.Status = status
						info.Label = fmt.Sprintf("%.0f%% (%s)", info.Percent, translateBatStatus(status))
						break
					}
				}
			}
		}
	case "windows":
		out := runQuickCmd("powershell", "-NoProfile", "-Command",
			"(Get-CimInstance -ClassName Win32_Battery | Select-Object -First 1 EstimatedChargeRemaining,BatteryStatus) | ForEach-Object { \"$($_.EstimatedChargeRemaining)|$($_.BatteryStatus)\" }")
		parts := strings.Split(strings.TrimSpace(out), "|")
		if len(parts) == 2 && parts[0] != "" {
			if pct, err := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64); err == nil {
				info.Present = true
				info.Percent = clamp(pct, 0, 100)
				status := "Discharging"
				if strings.TrimSpace(parts[1]) == "2" {
					status = "Charging"
				} else if pct >= 99 {
					status = "Full"
				}
				info.Status = status
				info.Label = fmt.Sprintf("%.0f%% (%s)", info.Percent, translateBatStatus(status))
			}
		}
	}
	return info
}

func translateBatStatus(s string) string {
	switch strings.ToLower(s) {
	case "charging":
		return "充電中"
	case "discharging":
		return "電池供電"
	case "full", "charged":
		return "已充滿"
	default:
		return "AC 供電"
	}
}

func (c *Collector) detectGPUs() []string {
	c.mu.Lock()
	if c.gpuDetected {
		res := append([]string(nil), c.cachedGPUs...)
		c.mu.Unlock()
		return res
	}
	c.mu.Unlock()

	var gpus []string
	// Try nvidia-smi first (works across Windows & Linux when NVIDIA GPU is installed)
	if out := runQuickCmd("nvidia-smi", "--query-gpu=name", "--format=csv,noheader"); out != "" {
		for _, line := range strings.Split(out, "\n") {
			if t := strings.TrimSpace(line); t != "" {
				gpus = append(gpus, t)
			}
		}
	}

	if len(gpus) == 0 {
		switch runtime.GOOS {
		case "windows":
			out := runQuickCmd("powershell", "-NoProfile", "-Command",
				"(Get-CimInstance Win32_VideoController).Name")
			for _, line := range strings.Split(out, "\n") {
				if t := strings.TrimSpace(line); t != "" {
					gpus = append(gpus, t)
				}
			}
		case "darwin":
			out := runQuickCmd("system_profiler", "SPDisplaysDataType")
			for _, line := range strings.Split(out, "\n") {
				t := strings.TrimSpace(line)
				if strings.HasPrefix(t, "Chipset Model:") {
					gpus = append(gpus, strings.TrimSpace(strings.TrimPrefix(t, "Chipset Model:")))
				}
			}
		case "linux":
			out := runQuickCmd("lspci")
			for _, line := range strings.Split(out, "\n") {
				if strings.Contains(line, "VGA compatible controller:") || strings.Contains(line, "3D controller:") {
					idx := strings.Index(line, ":")
					if idx >= 0 {
						rest := line[idx+1:]
						if idx2 := strings.Index(rest, ":"); idx2 >= 0 {
							gpus = append(gpus, strings.TrimSpace(rest[idx2+1:]))
						}
					}
				}
			}
		}
	}

	if len(gpus) == 0 {
		gpus = []string{"將透過瀏覽器 WebGL 偵測顯示卡"}
	}

	c.mu.Lock()
	c.cachedGPUs = gpus
	c.gpuDetected = true
	c.mu.Unlock()
	return gpus
}

func runQuickCmd(name string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return string(out)
}
