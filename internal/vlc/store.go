package vlc

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"

	pb "clynos/api/state/v1"
	"clynos/internal/l2"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

var token = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)

type observed struct {
	snapshot *pb.DeviceSnapshot
	retired  map[string]bool
	online   bool
}
type Store struct {
	mu      sync.RWMutex
	allowed map[string]bool
	devices map[string]*observed
}

func newStore(targets []Target) *Store {
	s := &Store{allowed: make(map[string]bool), devices: make(map[string]*observed)}
	for _, t := range targets {
		s.allowed[t.DeviceID] = true
	}
	return s
}
func validBoot(id string) bool {
	u, e := uuid.Parse(id)
	return e == nil && len(id) == 36 && u.String() == id
}
func validInterface(p *pb.InterfaceState) error {
	if p == nil || !token.MatchString(p.InterfaceId) || p.Revision == 0 {
		return fmt.Errorf("interface id and positive revision are required")
	}
	if p.MacAddress != "" && !l2.ValidPhysical(p.MacAddress) {
		return fmt.Errorf("invalid physical MAC address")
	}
	if p.AdminState != pb.AdminState_ADMIN_STATE_UP && p.AdminState != pb.AdminState_ADMIN_STATE_DOWN {
		return fmt.Errorf("invalid admin_state")
	}
	return nil
}
func (s *Store) ApplySnapshot(expected string, snapshot *pb.DeviceSnapshot) error {
	if snapshot == nil || snapshot.DeviceId != expected || !token.MatchString(snapshot.Hostname) || !validBoot(snapshot.BootId) || len(snapshot.Interfaces) == 0 || len(snapshot.Interfaces) > 256 {
		return status.Error(codes.InvalidArgument, "invalid device snapshot identity or interface list")
	}
	if snapshot.MacAddress != "" && !l2.ValidPhysical(snapshot.MacAddress) {
		return status.Error(codes.InvalidArgument, "invalid device MAC address")
	}
	macs := map[string]bool{}
	if snapshot.MacAddress != "" {
		macs[snapshot.MacAddress] = true
	}
	seen := make(map[string]bool)
	for _, p := range snapshot.Interfaces {
		if err := validInterface(p); err != nil {
			return status.Error(codes.InvalidArgument, err.Error())
		}
		if seen[strings.ToLower(p.InterfaceId)] {
			return status.Error(codes.InvalidArgument, "duplicate interface id")
		}
		seen[strings.ToLower(p.InterfaceId)] = true
		if p.MacAddress != "" {
			if macs[p.MacAddress] {
				return status.Error(codes.InvalidArgument, "duplicate physical MAC address")
			}
			macs[p.MacAddress] = true
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.allowed[expected] {
		return status.Error(codes.NotFound, "unregistered device")
	}
	current := s.devices[expected]
	if current == nil {
		s.devices[expected] = &observed{snapshot: proto.Clone(snapshot).(*pb.DeviceSnapshot), retired: make(map[string]bool), online: true}
		return nil
	}
	if current.snapshot.BootId != snapshot.BootId {
		if current.retired[snapshot.BootId] {
			return status.Error(codes.FailedPrecondition, "retired boot snapshot")
		}
		current.retired[current.snapshot.BootId] = true
		current.snapshot = proto.Clone(snapshot).(*pb.DeviceSnapshot)
		current.online = true
		return nil
	}
	if current.snapshot.MacAddress != snapshot.MacAddress {
		return status.Error(codes.FailedPrecondition, "device MAC changed within the same boot")
	}
	// Merge numerically: an older poll must not undo a newer event. Validate the
	// whole response before replacing anything, including equal-revision conflicts.
	next := proto.Clone(snapshot).(*pb.DeviceSnapshot)
	previous := make(map[string]*pb.InterfaceState)
	for _, p := range current.snapshot.Interfaces {
		previous[p.InterfaceId] = p
	}
	if len(previous) != len(next.Interfaces) {
		return status.Error(codes.FailedPrecondition, "interface inventory changed within the same boot")
	}
	for i, p := range next.Interfaces {
		old, ok := previous[p.InterfaceId]
		if !ok {
			return status.Error(codes.FailedPrecondition, "interface inventory changed within the same boot")
		}
		if old.MacAddress != p.MacAddress {
			return status.Error(codes.FailedPrecondition, "interface MAC changed within the same boot")
		}
		if old.SpeedKbps != p.SpeedKbps {
			return status.Error(codes.FailedPrecondition, "interface speed changed within the same boot")
		}
		if old.Revision == p.Revision && old.AdminState != p.AdminState {
			return status.Error(codes.FailedPrecondition, "conflicting state at the same revision")
		}
		if old.Revision > p.Revision {
			next.Interfaces[i] = proto.Clone(old).(*pb.InterfaceState)
		}
	}
	current.snapshot = next
	current.online = true
	return nil
}
func (s *Store) ApplyEvent(event *pb.InterfaceEvent) (bool, error) {
	if event == nil || !validBoot(event.BootId) {
		return false, status.Error(codes.InvalidArgument, "invalid event identity")
	}
	if err := validInterface(event.Interface); err != nil {
		return false, status.Error(codes.InvalidArgument, err.Error())
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.allowed[event.DeviceId] {
		return false, status.Error(codes.NotFound, "unregistered device")
	}
	current := s.devices[event.DeviceId]
	if current == nil || current.snapshot.BootId != event.BootId {
		return false, status.Error(codes.FailedPrecondition, "boot must first be confirmed by device polling")
	}
	for i, old := range current.snapshot.Interfaces {
		if old.InterfaceId != event.Interface.InterfaceId {
			continue
		}
		if event.Interface.MacAddress != old.MacAddress {
			return false, status.Error(codes.FailedPrecondition, "interface MAC changed within the same boot")
		}
		if event.Interface.SpeedKbps != old.SpeedKbps {
			return false, status.Error(codes.FailedPrecondition, "interface speed changed within the same boot")
		}
		if event.Interface.Revision < old.Revision {
			return false, nil
		}
		if event.Interface.Revision == old.Revision {
			if event.Interface.AdminState != old.AdminState {
				return false, status.Error(codes.FailedPrecondition, "conflicting state at the same revision")
			}
			return false, nil
		}
		current.snapshot.Interfaces[i] = proto.Clone(event.Interface).(*pb.InterfaceState)
		return true, nil
	}
	return false, status.Error(codes.NotFound, "unknown interface")
}
func (s *Store) Get(id string) (*pb.DeviceSnapshot, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v := s.devices[id]
	if v == nil {
		return nil, status.Error(codes.NotFound, "device has not been polled successfully")
	}
	return proto.Clone(v.snapshot).(*pb.DeviceSnapshot), nil
}
func (s *Store) List() *pb.DeviceList {
	s.mu.RLock()
	defer s.mu.RUnlock()
	ids := make([]string, 0, len(s.devices))
	for id := range s.devices {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := &pb.DeviceList{}
	for _, id := range ids {
		out.Devices = append(out.Devices, proto.Clone(s.devices[id].snapshot).(*pb.DeviceSnapshot))
	}
	return out
}
