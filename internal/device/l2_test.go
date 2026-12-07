package device

import (
	"path/filepath"
	"strings"
	"testing"

	"clynos/internal/l2"
)

func TestPhysicalMACSurvivesConfigurationAndRecreation(t *testing.T) {
	path := filepath.Join(t.TempDir(), StartupFilename)
	profile := HardwareProfile{PortGroups: []PortGroup{{SpeedGbps: 100, Count: 2}, {SpeedGbps: 1, Count: 2}}}
	d, err := NewWithStartupIdentity("sw1", "SW1", "switch", 0, path, profile)
	if err != nil {
		t.Fatal(err)
	}
	before := d.State()
	d.SetHostname("Renamed")
	d.SetShutdown("GE02", true)
	d.SetDescription("HGE01", "Changed")
	if err := d.SaveStartup(); err != nil {
		t.Fatal(err)
	}
	for _, reboot := range []bool{false, true} {
		var other *Device
		if reboot {
			other, err = NewWithStartupIdentity("sw1", "Ignored", "switch", 0, path, profile)
		} else {
			other, err = NewWithIdentity("sw1", "Fresh-Container", "switch", 0, profile)
		}
		if err != nil {
			t.Fatal(err)
		}
		state := other.State()
		if state.MACAddress != before.MACAddress || state.BootID == before.BootID {
			t.Fatal(state)
		}
		for i, p := range state.Interfaces {
			if p.MACAddress != before.Interfaces[i].MACAddress || !l2.ValidPhysical(p.MACAddress) {
				t.Fatal(p)
			}
		}
	}
	// Reordering hardware groups must not renumber an existing NIC's identity.
	reversed := HardwareProfile{PortGroups: []PortGroup{{SpeedGbps: 1, Count: 2}, {SpeedGbps: 100, Count: 2}}}
	reordered, _ := NewWithIdentity("sw1", "Other", "switch", 0, reversed)
	for _, p := range d.Interfaces() {
		same, _ := reordered.Interface(p.Name)
		if same.MACAddress != p.MACAddress {
			t.Fatal("port order changed MAC", p.Name)
		}
	}
	if strings.Contains(d.RunningConfig(), "mac") {
		t.Fatal("physical identity leaked into editable config")
	}
	if text, _ := d.StartupConfig(); strings.Contains(text, "mac") {
		t.Fatal("physical identity requires persistence")
	}
	host, _ := NewWithIdentity("host1", "Host", "host", 2)
	seen := map[l2.Address]bool{d.MACAddress(): true, host.MACAddress(): true}
	for _, p := range append(d.Interfaces(), host.Interfaces()...) {
		if seen[p.MACAddress] {
			t.Fatal("duplicate physical address", p)
		}
		seen[p.MACAddress] = true
	}
}
