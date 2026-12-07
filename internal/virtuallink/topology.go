// Package virtuallink models point-to-point wiring and carrier state. It has no
// dependency on gRPC, device configuration, Ethernet frames, or L2 addressing.
package virtuallink

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"regexp"
	"strings"
)

type Endpoint struct {
	DeviceID    string `json:"device_id"`
	InterfaceID string `json:"interface_id"`
}
type Link struct {
	A Endpoint `json:"a"`
	B Endpoint `json:"b"`
}
type Topology struct {
	links []Link
	peers map[Endpoint]Endpoint
}
type Port struct {
	Enabled   bool
	SpeedKbps uint64
}
type Node struct {
	Online bool
	Ports  map[string]Port
}
type State struct {
	Link
	Up        bool
	Reason    string
	SpeedKbps uint64
}

var identifier = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

func canonical(e Endpoint) Endpoint { e.InterfaceID = strings.ToLower(e.InterfaceID); return e }

// Load reads a bounded, strict JSON document. Device IDs are case sensitive;
// interface IDs follow the device CLI's case-insensitive lookup rules.
func Load(path string, devices []string) (*Topology, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1024*1024 {
		return nil, fmt.Errorf("link file must be a regular file of at most 1 MiB")
	}
	var config struct {
		Links []Link `json:"links"`
	}
	dec := json.NewDecoder(io.LimitReader(f, 1024*1024+1))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&config); err != nil {
		return nil, fmt.Errorf("invalid link file: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("unexpected trailing link data")
	}
	if config.Links == nil {
		return nil, fmt.Errorf("link file requires a links array (use [] for no links)")
	}
	return New(config.Links, devices)
}

// New rejects reused ports and device-level cycles, including parallel cables
// between the same pair of devices. Until STP exists, only forests are accepted.
func New(links []Link, devices []string) (*Topology, error) {
	parent := make(map[string]string)
	for _, id := range devices {
		if !identifier.MatchString(id) || parent[id] != "" {
			return nil, fmt.Errorf("invalid or duplicate device %q", id)
		}
		parent[id] = id
	}
	var root func(string) string
	root = func(id string) string {
		if parent[id] != id {
			parent[id] = root(parent[id])
		}
		return parent[id]
	}
	t := &Topology{links: append([]Link(nil), links...), peers: make(map[Endpoint]Endpoint)}
	for i, link := range links {
		a, b := canonical(link.A), canonical(link.B)
		for _, e := range []Endpoint{a, b} {
			if parent[e.DeviceID] == "" || !identifier.MatchString(e.InterfaceID) {
				return nil, fmt.Errorf("link %d: unknown device or invalid endpoint %s/%s", i+1, e.DeviceID, e.InterfaceID)
			}
			if _, exists := t.peers[e]; exists {
				return nil, fmt.Errorf("link %d: interface %s/%s is already connected", i+1, e.DeviceID, e.InterfaceID)
			}
		}
		if root(a.DeviceID) == root(b.DeviceID) {
			return nil, fmt.Errorf("link %d: cycle detected; loop prevention rejects this topology", i+1)
		}
		parent[root(a.DeviceID)] = root(b.DeviceID)
		t.peers[a], t.peers[b] = b, a
	}
	return t, nil
}
func (t *Topology) Links() []Link { return append([]Link(nil), t.links...) }

// Peer resolves the physical neighbour only; Evaluate determines whether it can
// carry traffic. A virtual cable never floods to unrelated interfaces.
func (t *Topology) Peer(e Endpoint) (Endpoint, bool) {
	peer, ok := t.peers[canonical(e)]
	return peer, ok
}
func findPort(node Node, name string) (Port, bool) {
	for id, p := range node.Ports {
		if strings.EqualFold(id, name) {
			return p, true
		}
	}
	return Port{}, false
}
func (t *Topology) Evaluate(nodes map[string]Node) []State {
	states := make([]State, 0, len(t.links))
	for _, link := range t.links {
		s := State{Link: link, Reason: "up"}
		a, b := nodes[link.A.DeviceID], nodes[link.B.DeviceID]
		ap, aok := findPort(a, link.A.InterfaceID)
		bp, bok := findPort(b, link.B.InterfaceID)
		switch {
		case !a.Online || !b.Online:
			s.Reason = "device unavailable"
		case !aok || !bok:
			s.Reason = "unknown interface"
		case !ap.Enabled || !bp.Enabled:
			s.Reason = "administratively down"
		case ap.SpeedKbps == 0 || bp.SpeedKbps == 0:
			s.Reason = "speed unknown"
		case ap.SpeedKbps != bp.SpeedKbps:
			s.Reason = "speed mismatch"
		default:
			s.Up = true
			s.SpeedKbps = ap.SpeedKbps
		}
		states = append(states, s)
	}
	return states
}
