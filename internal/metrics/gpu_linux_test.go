package metrics

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLinuxGPUSelectsFirstReadableCard(t *testing.T) {
	root := t.TempDir()
	for _, card := range []string{"card0", "card1"} {
		dir := filepath.Join(root, card, "device")
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "gpu_busy_percent"), []byte("47\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	first := filepath.Join(root, "card0", "device", "mem_info_vram_used")
	second := filepath.Join(root, "card1", "device", "mem_info_vram_used")
	if err := os.WriteFile(second, []byte("2048\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"", "18446744073709551616", "1.5"} {
		if invalid != "" {
			if err := os.WriteFile(first, []byte(invalid), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if g, ok := readLinuxGPU(root); !ok || !g.Available || g.Source != "AMD sysfs" || g.Memory != 2048 || g.Name != "AMD card1" {
			t.Errorf("card0 memory %q masked valid card1: %+v", invalid, g)
		}
	}
	if err := os.WriteFile(first, []byte("0"), 0600); err != nil {
		t.Fatal(err)
	}
	if g, ok := readLinuxGPU(root); !ok || !g.Available || g.Memory != 0 || g.Name != "AMD card0" {
		t.Fatalf("lost measured zero: %+v", g)
	}
}
