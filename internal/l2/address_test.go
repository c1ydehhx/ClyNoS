package l2

import (
	"fmt"
	"testing"
)

func TestStablePhysicalAddresses(t *testing.T) {
	if got := DeviceAddress("sw1").String(); got != "3e:d8:d3:a3:13:d5" {
		t.Fatal("device MAC allocation changed", got)
	}
	if got := InterfaceAddress("sw1", "GE01").String(); got != "32:74:ca:d4:09:1c" {
		t.Fatal("interface MAC allocation changed", got)
	}
	if InterfaceAddress("sw1", "GE01") != InterfaceAddress("sw1", "ge01") {
		t.Fatal("interface case changed MAC")
	}
	seen := make(map[Address]bool)
	for n := range 32 {
		id := fmt.Sprintf("device-%d", n)
		addresses := []Address{DeviceAddress(id)}
		for port := 1; port <= 256; port++ {
			addresses = append(addresses, InterfaceAddress(id, fmt.Sprintf("GE%02d", port)))
		}
		for _, a := range addresses {
			if seen[a] || !a.IsUnicast() || !a.IsLocallyAdministered() || !ValidPhysical(a.String()) {
				t.Fatal("invalid or duplicate physical identity", a)
			}
			seen[a] = true
			parsed, err := Parse(a.String())
			if err != nil || parsed != a {
				t.Fatal(a, parsed, err)
			}
		}
	}
	original := DeviceAddress("sw1")
	copy := original
	copy[0] = 0
	if DeviceAddress("sw1") != original {
		t.Fatal("address value leaked mutable storage")
	}
}
func TestEthernetAddressClasses(t *testing.T) {
	if Broadcast().String() != "ff:ff:ff:ff:ff:ff" || Broadcast().IsUnicast() || (Address{}).IsUnicast() {
		t.Fatal("broadcast/zero accepted as a source address")
	}
	for _, text := range []string{"", "bad", "02:00:00:00:00:00:00:01", "02:00:00:00:00"} {
		if _, err := Parse(text); err == nil {
			t.Fatal(text)
		}
	}
	for _, text := range []string{"ff:ff:ff:ff:ff:ff", "01:00:5e:00:00:01", "00:00:00:00:00:00", "02:AA:00:00:00:01"} {
		if ValidPhysical(text) {
			t.Fatal("invalid canonical physical MAC", text)
		}
	}
	if !ValidPhysical("00:11:22:33:44:55") {
		t.Fatal("globally administered unicast must remain valid")
	}
}
