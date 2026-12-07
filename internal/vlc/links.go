package vlc

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	linkpb "clynos/api/link/v1"
	pb "clynos/api/state/v1"
	"clynos/internal/device"
	"clynos/internal/virtuallink"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func (s *Store) MarkUnavailable(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.devices[id]; d != nil && d.online {
		d.online = false
		return true
	}
	return false
}

// linkView captures availability, immutable hardware and admin revisions together.
func (s *Store) linkView() (map[string]virtuallink.Node, []*pb.DeviceSnapshot) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	nodes := make(map[string]virtuallink.Node)
	var snapshots []*pb.DeviceSnapshot
	for id, d := range s.devices {
		node := virtuallink.Node{Online: d.online, Ports: make(map[string]virtuallink.Port)}
		for _, p := range d.snapshot.Interfaces {
			node.Ports[p.InterfaceId] = virtuallink.Port{Enabled: p.AdminState == pb.AdminState_ADMIN_STATE_UP, SpeedKbps: p.SpeedKbps}
		}
		nodes[id] = node
		snapshots = append(snapshots, proto.Clone(d.snapshot).(*pb.DeviceSnapshot))
	}
	return nodes, snapshots
}
func (c *Controller) Get(id string) (*pb.DeviceSnapshot, error) { return c.Store.Get(id) }
func (c *Controller) List() *pb.DeviceList                      { return c.Store.List() }
func (c *Controller) Links() []virtuallink.State {
	nodes, _ := c.Store.linkView()
	return c.topology.Evaluate(nodes)
}
func (c *Controller) ListLinks(context.Context, *linkpb.Empty) (*linkpb.LinkList, error) {
	out := &linkpb.LinkList{}
	for _, s := range c.Links() {
		out.Links = append(out.Links, &linkpb.LinkState{
			A:  &linkpb.Endpoint{DeviceId: s.A.DeviceID, InterfaceId: s.A.InterfaceID},
			B:  &linkpb.Endpoint{DeviceId: s.B.DeviceID, InterfaceId: s.B.InterfaceID},
			Up: s.Up, Reason: s.Reason, SpeedKbps: s.SpeedKbps,
		})
	}
	return out, nil
}
func (c *Controller) requestLinks() {
	select {
	case c.linkChanges <- struct{}{}:
	default:
	}
}

// Reconciliation is separate from polling/event handlers: a slow or unavailable
// device cannot block configuration or event acknowledgements. Leases fail closed
// if the controller disappears. Physical/oper state is never fed back as admin state.
func (c *Controller) runLinks(ctx context.Context) {
	lease := min(max(3*c.interval+3*c.timeout, time.Second), device.MaxLinkLease)
	ticker := time.NewTicker(min(c.interval, lease/3))
	defer ticker.Stop()
	var previous []virtuallink.State
	for {
		nodes, snapshots := c.Store.linkView()
		states := c.topology.Evaluate(nodes)
		up := make(map[virtuallink.Endpoint]bool)
		for i, s := range states {
			if i >= len(previous) || s != previous[i] {
				log.Printf("VLC link %s/%s <-> %s/%s: up=%t (%s)", s.A.DeviceID, s.A.InterfaceID, s.B.DeviceID, s.B.InterfaceID, s.Up, s.Reason)
			}
			for _, e := range []virtuallink.Endpoint{s.A, s.B} {
				e.InterfaceID = strings.ToLower(e.InterfaceID)
				up[e] = s.Up
			}
		}
		previous = states
		byID := make(map[string]*pb.DeviceSnapshot)
		for _, s := range snapshots {
			byID[s.DeviceId] = s
		}
		var wg sync.WaitGroup
		for i, t := range c.targets {
			snapshot := byID[t.DeviceID]
			if snapshot == nil {
				continue
			}
			wg.Go(func() {
				request := &linkpb.ApplyLinkStatesRequest{DeviceId: snapshot.DeviceId, BootId: snapshot.BootId, LeaseMs: uint64(lease / time.Millisecond)}
				for _, p := range snapshot.Interfaces {
					request.Ports = append(request.Ports, &linkpb.PortState{InterfaceId: p.InterfaceId, Revision: p.Revision, Up: up[virtuallink.Endpoint{DeviceID: t.DeviceID, InterfaceID: strings.ToLower(p.InterfaceId)}]})
				}
				call, cancel := context.WithTimeout(ctx, c.timeout)
				defer cancel()
				_, err := linkpb.NewDeviceLinkServiceClient(c.conns[i]).ApplyLinkStates(call, request)
				if err != nil && ctx.Err() == nil {
					log.Printf("VLC link update %s failed: %v", t.DeviceID, err)
					if status.Code(err) != codes.FailedPrecondition && c.Store.MarkUnavailable(t.DeviceID) {
						c.requestLinks()
					}
				}
			})
		}
		wg.Wait()
		select {
		case <-ctx.Done():
			return
		case <-c.linkChanges:
		case <-ticker.C:
		}
	}
}
