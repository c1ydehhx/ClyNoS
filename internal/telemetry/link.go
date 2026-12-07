// This adapter carries derived carrier state back to devices. Link evaluation
// belongs to virtuallink; this file only translates the transport boundary.
package telemetry

import (
	linkpb "clynos/api/link/v1"
	"clynos/internal/device"
	"context"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"time"
)

type LinkServer struct {
	linkpb.UnimplementedDeviceLinkServiceServer
	Device *device.Device
}

func (s *LinkServer) ApplyLinkStates(ctx context.Context, r *linkpb.ApplyLinkStatesRequest) (*linkpb.Empty, error) {
	if err := ctx.Err(); err != nil {
		return nil, status.FromContextError(err).Err()
	}
	if r.GetLeaseMs() == 0 || r.GetLeaseMs() > uint64(device.MaxLinkLease/time.Millisecond) {
		return nil, status.Error(codes.InvalidArgument, "invalid link lease")
	}
	states := make([]device.LinkState, 0, len(r.Ports))
	for _, p := range r.Ports {
		if p == nil {
			return nil, status.Error(codes.InvalidArgument, "nil port state")
		}
		states = append(states, device.LinkState{InterfaceID: p.InterfaceId, Revision: p.Revision, Up: p.Up})
	}
	if err := s.Device.ApplyLinkStates(r.DeviceId, r.BootId, time.Duration(r.LeaseMs)*time.Millisecond, states); err != nil {
		return nil, status.Error(codes.FailedPrecondition, err.Error())
	}
	return &linkpb.Empty{}, nil
}
