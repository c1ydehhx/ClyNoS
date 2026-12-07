package device

import (
	"fmt"
	"time"
)

const MaxLinkLease = 5 * time.Minute

type LinkState struct {
	InterfaceID string
	Revision    uint64
	Up          bool
}

// ApplyLinkStates installs a complete, leased carrier snapshot. Admin revisions
// and boot identity fence delayed RPCs; derived link state never creates events.
func (d *Device) ApplyLinkStates(id, boot string, lease time.Duration, states []LinkState) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if id != d.deviceID || boot != d.bootID {
		return fmt.Errorf("device or boot identity changed")
	}
	if lease <= 0 || lease > MaxLinkLease {
		return fmt.Errorf("invalid link lease")
	}
	if len(states) != len(d.interfaces) {
		return fmt.Errorf("complete interface inventory required")
	}
	byName := make(map[string]LinkState, len(states))
	for _, state := range states {
		if _, duplicate := byName[state.InterfaceID]; duplicate {
			return fmt.Errorf("duplicate interface")
		}
		byName[state.InterfaceID] = state
	}
	next := make(map[string]bool, len(states))
	for _, p := range d.interfaces {
		state, exists := byName[p.Name]
		if !exists || state.Revision != p.Revision || (state.Up && p.Shutdown) {
			return fmt.Errorf("interface %s configuration changed", p.Name)
		}
		next[p.Name] = state.Up
	}
	d.linkUp, d.linkDeadline = next, time.Now().Add(lease)
	return nil
}
func (d *Device) interfaceView(p Interface, now time.Time) Interface {
	if !p.Shutdown && d.linkUp[p.Name] && now.Before(d.linkDeadline) {
		p.Status = "up"
	}
	return p
}
