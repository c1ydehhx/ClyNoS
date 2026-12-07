package telemetry

import (
	"context"
	"fmt"
	"log"
	"time"

	pb "clynos/api/state/v1"
	"clynos/internal/device"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type DeviceServer struct {
	pb.UnimplementedDeviceStateServiceServer
	Device *device.Device
}

func Snapshot(d *device.Device) *pb.DeviceSnapshot {
	s := d.State()
	out := &pb.DeviceSnapshot{DeviceId: s.DeviceID, Hostname: s.Hostname, BootId: s.BootID, MacAddress: s.MACAddress}
	for _, p := range s.Interfaces {
		state := pb.AdminState_ADMIN_STATE_UP
		if p.Shutdown {
			state = pb.AdminState_ADMIN_STATE_DOWN
		}
		out.Interfaces = append(out.Interfaces, &pb.InterfaceState{InterfaceId: p.InterfaceID, AdminState: state, Revision: p.Revision, SpeedKbps: p.SpeedKbps, MacAddress: p.MACAddress})
	}
	return out
}
func (s *DeviceServer) GetInterfaces(context.Context, *pb.Empty) (*pb.DeviceSnapshot, error) {
	return Snapshot(s.Device), nil
}

// Publish sends latest revisions only. Failed RPCs retain pending state and retry;
// intermediate notifications can coalesce while the controller is unavailable.
func Publish(ctx context.Context, d *device.Device, address string, retry, timeout time.Duration) error {
	if address == "" || retry <= 0 || timeout <= 0 {
		return fmt.Errorf("event address, positive retry and timeout are required")
	}
	conn, err := grpc.NewClient(address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return err
	}
	defer conn.Close()
	client := pb.NewVLCServiceClient(conn)
	ticker := time.NewTicker(retry)
	defer ticker.Stop()
	sent := make(map[string]uint64)
	for {
		snapshot := Snapshot(d)
		for _, p := range snapshot.Interfaces {
			if sent[p.InterfaceId] >= p.Revision {
				continue
			}
			call, cancel := context.WithTimeout(ctx, timeout)
			_, err := client.ReportInterfaceEvent(call, &pb.InterfaceEvent{DeviceId: snapshot.DeviceId, BootId: snapshot.BootId, Interface: p})
			cancel()
			if err != nil {
				if ctx.Err() == nil {
					log.Printf("VLC event pending: %v", err)
				}
				break
			}
			sent[p.InterfaceId] = p.Revision
		}
		select {
		case <-ctx.Done():
			return nil
		case <-d.Changes():
		case <-ticker.C:
		}
	}
}
