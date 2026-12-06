package device

type InterfaceState struct {
	InterfaceID string
	Shutdown    bool
	Revision    uint64
}
type StateSnapshot struct {
	DeviceID, Hostname, BootID string
	Interfaces                 []InterfaceState
}

func (d *Device) State() StateSnapshot {
	d.mu.RLock()
	defer d.mu.RUnlock()
	s := StateSnapshot{DeviceID: d.deviceID, Hostname: d.hostname, BootID: d.bootID}
	for _, p := range d.interfaces {
		s.Interfaces = append(s.Interfaces, InterfaceState{p.Name, p.Shutdown, p.Revision})
	}
	return s
}

// Changes coalesces notifications without blocking CLI configuration. The event
// publisher reads a fresh snapshot, so a full queue cannot lose the latest state.
func (d *Device) Changes() <-chan struct{} { return d.changes }
