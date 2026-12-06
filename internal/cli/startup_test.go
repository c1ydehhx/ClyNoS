package cli

import (
	"bytes"
	"clynos/internal/device"
	"path/filepath"
	"strings"
	"testing"
)

func TestInterfaceJumpAndStartupCommands(t *testing.T) {
	path := filepath.Join(t.TempDir(), device.StartupFilename)
	d, err := device.NewWithStartup("lab", "switch", 8, path)
	if err != nil {
		t.Fatal(err)
	}
	s := NewSession(d)
	exec := func(input string, ok bool) string {
		t.Helper()
		var b bytes.Buffer
		if _, got := s.Execute(&b, input); got != ok {
			t.Fatalf("%q: ok=%v output=%q", input, got, b.String())
		}
		assertCRLF(t, b.String())
		return b.String()
	}
	if out := exec("dir", true); !strings.Contains(out, device.StartupFilename) {
		t.Fatal(out)
	}
	if out := exec("cat startup-config.cfg", true); out != strings.ReplaceAll(d.RunningConfig(), "\n", "\r\n") {
		t.Fatal("first boot startup differs from defaults", out)
	}
	exec("copy", false)
	exec("copy run", false)
	exec("conf t", true)
	exec("int XGE01", true)
	exec("desc First interface", true)
	exec("int xge07", true)
	exec("desc Seventh interface", true)
	exec("shutdown", true)
	if s.Prompt() != "lab(config-if)# " {
		t.Fatal(s.Prompt())
	}
	if out := exec("int XGE99", false); !strings.Contains(out, "unknown interface") {
		t.Fatal(out)
	}
	exec("no shutdown", true)
	first, _ := d.Interface("XGE01")
	seventh, _ := d.Interface("XGE07")
	if first.Description != "First interface" || seventh.Description != "Seventh interface" || seventh.Shutdown {
		t.Fatal(first, seventh)
	}
	if out := exec("?", true); !strings.Contains(out, "interface <interface>") {
		t.Fatal(out)
	}
	exec("end", true)
	if out := exec("copy run start", true); !strings.Contains(out, "Copy complete") {
		t.Fatal(out)
	}
	saved := strings.ReplaceAll(d.RunningConfig(), "\n", "\r\n")
	for _, input := range []string{"cat startup-config.cfg", "show start"} {
		if out := exec(input, true); out != saved {
			t.Fatal(out)
		}
	}
	if out := exec("dir", true); !strings.Contains(out, device.StartupFilename) || !strings.Contains(out, "Size (bytes)") {
		t.Fatal(out)
	}
	exec("conf t", true)
	exec("hostname Unsaved", true)
	if out := exec("cat startup-config.cfg", true); out != saved {
		t.Fatal("cat read the running config")
	}
	exec("copy running-config startup-config", true)
	if out := exec("show startup-config", true); !strings.Contains(out, "hostname Unsaved") {
		t.Fatal(out)
	}
	for _, input := range []string{"cat /etc/passwd", "cat ../startup-config.cfg", "cat ssh_host_ed25519_key"} {
		exec(input, false)
	}
	rebooted, err := device.NewWithStartup("default", "switch", 8, path)
	if err != nil || rebooted.RunningConfig() != d.RunningConfig() {
		t.Fatalf("saved CLI configuration did not boot: %v", err)
	}
}
