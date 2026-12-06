package device

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func mixedProfile() HardwareProfile {
	return HardwareProfile{PortGroups: []PortGroup{{SpeedGbps: 100, Count: 48}, {SpeedGbps: 1, Count: 4}}}
}

func TestHardwareSpeedsAndNumbering(t *testing.T) {
	profile, err := ParseHardwareProfile(`{"port_groups":[{"speed_gbps":100,"count":2},{"speed_gbps":1,"count":1},{"speed_gbps":10,"count":1},{"speed_gbps":40,"count":1},{"speed_gbps":400,"count":1},{"speed_gbps":800,"count":1},{"speed_gbps":100,"count":1}]}`)
	if err != nil {
		t.Fatal(err)
	}
	d, err := NewWithIdentity("sw1", "SW1", "switch", 0, profile)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"HGE01", "HGE02", "GE01", "XGE01", "FGE01", "FHGE01", "EHGE01", "HGE03"}
	speeds := []string{"100 Gbps", "100 Gbps", "1 Gbps", "10 Gbps", "40 Gbps", "400 Gbps", "800 Gbps", "100 Gbps"}
	for i, p := range d.Interfaces() {
		if p.Name != names[i] || p.Speed != speeds[i] || p.Shutdown || p.Status != "down" || p.Revision != 1 {
			t.Fatalf("interface %d: %+v", i, p)
		}
		if _, err := d.Interface(strings.ToLower(p.Name)); err != nil {
			t.Fatal(err)
		}
	}
	profile.PortGroups[0].Count = 1
	if len(d.Interfaces()) != len(names) {
		t.Fatal("caller changed instantiated hardware")
	}
	maximum := HardwareProfile{PortGroups: []PortGroup{{SpeedGbps: 800, Count: MaxInterfaces}}}
	d, err = NewWithIdentity("sw1", "SW1", "switch", 0, maximum)
	if err != nil || len(d.Interfaces()) != 256 || d.Interfaces()[255].Name != "EHGE256" {
		t.Fatalf("maximum hardware: %v", err)
	}
}

func TestInvalidHardwareProfiles(t *testing.T) {
	for _, input := range []string{
		``, `null`, `{}`, `[]`, `{"port_groups":[]}`, `{"port_groups":null}`,
		`{"port_groups":[{}]}`, `{"port_groups":[{"speed_gbps":25,"count":1}]}`,
		`{"port_groups":[{"speed_gbps":-1,"count":1}]}`,
		`{"port_groups":[{"speed_gbps":10,"count":0}]}`,
		`{"port_groups":[{"speed_gbps":10,"count":-1}]}`,
		`{"port_groups":[{"speed_gbps":10,"count":257}]}`,
		`{"port_groups":[{"speed_gbps":10,"count":256},{"speed_gbps":1,"count":1}]}`,
		`{"port_groups":[{"speed_gbps":100,"count":1.5}]}`,
		`{"port_groups":[{"speed_gbps":"100","count":1}]}`,
		`{"port_groups":[{"speed_gbps":100,"count":1,"typo":1}]}`,
		`{"port_groups":[{"speed_gbps":100,"count":1}],"typo":1}`,
		`{"port_groups":[{"speed_gbps":100,"count":1}]} {}`,
		`{"port_groups":[{"speed_gbps":100,"count":1}]} invalid`,
		strings.Repeat(" ", 64*1024+1),
	} {
		t.Run(fmt.Sprintf("case-%d", len(input))+input[:min(len(input), 80)], func(t *testing.T) {
			if _, err := ParseHardwareProfile(input); err == nil {
				t.Fatalf("invalid profile accepted: %.120q", input)
			}
		})
	}
	for _, tc := range []struct {
		kind     string
		ports    int
		profiles []HardwareProfile
	}{
		{"host", 0, []HardwareProfile{mixedProfile()}},
		{"switch", 8, []HardwareProfile{mixedProfile()}},
		{"switch", 0, []HardwareProfile{{}}},
		{"switch", 0, []HardwareProfile{mixedProfile(), mixedProfile()}},
	} {
		if _, err := NewWithIdentity("sw1", "SW1", tc.kind, tc.ports, tc.profiles...); err == nil {
			t.Fatalf("invalid constructor settings accepted: %+v", tc)
		}
	}
}

func TestMixedHardwareStartup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", StartupFilename)
	d, err := NewWithStartupIdentity("sw1", "SW1", "switch", 0, path, mixedProfile())
	if err != nil {
		t.Fatal(err)
	}
	var want strings.Builder
	want.WriteString("hostname SW1\n")
	for _, group := range []struct {
		prefix string
		count  int
	}{{"HGE", 48}, {"GE", 4}} {
		for n := 1; n <= group.count; n++ {
			fmt.Fprintf(&want, "\ninterface %s%02d\n  no shutdown\n", group.prefix, n)
		}
	}
	if text, err := d.StartupConfig(); err != nil || text != want.String() || text != d.RunningConfig() {
		t.Fatalf("incorrect initial defaults: %q, %v", text, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("startup permissions: %v, %v", info, err)
	}
	d.SetHostname("Saved-SW1")
	d.SetShutdown("hge48", true)
	d.SetDescription("ge04", "Low speed port")
	if err := d.SaveStartup(); err != nil {
		t.Fatal(err)
	}
	saved := d.RunningConfig()
	d.SetDescription("HGE01", "Discard on reboot")
	rebooted, err := NewWithStartupIdentity("sw1", "Ignored", "switch", 0, path, mixedProfile())
	if err != nil {
		t.Fatal(err)
	}
	if rebooted.RunningConfig() != saved || rebooted.State().DeviceID != "sw1" || rebooted.State().BootID == d.State().BootID {
		t.Fatal("saved config/identity did not survive reboot")
	}
	for _, p := range rebooted.Interfaces() {
		wantSpeed := "100 Gbps"
		if strings.HasPrefix(p.Name, "GE") {
			wantSpeed = "1 Gbps"
		}
		if p.Speed != wantSpeed || p.Revision != 1 {
			t.Fatalf("incorrect restored hardware: %+v", p)
		}
	}
	if _, err := NewWithStartupIdentity("sw1", "SW1", "switch", 8, path); err == nil {
		t.Fatal("incompatible hardware must fail startup")
	}
	if text, _ := os.ReadFile(path); string(text) != saved {
		t.Fatal("existing startup was overwritten")
	}
	// Missing interface blocks keep hardware defaults, rather than inventing XGE ports.
	if err := os.WriteFile(path, []byte("hostname Partial\ninterface GE04\n  shutdown\n"), 0600); err != nil {
		t.Fatal(err)
	}
	partial, err := NewWithStartupIdentity("sw1", "SW1", "switch", 0, path, mixedProfile())
	if err != nil {
		t.Fatal(err)
	}
	if len(partial.Interfaces()) != 52 || partial.Interfaces()[0].Name != "HGE01" || partial.Interfaces()[51].Status != "administratively down" {
		t.Fatal(partial.Interfaces())
	}
}

func TestConcurrentDefaultStartupCreation(t *testing.T) {
	path := filepath.Join(t.TempDir(), StartupFilename)
	var wg sync.WaitGroup
	devices := make([]*Device, 12)
	for i := range devices {
		wg.Go(func() {
			var err error
			devices[i], err = NewWithStartupIdentity("sw1", fmt.Sprintf("SW%d", i), "switch", 0, path, mixedProfile())
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range devices {
		if d == nil || d.RunningConfig() != string(text) {
			t.Fatal("concurrent initialization saw different defaults")
		}
	}
	if files, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".startup-config-*")); len(files) != 0 {
		t.Fatal("initialization left temporary files", files)
	}
	if _, err := NewWithStartupIdentity("sw1", "SW1", "switch", 0, filepath.Join(path, StartupFilename), mixedProfile()); err == nil {
		t.Fatal("unwritable initial startup location accepted")
	}
}
