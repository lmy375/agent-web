//go:build linux

package server

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// collectGPUs prefers nvidia-smi, which reports model, memory and driver in
// one line, and falls back to lspci for every other vendor.
func collectGPUs() []systemGPU {
	if gpus := nvidiaGPUs(); len(gpus) > 0 {
		return gpus
	}
	return pciGPUs()
}

func nvidiaGPUs() []systemGPU {
	path, err := lookPath("nvidia-smi")
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, path,
		"--query-gpu=name,memory.total,driver_version",
		"--format=csv,noheader,nounits").Output()
	if err != nil {
		return nil
	}
	var gpus []systemGPU
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		fields := strings.Split(line, ",")
		if len(fields) < 3 {
			continue
		}
		name := strings.TrimSpace(fields[0])
		if name == "" {
			continue
		}
		memoryMiB, _ := strconv.ParseUint(strings.TrimSpace(fields[1]), 10, 64)
		gpus = append(gpus, systemGPU{
			Name:             name,
			Vendor:           "NVIDIA",
			MemoryTotalBytes: memoryMiB << 20,
			Driver:           strings.TrimSpace(fields[2]),
		})
	}
	return gpus
}

func pciGPUs() []systemGPU {
	path, err := lookPath("lspci")
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, path).Output()
	if err != nil {
		return nil
	}
	var gpus []systemGPU
	for _, line := range strings.Split(string(output), "\n") {
		if !strings.Contains(line, "VGA compatible controller") &&
			!strings.Contains(line, "3D controller") &&
			!strings.Contains(line, "Display controller") {
			continue
		}
		_, name, found := strings.Cut(line, ": ")
		if !found || strings.TrimSpace(name) == "" {
			continue
		}
		gpus = append(gpus, systemGPU{Name: strings.TrimSpace(name)})
	}
	return gpus
}

func lookPath(name string) (string, error) {
	if path, err := exec.LookPath(name); err == nil {
		return path, nil
	}
	// Services started outside a login shell often miss sbin directories.
	return exec.LookPath("/usr/sbin/" + name)
}
