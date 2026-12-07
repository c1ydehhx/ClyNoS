package device

import (
	"testing"
	"time"
)

func TestLeasedCarrierAndAdminFencing(t *testing.T) {
	d, _ := NewWithIdentity("s", "S", "switch", 2)
	boot := d.State().BootID
	ports := []LinkState{{"XGE01", 1, true}, {"XGE02", 1, false}}
	if err := d.ApplyLinkStates("s", boot, time.Second, ports); err != nil {
		t.Fatal(err)
	}
	if d.Interfaces()[0].Status != "up" || d.Interfaces()[1].Status != "down" || d.State().Interfaces[0].Revision != 1 {
		t.Fatal(d.Interfaces())
	}
	select {
	case <-d.Changes():
		t.Fatal("carrier created an admin event")
	default:
	}
	d.SetShutdown("XGE01", true)
	if err := d.ApplyLinkStates("s", boot, time.Second, ports); err == nil {
		t.Fatal("stale admin revision enabled port")
	}
	if d.Interfaces()[0].Status != "administratively down" {
		t.Fatal(d.Interfaces())
	}
	d.SetShutdown("XGE01", false)
	if d.Interfaces()[0].Status != "down" {
		t.Fatal("no shutdown reused stale carrier")
	}
	ports[0].Revision = 3
	if err := d.ApplyLinkStates("s", boot, time.Second, ports); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]LinkState{nil, {{"XGE01", 3, true}, {"XGE01", 3, true}}, {{"XGE99", 3, true}, {"XGE02", 1, false}}} {
		if err := d.ApplyLinkStates("s", boot, time.Second, bad); err == nil {
			t.Fatal("bad inventory accepted")
		}
		if d.Interfaces()[0].Status != "up" {
			t.Fatal("partial carrier application")
		}
	}
	for _, tc := range []struct {
		id, boot string
		lease    time.Duration
	}{{"wrong", boot, time.Second}, {"s", "old", time.Second}, {"s", boot, 0}, {"s", boot, MaxLinkLease + 1}} {
		if err := d.ApplyLinkStates(tc.id, tc.boot, tc.lease, ports); err == nil {
			t.Fatal("invalid request accepted")
		}
	}
	// Advance the deadline directly to avoid a timing-dependent lease test.
	d.mu.Lock()
	d.linkDeadline = time.Now().Add(-time.Second)
	d.mu.Unlock()
	if p, _ := d.Interface("xge01"); p.Status != "down" {
		t.Fatal("expired controller lease kept carrier up", p)
	}
}
func TestHardwareSpeedsInKbps(t *testing.T) {
	for _, speed := range []int{1, 10, 40, 100, 400, 800} {
		d, err := NewWithIdentity("s", "S", "switch", 0, HardwareProfile{[]PortGroup{{speed, 1}}})
		if err != nil {
			t.Fatal(err)
		}
		if d.State().Interfaces[0].SpeedKbps != uint64(speed)*1_000_000 {
			t.Fatal(d.State())
		}
	}
	d, _ := New("h", "host", 2)
	if d.State().Interfaces[0].SpeedKbps != 1_000_000 {
		t.Fatal(d.State())
	}
}
