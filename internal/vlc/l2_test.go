package vlc

import (
	"testing"

	pb "clynos/api/state/v1"
	"clynos/internal/device"
	"clynos/internal/telemetry"
	"google.golang.org/protobuf/proto"
)

func TestPhysicalMACValidationAndImmutability(t *testing.T) {
	d, _ := device.NewWithIdentity("sw1", "SW1", "switch", 2)
	original := telemetry.Snapshot(d)
	store := newStore([]Target{{DeviceID: "sw1"}})
	if err := store.ApplySnapshot("sw1", original); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*pb.DeviceSnapshot){
		func(s *pb.DeviceSnapshot) { s.MacAddress = "ff:ff:ff:ff:ff:ff" },
		func(s *pb.DeviceSnapshot) { s.Interfaces[0].MacAddress = "00:00:00:00:00:00" },
		func(s *pb.DeviceSnapshot) { s.Interfaces[0].MacAddress = "01:00:5e:00:00:01" },
		func(s *pb.DeviceSnapshot) { s.Interfaces[0].MacAddress = s.MacAddress },
		func(s *pb.DeviceSnapshot) { s.Interfaces[1].MacAddress = s.Interfaces[0].MacAddress },
		func(s *pb.DeviceSnapshot) { s.MacAddress = "02:00:00:00:00:01" },
		func(s *pb.DeviceSnapshot) {
			s.Interfaces[0].MacAddress = "02:00:00:00:00:02"
			s.Interfaces[0].Revision++
		},
	} {
		bad := proto.Clone(original).(*pb.DeviceSnapshot)
		change(bad)
		if err := store.ApplySnapshot("sw1", bad); err == nil {
			t.Fatal("invalid MAC snapshot accepted", bad)
		}
		got, _ := store.Get("sw1")
		if !proto.Equal(got, original) {
			t.Fatal("bad identity partially applied")
		}
	}
	changed := proto.Clone(original.Interfaces[0]).(*pb.InterfaceState)
	changed.MacAddress = "02:00:00:00:00:02"
	changed.Revision++
	if _, err := store.ApplyEvent(&pb.InterfaceEvent{DeviceId: original.DeviceId, BootId: original.BootId, Interface: changed}); err == nil {
		t.Fatal("event changed physical MAC")
	}
	// Older clients may omit MAC fields; those remain unknown and cannot silently
	// acquire a new hardware identity until their next boot is confirmed by polling.
	legacy := newStore([]Target{{DeviceID: "sw1"}})
	if err := legacy.ApplySnapshot("sw1", fixture()); err != nil {
		t.Fatal(err)
	}
}
