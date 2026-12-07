package device

type InterfaceState struct {
	InterfaceID string
	Shutdown    bool
	Revision    uint64
	SpeedKbps   uint64
	MACAddress  string
}
type StateSnapshot struct {
	DeviceID, Hostname, BootID string
	Interfaces                 []InterfaceState
	MACAddress                 string
}

func (d *Device) State() StateSnapshot {
	d.mu.RLock()
	defer d.mu.RUnlock()
	s := StateSnapshot{DeviceID: d.deviceID, Hostname: d.hostname, BootID: d.bootID, MACAddress: d.macAddress.String()}
	for _, p := range d.interfaces {
		s.Interfaces = append(s.Interfaces, InterfaceState{InterfaceID: p.Name, Shutdown: p.Shutdown, Revision: p.Revision, SpeedKbps: p.SpeedKbps, MACAddress: p.MACAddress.String()})
	}
	return s
}

// Changes coalesces notifications without blocking CLI configuration. The event
// publisher reads a fresh snapshot, so a full queue cannot lose the latest state.
func (d *Device) Changes() <-chan struct{} { return d.changes }
