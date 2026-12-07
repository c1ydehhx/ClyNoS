package vlc

import (
	"context"
	"sync"
	"testing"
	"time"

	linkpb "clynos/api/link/v1"
	pb "clynos/api/state/v1"
	"clynos/internal/device"
	"clynos/internal/telemetry"
	"clynos/internal/virtuallink"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/proto"
)

func eventually(t *testing.T, description string, predicate func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if predicate() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("did not converge:", description)
}
func TestVirtualLinksOverRPC(t *testing.T) {
	sw, _ := device.NewWithIdentity("sw1", "SW1", "switch", 0, device.HardwareProfile{PortGroups: []device.PortGroup{{SpeedGbps: 1, Count: 4}, {SpeedGbps: 100, Count: 1}}})
	h1, _ := device.NewWithIdentity("host1", "H1", "host", 2)
	h2, _ := device.NewWithIdentity("host2", "H2", "host", 2)
	var targets []Target
	for _, d := range []*device.Device{sw, h1, h2} {
		address := startRPC(t, func(s *grpc.Server) {
			pb.RegisterDeviceStateServiceServer(s, &telemetry.DeviceServer{Device: d})
			linkpb.RegisterDeviceLinkServiceServer(s, &telemetry.LinkServer{Device: d})
		})
		targets = append(targets, Target{DeviceID: d.State().DeviceID, Address: address})
	}
	topo, err := virtuallink.New([]virtuallink.Link{
		{A: virtuallink.Endpoint{DeviceID: "sw1", InterfaceID: "GE01"}, B: virtuallink.Endpoint{DeviceID: "host1", InterfaceID: "eth1"}},
		{A: virtuallink.Endpoint{DeviceID: "sw1", InterfaceID: "GE03"}, B: virtuallink.Endpoint{DeviceID: "host2", InterfaceID: "eth1"}},
	}, []string{"sw1", "host1", "host2"})
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(targets, 40*time.Millisecond, 100*time.Millisecond, topo)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	address := startRPC(t, func(s *grpc.Server) { pb.RegisterVLCServiceServer(s, c); linkpb.RegisterVirtualLinkServiceServer(s, c) })
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { c.Run(ctx) })
	wg.Go(func() {
		if err := telemetry.Publish(ctx, h1, address, 10*time.Millisecond, 100*time.Millisecond); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(func() { cancel(); wg.Wait() })
	eventually(t, "both host links up", func() bool {
		return sw.Interfaces()[0].Status == "up" && sw.Interfaces()[2].Status == "up" && h1.Interfaces()[0].Status == "up" && h2.Interfaces()[0].Status == "up"
	})
	if sw.Interfaces()[1].Status != "down" {
		t.Fatal("unconnected port came up")
	}
	links, err := linkpb.NewVirtualLinkServiceClient(conn).ListLinks(ctx, &linkpb.Empty{})
	if err != nil || len(links.Links) != 2 || links.Links[0].SpeedKbps != 1_000_000 {
		t.Fatal(links, err)
	}
	h1.SetShutdown("eth1", true)
	eventually(t, "peer shutdown", func() bool {
		return sw.Interfaces()[0].Status == "down" && h1.Interfaces()[0].Status == "administratively down"
	})
	if sw.Interfaces()[2].Status != "up" {
		t.Fatal("unrelated cable affected")
	}
	h1.SetShutdown("eth1", false)
	eventually(t, "peer recovery", func() bool { return sw.Interfaces()[0].Status == "up" })
	cancel()
	wg.Wait()
	// The derived carrier snapshot has a one-second minimum lease in this fixture.
	eventually(t, "controller lease expiry", func() bool { return sw.Interfaces()[0].Status == "down" && h1.Interfaces()[0].Status == "down" })
}
func TestSpeedImmutabilityAndOfflineEvents(t *testing.T) {
	store := newStore([]Target{{DeviceID: "sw1"}})
	base := fixture()
	base.Interfaces[0].SpeedKbps = 1_000_000
	if err := store.ApplySnapshot("sw1", base); err != nil {
		t.Fatal(err)
	}
	bad := proto.Clone(base).(*pb.DeviceSnapshot)
	bad.Interfaces[0].SpeedKbps = 10_000_000
	bad.Interfaces[0].Revision++
	if err := store.ApplySnapshot("sw1", bad); err == nil {
		t.Fatal("speed changed within boot")
	}
	e := &pb.InterfaceEvent{DeviceId: base.DeviceId, BootId: base.BootId, Interface: bad.Interfaces[0]}
	if _, err := store.ApplyEvent(e); err == nil {
		t.Fatal("event changed immutable speed")
	}
	store.MarkUnavailable("sw1")
	e.Interface = proto.Clone(base.Interfaces[0]).(*pb.InterfaceState)
	e.Interface.Revision++
	if _, err := store.ApplyEvent(e); err != nil {
		t.Fatal(err)
	}
	nodes, _ := store.linkView()
	if nodes["sw1"].Online {
		t.Fatal("event revived an unavailable device without polling")
	}
	base.Interfaces[0].Revision++
	if err := store.ApplySnapshot("sw1", base); err != nil {
		t.Fatal(err)
	}
	nodes, _ = store.linkView()
	if !nodes["sw1"].Online {
		t.Fatal("successful poll did not restore availability")
	}
}
