package cli

import (
	"bytes"
	"strings"
	"testing"

	"clynos/internal/device"
	"clynos/internal/telemetry"
)

func TestMACQueriesAcrossModesAndVLC(t *testing.T) {
	d, _ := device.NewWithIdentity("sw1", "SW1", "switch", 2)
	session := NewSession(d)
	for _, mode := range []string{"", "conf t", "int XGE01"} {
		if mode != "" {
			session.Execute(&bytes.Buffer{}, mode)
		}
		var b bytes.Buffer
		if _, ok := session.Execute(&b, "sho mac"); !ok {
			t.Fatal(b.String())
		}
		for _, want := range []string{"Physical MAC address", d.MACAddress().String(), d.Interfaces()[1].MACAddress.String(), "XGE02"} {
			if !strings.Contains(b.String(), want) {
				t.Fatal(b.String(), want)
			}
		}
		assertCRLF(t, b.String())
	}
	vlc := NewVLCSession(&testVLCView{snapshot: telemetry.Snapshot(d)})
	var b bytes.Buffer
	if _, ok := vlc.Execute(&b, "show mac-address"); !ok || !strings.Contains(b.String(), d.MACAddress().String()) || !strings.Contains(b.String(), "sw1") {
		t.Fatal(b.String())
	}
	assertCRLF(t, b.String())
}
