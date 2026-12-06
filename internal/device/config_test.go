package device

import (
	"strings"
	"sync"
	"testing"
)

func TestRunningConfig(t *testing.T) {
	d, _ := New("ClyNoS-SW1", "switch", 4)
	if err := d.SetDescription("xge04", "Interface 04 to ClyNoS-SW02"); err != nil {
		t.Fatal(err)
	}
	want := "hostname ClyNoS-SW1\n\ninterface XGE01\n  no shutdown\n\ninterface XGE02\n  no shutdown\n\ninterface XGE03\n  no shutdown\n\ninterface XGE04\n  description Interface 04 to ClyNoS-SW02\n  no shutdown\n"
	if got := d.RunningConfig(); got != want {
		t.Fatalf("unexpected config:\n%s", got)
	}
	d.SetShutdown("XGE01", true)
	p, _ := d.Interface("XGE01")
	if !p.Shutdown || p.Status != "administratively down" {
		t.Fatal(p)
	}
	if !strings.Contains(d.RunningConfig(), "interface XGE01\n  shutdown\n") {
		t.Fatal(d.RunningConfig())
	}
	d.SetShutdown("XGE01", false)
	p, _ = d.Interface("XGE01")
	if p.Shutdown || p.Status != "down" {
		t.Fatal("no shutdown must not claim an unconnected port is up")
	}
	d.SetDescription("XGE04", "")
	if strings.Contains(d.RunningConfig(), "description") {
		t.Fatal("description was not removed")
	}
}

func TestInterfaceValidationAndSnapshots(t *testing.T) {
	d, _ := New("lab", "switch", 12)
	copy := d.Interfaces()
	copy[0].Description = "mutated"
	if p, _ := d.Interface("XGE01"); p.Description != "" {
		t.Fatal("snapshot mutated device")
	}
	if d.Interfaces()[9].Name != "XGE10" {
		t.Fatal("ports must stay in numeric order")
	}
	before := d.RunningConfig()
	for _, name := range []string{"XGE00", "XGE13", "XGE1", "eth1", ""} {
		if _, err := d.Interface(name); err == nil {
			t.Fatal(name)
		}
		if err := d.SetShutdown(name, true); err == nil {
			t.Fatal(name)
		}
		if err := d.SetDescription(name, "text"); err == nil {
			t.Fatal(name)
		}
	}
	for _, description := range []string{"injected\nshutdown", "bad\rtext", "bad\x1b[31m", strings.Repeat("x", 257)} {
		if err := d.SetDescription("XGE01", description); err == nil {
			t.Fatal("invalid description accepted")
		}
	}
	if d.RunningConfig() != before {
		t.Fatal("invalid input changed configuration")
	}
	if err := d.SetDescription("XGE01", strings.Repeat("x", 256)); err != nil {
		t.Fatal(err)
	}
	host, _ := New("host", "host", 2)
	if host.Interfaces()[0].Name != "eth1" || host.Interfaces()[0].Speed != "1 Gbps" {
		t.Fatal("host port naming changed")
	}
}

func TestConcurrentInterfaceConfiguration(t *testing.T) {
	d, _ := New("lab", "switch", 4)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for j := range 100 {
				switch i % 4 {
				case 0:
					if err := d.SetDescription("XGE01", "Link to Core"); err != nil {
						t.Error(err)
					}
				case 1:
					if err := d.SetShutdown("XGE01", j%2 == 0); err != nil {
						t.Error(err)
					}
				case 2:
					d.RunningConfig()
				case 3:
					d.Interfaces()
					d.Interface("XGE01")
				}
			}
		})
	}
	wg.Wait()
}

func TestInterfaceConfig(t *testing.T) {
	d, _ := New("lab", "switch", 4)
	d.SetDescription("XGE01", "Link to Core")
	d.SetShutdown("XGE01", true)
	for _, tc := range []struct{ name, want string }{
		{"xge01", "interface XGE01\n  description Link to Core\n  shutdown\n"},
		{"XGE02", "interface XGE02\n  no shutdown\n"},
	} {
		got, err := d.InterfaceConfig(tc.name)
		if err != nil || got != tc.want {
			t.Fatalf("%s: %q %v", tc.name, got, err)
		}
		if !strings.Contains(d.RunningConfig(), got) {
			t.Fatal("single-interface output differs from full config")
		}
	}
	before := d.RunningConfig()
	if text, err := d.InterfaceConfig("XGE99"); err == nil || text != "" || d.RunningConfig() != before {
		t.Fatal("invalid query changed config")
	}
	host, _ := New("host1", "host", 2)
	if got, err := host.InterfaceConfig("ETH1"); err != nil || got != "interface eth1\n  no shutdown\n" {
		t.Fatalf("%q %v", got, err)
	}
}
