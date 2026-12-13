package metrics

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"rockshinops/internal/localization"
)

func hideCommandWindow(cmd *exec.Cmd) {}

func readDriverGPU() (GPU, bool) {
	return readLinuxGPU("/sys/class/drm")
}

func readLinuxGPU(root string) (GPU, bool) {
	devices, err := filepath.Glob(filepath.Join(root, "card[0-9]*/device/gpu_busy_percent"))
	if err != nil || len(devices) == 0 {
		return GPU{}, false
	}
	var gpu GPU
	for _, path := range devices {
		gpu = readLinuxCard(path)
		if gpu.Available {
			break
		}
	}
	return gpu, true
}

func readLinuxCard(path string) GPU {
	device := filepath.Dir(path)
	g := GPU{Name: "AMD " + filepath.Base(filepath.Dir(device)), Source: "AMD sysfs"}
	if name, err := os.ReadFile(filepath.Join(device, "product_name")); err == nil {
		g.Name = strings.TrimSpace(string(name))
	}
	usage, err := readSysNumber(path)
	if err != nil {
		g.Error = err.Error()
		return g
	}
	data, err := os.ReadFile(filepath.Join(device, "mem_info_vram_used"))
	if err != nil {
		g.Error = err.Error()
		return g
	}
	memory, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64)
	if usage < 0 || usage > 100 || err != nil {
		g.Error = localization.T("Invalid GPU counters")
		return g
	}
	g.Usage = usage
	g.Memory = memory
	g.Available = true
	return g
}
