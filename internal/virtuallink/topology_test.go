package virtuallink

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func cable(a, ap, b, bp string) Link { return Link{Endpoint{a, ap}, Endpoint{b, bp}} }
func TestTopologyAndLoopPrevention(t *testing.T) {
	devices := []string{"sw1", "host1", "host2"}
	links := []Link{cable("sw1", "GE01", "host1", "eth1"), cable("sw1", "GE03", "host2", "eth1")}
	topo, err := New(links, devices)
	if err != nil {
		t.Fatal(err)
	}
	if peer, ok := topo.Peer(Endpoint{"sw1", "ge01"}); !ok || peer != (Endpoint{"host1", "eth1"}) {
		t.Fatal(peer, ok)
	}
	if _, ok := topo.Peer(Endpoint{"sw1", "GE02"}); ok {
		t.Fatal("unwired interface acquired a peer")
	}
	links[0].A.InterfaceID = "changed"
	copy := topo.Links()
	copy[0].A.InterfaceID = "changed"
	if topo.Links()[0].A.InterfaceID != "GE01" {
		t.Fatal("mutable topology leaked")
	}
	for _, links := range [][]Link{
		{cable("sw1", "GE01", "sw1", "GE02")},
		{cable("sw1", "GE01", "missing", "eth1")},
		{cable("sw1", "", "host1", "eth1")},
		{cable("sw1", "GE01", "host1", "eth1"), cable("sw1", "ge01", "host2", "eth1")},
		{cable("sw1", "GE01", "host1", "eth1"), cable("sw1", "GE02", "host1", "eth2")},
		{cable("sw1", "GE01", "host1", "eth1"), cable("host1", "eth2", "host2", "eth1"), cable("host2", "eth2", "sw1", "GE03")},
	} {
		if _, err := New(links, devices); err == nil {
			t.Fatalf("unsafe topology accepted: %+v", links)
		}
	}
}
func TestCarrierEvaluation(t *testing.T) {
	topo, _ := New([]Link{cable("s", "GE01", "h", "eth1")}, []string{"s", "h"})
	for _, tc := range []struct {
		name   string
		a, b   Node
		reason string
	}{
		{"ready", Node{true, map[string]Port{"ge01": {true, 1_000_000}}}, Node{true, map[string]Port{"eth1": {true, 1_000_000}}}, "up"},
		{"offline", Node{}, Node{}, "device unavailable"},
		{"missing", Node{true, nil}, Node{true, nil}, "unknown interface"},
		{"shutdown", Node{true, map[string]Port{"GE01": {false, 1_000_000}}}, Node{true, map[string]Port{"eth1": {true, 1_000_000}}}, "administratively down"},
		{"mismatch", Node{true, map[string]Port{"GE01": {true, 100_000_000}}}, Node{true, map[string]Port{"eth1": {true, 1_000_000}}}, "speed mismatch"},
		{"unknown-speed", Node{true, map[string]Port{"GE01": {true, 0}}}, Node{true, map[string]Port{"eth1": {true, 1_000_000}}}, "speed unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			state := topo.Evaluate(map[string]Node{"s": tc.a, "h": tc.b})[0]
			if state.Reason != tc.reason || state.Up != (tc.reason == "up") {
				t.Fatal(state)
			}
			if state.Up && state.SpeedKbps != 1_000_000 {
				t.Fatal(state)
			}
		})
	}
}
func TestLinkFileValidation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "link.json")
	for _, text := range []string{`{}`, `null`, `{"links":null}`, `{"links":[],"typo":1}`, `{"links":[]} {}`, `{"links":[{"a":{"device_id":"s","interface_id":"GE01","typo":1},"b":{"device_id":"h","interface_id":"eth1"}}]}`, strings.Repeat(" ", 1024*1024+1)} {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path, []string{"s", "h"}); err == nil {
			t.Fatalf("invalid link JSON accepted: %.100s", text)
		}
	}
	if err := os.WriteFile(path, []byte(`{"links":[]}`), 0600); err != nil {
		t.Fatal(err)
	}
	if topo, err := Load(path, []string{"s", "h"}); err != nil || len(topo.Links()) != 0 {
		t.Fatal(topo, err)
	}
	if _, err := Load(filepath.Dir(path), nil); err == nil {
		t.Fatal("directory accepted")
	}
}
