package device

import "clynos/internal/l2"

// initializeL2 runs before publishing a newly constructed device. These are
// read-only hardware identities, so configuration reloads must preserve them.
func (d *Device) initializeL2() {
	d.macAddress = l2.DeviceAddress(d.deviceID)
	for i := range d.interfaces {
		d.interfaces[i].MACAddress = l2.InterfaceAddress(d.deviceID, d.interfaces[i].Name)
	}
}
func (d *Device) MACAddress() l2.Address { return d.macAddress }
