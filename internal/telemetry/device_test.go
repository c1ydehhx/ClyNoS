package telemetry

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	pb "clynos/api/state/v1"
	"clynos/internal/device"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type flakyReceiver struct {
	pb.UnimplementedVLCServiceServer
	offline atomic.Bool
	attempt chan struct{}
	events  chan *pb.InterfaceEvent
}

func (f *flakyReceiver) ReportInterfaceEvent(_ context.Context, event *pb.InterfaceEvent) (*pb.EventAck, error) {
	select {
	case f.attempt <- struct{}{}:
	default:
	}
	if f.offline.Load() {
		return nil, status.Error(codes.Unavailable, "offline")
	}
	f.events <- event
	return &pb.EventAck{Applied: true}, nil
}
func TestPublisherRetriesLatestWithoutBlockingCLI(t *testing.T) {
	d, _ := device.NewWithIdentity("sw1", "SW1", "switch", 2)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	receiver := &flakyReceiver{attempt: make(chan struct{}, 1), events: make(chan *pb.InterfaceEvent, 100)}
	receiver.offline.Store(true)
	server := grpc.NewServer()
	pb.RegisterVLCServiceServer(server, receiver)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serveDone := make(chan error, 1)
	go func() { serveDone <- Serve(ctx, l, server) }()
	publishDone := make(chan error, 1)
	go func() { publishDone <- Publish(ctx, d, l.Addr().String(), 10*time.Millisecond, 100*time.Millisecond) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-publishDone:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(2 * time.Second):
			t.Error("publisher did not stop")
		}
		select {
		case err := <-serveDone:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(2 * time.Second):
			t.Error("RPC server did not stop")
		}
	})
	select {
	case <-receiver.attempt:
	case <-time.After(2 * time.Second):
		t.Fatal("no event attempt")
	}
	for i := range 1000 {
		if err := d.SetShutdown("XGE01", i%2 == 0); err != nil {
			t.Fatal(err)
		}
	}
	expected := Snapshot(d)
	receiver.offline.Store(false)
	timeout := time.After(3 * time.Second)
	for {
		select {
		case event := <-receiver.events:
			if event.Interface.InterfaceId == "XGE01" && event.Interface.Revision == expected.Interfaces[0].Revision {
				if event.DeviceId != "sw1" || event.BootId != expected.BootId || event.Interface.AdminState != expected.Interfaces[0].AdminState || event.Interface.MacAddress != expected.Interfaces[0].MacAddress || event.Interface.SpeedKbps != expected.Interfaces[0].SpeedKbps {
					t.Fatal(event)
				}
				return
			}
		case <-timeout:
			t.Fatal("latest event was lost after an outage")
		}
	}
}
func TestPublisherConfiguration(t *testing.T) {
	d, _ := device.New("lab", "host", 2)
	if err := Publish(context.Background(), d, "", time.Second, time.Second); err == nil {
		t.Fatal("invalid publisher config accepted")
	}
}
