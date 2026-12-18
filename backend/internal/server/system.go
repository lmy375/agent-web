package server

import (
	"fmt"
	"math"
	"net/http"
	"os"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/host"
	"github.com/shirou/gopsutil/v4/mem"

	"github.com/lmy375/agent-web/agent-one/protocol"
)

type systemSnapshot struct {
	Host   systemHost   `json:"host"`
	CPU    systemCPU    `json:"cpu"`
	Memory systemMemory `json:"memory"`
	Disks  []systemDisk `json:"disks"`
	GPUs   []systemGPU  `json:"gpus"`
}

type systemHost struct {
	Hostname string `json:"hostname"`
	OS       string `json:"os"`
	Version  string `json:"version"`
	Kernel   string `json:"kernel"`
	Arch     string `json:"arch"`
	Uptime   uint64 `json:"uptime_seconds"`
}

type systemCPU struct {
	Model         string    `json:"model"`
	PhysicalCores int       `json:"physical_cores"`
	LogicalCores  int       `json:"logical_cores"`
	UsagePercent  float64   `json:"usage_percent"`
	PerCore       []float64 `json:"per_core"`
}

type systemMemory struct {
	TotalBytes     uint64 `json:"total_bytes"`
	UsedBytes      uint64 `json:"used_bytes"`
	AvailableBytes uint64 `json:"available_bytes"`
	SwapTotalBytes uint64 `json:"swap_total_bytes"`
	SwapUsedBytes  uint64 `json:"swap_used_bytes"`
}

type systemDisk struct {
	Mount       string  `json:"mount"`
	Device      string  `json:"device"`
	Filesystem  string  `json:"filesystem"`
	TotalBytes  uint64  `json:"total_bytes"`
	UsedBytes   uint64  `json:"used_bytes"`
	FreeBytes   uint64  `json:"free_bytes"`
	UsedPercent float64 `json:"used_percent"`
}

type systemGPU struct {
	Name             string `json:"name"`
	Vendor           string `json:"vendor,omitempty"`
	Cores            int    `json:"cores,omitempty"`
	MemoryTotalBytes uint64 `json:"memory_total_bytes,omitempty"`
	Driver           string `json:"driver,omitempty"`
}

// systemCollector keeps the parts of the snapshot that are expensive to read or
// constant for the life of the process. GPU inventory comes from a slow tool
// (system_profiler) or a subprocess, so it is collected once; CPU percentages
// come from gopsutil's own sampling baseline, refreshed on every request.
type systemCollector struct {
	mu       sync.Mutex
	gpus     []systemGPU
	gpuKnown bool
}

func (c *systemCollector) gpuInfo() []systemGPU {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.gpuKnown {
		c.gpus = collectGPUs()
		c.gpuKnown = true
	}
	if c.gpus == nil {
		return []systemGPU{}
	}
	return slices.Clone(c.gpus)
}

func (c *systemCollector) Snapshot() (systemSnapshot, error) {
	hostInfo, err := host.Info()
	if err != nil {
		return systemSnapshot{}, fmt.Errorf("read host info: %w", err)
	}
	arch := hostInfo.KernelArch
	if arch == "" {
		arch = runtime.GOARCH
	}
	hostPart := systemHost{
		Hostname: hostInfo.Hostname,
		OS:       osDisplayName(hostInfo),
		Version:  hostInfo.PlatformVersion,
		Kernel:   hostInfo.KernelVersion,
		Arch:     arch,
		Uptime:   hostInfo.Uptime,
	}

	cpuPart, err := collectCPU()
	if err != nil {
		return systemSnapshot{}, err
	}
	memoryPart, err := collectMemory()
	if err != nil {
		return systemSnapshot{}, err
	}
	disks, err := collectDisks()
	if err != nil {
		return systemSnapshot{}, err
	}
	return systemSnapshot{
		Host:   hostPart,
		CPU:    cpuPart,
		Memory: memoryPart,
		Disks:  disks,
		GPUs:   c.gpuInfo(),
	}, nil
}

func collectCPU() (systemCPU, error) {
	infos, err := cpu.Info()
	if err != nil {
		return systemCPU{}, fmt.Errorf("read cpu info: %w", err)
	}
	model := ""
	for _, info := range infos {
		if info.ModelName != "" {
			model = info.ModelName
			break
		}
		if info.Model != "" && model == "" {
			model = info.Model
		}
	}
	physical, err := cpu.Counts(false)
	if err != nil {
		return systemCPU{}, fmt.Errorf("count physical cores: %w", err)
	}
	logical, err := cpu.Counts(true)
	if err != nil {
		return systemCPU{}, fmt.Errorf("count logical cores: %w", err)
	}
	usage, err := cpu.Percent(0, false)
	if err != nil {
		return systemCPU{}, fmt.Errorf("sample cpu usage: %w", err)
	}
	perCore, err := cpu.Percent(0, true)
	if err != nil {
		return systemCPU{}, fmt.Errorf("sample per-core usage: %w", err)
	}
	total := 0.0
	if len(usage) > 0 {
		total = usage[0]
	}
	cores := make([]float64, len(perCore))
	for i, value := range perCore {
		cores[i] = roundPercent(value)
	}
	return systemCPU{
		Model:         model,
		PhysicalCores: physical,
		LogicalCores:  logical,
		UsagePercent:  roundPercent(total),
		PerCore:       cores,
	}, nil
}

func collectMemory() (systemMemory, error) {
	vm, err := mem.VirtualMemory()
	if err != nil {
		return systemMemory{}, fmt.Errorf("read memory: %w", err)
	}
	swap, err := mem.SwapMemory()
	if err != nil {
		return systemMemory{}, fmt.Errorf("read swap: %w", err)
	}
	return systemMemory{
		TotalBytes:     vm.Total,
		UsedBytes:      vm.Used,
		AvailableBytes: vm.Available,
		SwapTotalBytes: swap.Total,
		SwapUsedBytes:  swap.Used,
	}, nil
}

// collectDisks lists mounted filesystems with usable capacity. Kernel and
// in-memory filesystems are skipped.

func collectDisks() ([]systemDisk, error) {
	partitions, err := disk.Partitions(false)
	if err != nil {
		return nil, fmt.Errorf("list partitions: %w", err)
	}
	if !hasRootPartition(partitions) {
		// Inside a container the root filesystem is an overlay that the default
		// physical-filesystem filter drops, so retry with every mount listed.
		all, err := disk.Partitions(true)
		if err != nil {
			return nil, fmt.Errorf("list all partitions: %w", err)
		}
		partitions = all
	}
	// macOS mounts the data volume separately and exposes a small read-only
	// system volume as "/"; the container's real usage lives on the data volume.
	var dataVolume *disk.PartitionStat
	for i := range partitions {
		if partitions[i].Mountpoint == "/System/Volumes/Data" {
			dataVolume = &partitions[i]
			break
		}
	}
	disks := make([]systemDisk, 0, len(partitions))
	for _, partition := range partitions {
		if partition.Mountpoint == "/System/Volumes/Data" || !visiblePartition(partition) {
			continue
		}
		source := partition
		if partition.Mountpoint == "/" && dataVolume != nil {
			source = *dataVolume
		}
		usage, usageErr := disk.Usage(source.Mountpoint)
		if usageErr != nil || usage.Total == 0 {
			continue
		}
		disks = append(disks, systemDisk{
			Mount:       partition.Mountpoint,
			Device:      source.Device,
			Filesystem:  partition.Fstype,
			TotalBytes:  usage.Total,
			UsedBytes:   usage.Used,
			FreeBytes:   usage.Free,
			UsedPercent: roundPercent(usage.UsedPercent),
		})
	}
	sort.SliceStable(disks, func(i, j int) bool {
		if (disks[i].Mount == "/") != (disks[j].Mount == "/") {
			return disks[i].Mount == "/"
		}
		return disks[i].Mount < disks[j].Mount
	})
	return disks, nil
}

func hasRootPartition(partitions []disk.PartitionStat) bool {
	for _, partition := range partitions {
		if partition.Mountpoint == "/" {
			return true
		}
	}
	return false
}

func visiblePartition(partition disk.PartitionStat) bool {
	switch partition.Fstype {
	case "autofs", "binfmt_misc", "bpf", "cgroup", "cgroup2", "configfs", "debugfs",
		"devfs", "devpts", "devtmpfs", "efivarfs", "fuse.gvfsd-fuse", "fuse.lxcfs",
		"fuse.portal", "hugetlbfs", "mqueue", "nsfs", "proc", "pstore", "ramfs",
		"rpc_pipefs", "securityfs", "squashfs", "sysfs", "tmpfs", "tracefs":
		return false
	}
	if (partition.Fstype == "overlay" || partition.Fstype == "aufs") && partition.Mountpoint != "/" {
		return false
	}
	switch partition.Mountpoint {
	case "/dev", "/proc", "/sys", "/run":
		return false
	}
	if strings.HasPrefix(partition.Mountpoint, "/System/Volumes/") || strings.HasPrefix(partition.Mountpoint, "/snap/") {
		return false
	}
	info, err := os.Stat(partition.Mountpoint)
	return err == nil && info.IsDir()
}

func osDisplayName(info *host.InfoStat) string {
	switch info.OS {
	case "darwin":
		return "macOS"
	case "windows":
		return "Windows"
	}
	if info.Platform == "" {
		return info.OS
	}
	return strings.ToUpper(info.Platform[:1]) + info.Platform[1:]
}

func roundPercent(value float64) float64 {
	return math.Round(value*10) / 10
}

func (s *Server) systemInfo(w http.ResponseWriter, _ *http.Request) {
	snapshot, err := s.system.Snapshot()
	if err != nil {
		protocol.WriteError(w, protocol.Errorf(protocol.CodeInternal, "cannot read system info: %v", err))
		return
	}
	writeJSON(w, http.StatusOK, snapshot)
}
