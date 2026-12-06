package device

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestDeviceIDValidation(t *testing.T) {
	for _, id := range []string{"s", "sw1", "lab_sw-01.example", strings.Repeat("s", 128)} {
		d, err := NewWithIdentity(id, "Different-Hostname", "switch", 2)
		if err != nil || d.State().DeviceID != id || d.Hostname() != "Different-Hostname" {
			t.Fatalf("valid device_id %q rejected: %v", id, err)
		}
	}
	for _, id := range []string{"", "bad id", "-bad", "_bad", "sw/1", "主機", strings.Repeat("s", 129)} {
		_, err := NewWithIdentity(id, "Valid-Hostname", "switch", 2)
		if err == nil || !strings.Contains(err.Error(), "invalid device_id") || strings.Contains(err.Error(), "hostname") {
			t.Fatalf("device_id %q needs a field-specific validation error: %v", id, err)
		}
	}
	_, err := NewWithIdentity("valid-id", "bad hostname", "switch", 2)
	if err == nil || !strings.Contains(err.Error(), "invalid hostname") || strings.Contains(err.Error(), "device_id") {
		t.Fatalf("hostname validation should remain independent: %v", err)
	}
}

func TestStateIdentityAndRevision(t *testing.T) {
	d, err := NewWithIdentity("sw1", "SW1", "switch", 2)
	if err != nil {
		t.Fatal(err)
	}
	first := d.State()
	if _, err := uuid.Parse(first.BootID); err != nil {
		t.Fatal(err)
	}
	if first.DeviceID != "sw1" || first.Interfaces[0].Revision != 1 || first.Interfaces[0].Shutdown {
		t.Fatal(first)
	}
	d.SetHostname("Renamed")
	d.SetShutdown("XGE01", false)
	if d.State().DeviceID != "sw1" || d.State().BootID != first.BootID || d.State().Interfaces[0].Revision != 1 {
		t.Fatal("identity or no-op revision changed")
	}
	d.SetDescription("XGE01", "Core link")
	d.SetShutdown("XGE01", true)
	d.SetShutdown("XGE01", true)
	s := d.State()
	if s.Interfaces[0].Revision != 3 || !s.Interfaces[0].Shutdown || s.Interfaces[1].Revision != 1 {
		t.Fatal(s)
	}
	d.SetShutdown("XGE01", false)
	if d.State().Interfaces[0].Revision != 4 {
		t.Fatal(d.State())
	}
	s.Interfaces[0].Revision = 99
	if d.State().Interfaces[0].Revision != 4 {
		t.Fatal("snapshot mutated device")
	}
	path := filepath.Join(t.TempDir(), StartupFilename)
	saved, _ := NewWithStartupIdentity("sw1", "initial", "switch", 2, path)
	saved.SetHostname("Saved")
	saved.SetShutdown("XGE02", true)
	if err := saved.SaveStartup(); err != nil {
		t.Fatal(err)
	}
	booted, err := NewWithStartupIdentity("sw1", "initial", "switch", 2, path)
	if err != nil {
		t.Fatal(err)
	}
	state := booted.State()
	if state.DeviceID != "sw1" || state.Hostname != "Saved" || state.BootID == saved.State().BootID || state.Interfaces[1].Revision != 1 || !state.Interfaces[1].Shutdown {
		t.Fatal(state)
	}
}
func TestChangesNeverBlockAndOverflowIsAtomic(t *testing.T) {
	d, _ := New("lab", "switch", 2)
	done := make(chan struct{})
	go func() {
		for i := range 2000 {
			d.SetShutdown("XGE01", i%2 == 0)
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("configuration blocked on notifications")
	}
	if state := d.State(); state.Interfaces[0].Revision != 2001 || state.Interfaces[0].Shutdown {
		t.Fatal(state)
	}
	d.mu.Lock()
	d.interfaces[0].Revision = ^uint64(0)
	d.mu.Unlock()
	if err := d.SetShutdown("XGE01", true); err == nil || d.State().Interfaces[0].Shutdown {
		t.Fatal("overflow wrapped revision or changed state")
	}
}
