package device

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestStartupSaveAndBoot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", StartupFilename)
	d, err := NewWithStartup("from-flags", "switch", 4, path)
	if err != nil {
		t.Fatal(err)
	}
	if d.Hostname() != "from-flags" {
		t.Fatal("missing startup config must use flags")
	}
	if initial, err := d.StartupConfig(); err != nil || initial != d.RunningConfig() {
		t.Fatalf("first boot must persist defaults: %q, %v", initial, err)
	}
	d.SetHostname("Saved_SW1")
	d.SetDescription("XGE04", "Interface 04  to ClyNoS-SW02")
	d.SetShutdown("XGE04", true)
	saved := d.RunningConfig()
	if err := d.SaveStartup(); err != nil {
		t.Fatal(err)
	}
	info, err := d.StartupInfo()
	if err != nil || info.Mode().Perm() != 0600 || info.Size() != int64(len(saved)) {
		t.Fatalf("%v %v", info, err)
	}
	d.SetHostname("Unsaved")
	d.SetDescription("XGE04", "Unsaved description")
	d.SetShutdown("XGE04", false)
	if data, err := d.StartupConfig(); err != nil || data != saved {
		t.Fatal("running changes modified startup config", err)
	}
	rebooted, err := NewWithStartup("another-default", "switch", 4, path)
	if err != nil || rebooted.RunningConfig() != saved {
		t.Fatalf("boot did not load saved config: %v", err)
	}
	if err := d.SaveStartup(); err != nil {
		t.Fatal(err)
	}
	rebooted, err = NewWithStartup("default", "switch", 4, path)
	if err != nil || rebooted.RunningConfig() != d.RunningConfig() {
		t.Fatalf("overwrite failed: %v", err)
	}
	if _, err := NewWithStartup("default", "switch", 2, path); err == nil {
		t.Fatal("incompatible port count accepted")
	}
}

func TestInvalidStartupDoesNotPartiallyApply(t *testing.T) {
	d, _ := New("original", "switch", 4)
	d.SetDescription("XGE01", "Keep this config")
	before := d.RunningConfig()
	for _, text := range []string{
		"", "interface XGE01\n  shutdown\n", "hostname Changed\n\ninterface XGE99\n  shutdown\n",
		"hostname Changed\ninterface XGE01\n  description Valid\n  unsupported\n",
		"hostname Changed\nhostname Duplicate\n", "hostname Changed\ninterface XGE01\ninterface xge01\n",
		"hostname -bad\n", "hostname Changed\ninterface XGE01\n  description " + strings.Repeat("x", 257) + "\n",
	} {
		if err := d.applyConfig(text); err == nil || d.RunningConfig() != before {
			t.Fatalf("invalid config partially applied: %q", text)
		}
	}
	path := filepath.Join(t.TempDir(), StartupFilename)
	os.WriteFile(path, []byte("hostname Changed\ninterface XGE99\n"), 0600)
	if _, err := NewWithStartup("default", "switch", 4, path); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Fatal(err)
	}
	os.WriteFile(path, []byte(strings.Repeat("a", maxStartupSize+1)), 0600)
	if _, err := NewWithStartup("default", "switch", 4, path); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatal(err)
	}
	if _, err := NewWithStartup("default", "switch", 4, ""); err == nil {
		t.Fatal("empty startup path accepted")
	}
}

func TestSaveFailureAndTempCleanup(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, StartupFilename)
	d, err := NewWithStartup("lab", "switch", 4, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.SaveStartup(); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(path)
	backup := path + ".backup"
	if err := os.Rename(path, backup); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	d.SetHostname("new-name")
	if err := d.SaveStartup(); err == nil {
		t.Fatal("rename over directory unexpectedly succeeded")
	}
	if data, _ := os.ReadFile(backup); string(data) != string(before) {
		t.Fatal("saved data was corrupted")
	}
	if files, _ := filepath.Glob(filepath.Join(dir, ".startup-config-*")); len(files) != 0 {
		t.Fatal("temporary files left after failed save")
	}
	if _, err := d.StartupConfig(); err == nil {
		t.Fatal("directory read as startup config")
	}
	if _, err := d.StartupInfo(); err == nil {
		t.Fatal("directory listed as config file")
	}
	if _, err := NewWithStartup("lab", "switch", 4, path); err == nil {
		t.Fatal("startup accepted a directory")
	}
}

func TestConcurrentSaveAndRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), StartupFilename)
	d, _ := NewWithStartup("lab", "switch", 4, path)
	if err := d.SaveStartup(); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 6 {
		wg.Go(func() {
			for j := range 20 {
				switch i % 3 {
				case 0:
					d.SetDescription("XGE01", strings.Repeat("x", j))
					d.SetShutdown("XGE02", j%2 == 0)
				case 1:
					if err := d.SaveStartup(); err != nil {
						t.Error(err)
					}
				case 2:
					text, err := d.StartupConfig()
					if err != nil {
						t.Error(err)
						continue
					}
					parsed, _ := New("default", "switch", 4)
					if err := parsed.applyConfig(text); err != nil {
						t.Errorf("partial snapshot: %v", err)
					}
				}
			}
		})
	}
	wg.Wait()
}
