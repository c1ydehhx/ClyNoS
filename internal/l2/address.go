// Package l2 owns Ethernet addressing primitives. It is independent of virtual
// wiring, carrier state, RPCs, and device configuration. Frame/ARP processing can
// reuse Address without making the link layer responsible for MAC semantics.
package l2

import (
	"crypto/sha256"
	"fmt"
	"net"
	"strings"
)

// Address is an Ethernet EUI-48 value. Returning it by value prevents callers from
// mutating a device's physical identity through a shared byte slice.
type Address [6]byte

func (a Address) String() string { return net.HardwareAddr(a[:]).String() }
func Parse(text string) (Address, error) {
	parsed, err := net.ParseMAC(text)
	if err != nil || len(parsed) != 6 {
		return Address{}, fmt.Errorf("invalid Ethernet MAC address %q", text)
	}
	return Address(parsed), nil
}
func Broadcast() Address                      { return Address{255, 255, 255, 255, 255, 255} }
func (a Address) IsUnicast() bool             { return a != (Address{}) && a[0]&1 == 0 }
func (a Address) IsLocallyAdministered() bool { return a[0]&2 != 0 }

// ValidPhysical accepts canonical, nonzero unicast EUI-48 strings on the wire.
func ValidPhysical(text string) bool {
	a, err := Parse(text)
	return err == nil && a.IsUnicast() && a.String() == text
}

// Physical addresses are derived from stable deployment identity, never hostname,
// boot ID, port order, or a persisted file. Keep the versioned domain unchanged:
// changing it would change every simulated NIC's hardware address.
func derive(deviceID, scope string) Address {
	hash := sha256.Sum256([]byte(fmt.Sprintf("clynos/l2/v1/%d:%s/%s", len(deviceID), deviceID, scope)))
	address := Address(hash[:6])
	address[0] = (address[0] & 0xfc) | 0x02
	return address
}
func DeviceAddress(deviceID string) Address { return derive(deviceID, "device") }
func InterfaceAddress(deviceID, interfaceID string) Address {
	return derive(deviceID, "interface:"+strings.ToLower(interfaceID))
}
