//go:build darwin

package server

import (
	"context"
	"encoding/json"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/dustin/go-humanize"
)

type displaysInventory struct {
	Items []displayEntry `json:"SPDisplaysDataType"`
}

type displayEntry struct {
	Model      string `json:"sppci_model"`
	Name       string `json:"_name"`
	Vendor     string `json:"spdisplays_vendor"`
	Cores      string `json:"sppci_cores"`
	VRAM       string `json:"spdisplays_vram"`
	VRAMShared string `json:"spdisplays_vram_shared"`
}

// collectGPUs reads the display inventory because macOS has no sysctl or procfs
// equivalent for GPU model and core count.
func collectGPUs() []systemGPU {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "system_profiler", "-json", "SPDisplaysDataType").Output()
	if err != nil {
		return nil
	}
	var inventory displaysInventory
	if err := json.Unmarshal(output, &inventory); err != nil {
		return nil
	}
	gpus := make([]systemGPU, 0, len(inventory.Items))
	for _, item := range inventory.Items {
		name := item.Model
		if name == "" {
			name = item.Name
		}
		if name == "" {
			continue
		}
		gpu := systemGPU{Name: name}
		gpu.Vendor = strings.TrimPrefix(item.Vendor, "sppci_vendor_")
		gpu.Cores, _ = strconv.Atoi(item.Cores)
		vram := item.VRAM
		if vram == "" {
			vram = item.VRAMShared
		}
		if vram != "" {
			if bytes, err := humanize.ParseBytes(vram); err == nil {
				gpu.MemoryTotalBytes = bytes
			}
		}
		gpus = append(gpus, gpu)
	}
	return gpus
}
