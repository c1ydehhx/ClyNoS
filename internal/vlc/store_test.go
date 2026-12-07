package vlc

import (
	pb "clynos/api/state/v1"
	"github.com/google/uuid"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"strings"
	"sync"
	"testing"
)

func fixture() *pb.DeviceSnapshot {
	return &pb.DeviceSnapshot{DeviceId: "sw1", Hostname: "SW1", BootId: uuid.NewString(), Interfaces: []*pb.InterfaceState{{InterfaceId: "XGE01", AdminState: pb.AdminState_ADMIN_STATE_UP, Revision: 1}, {InterfaceId: "XGE02", AdminState: pb.AdminState_ADMIN_STATE_UP, Revision: 1}}}
}
func event(s *pb.DeviceSnapshot, rev uint64, admin pb.AdminState) *pb.InterfaceEvent {
	return &pb.InterfaceEvent{DeviceId: s.DeviceId, BootId: s.BootId, Interface: &pb.InterfaceState{InterfaceId: "XGE01", AdminState: admin, Revision: rev}}
}
func TestVersionMergeAndReboot(t *testing.T) {
	s := newStore([]Target{{DeviceID: "sw1"}})
	initial := fixture()
	if _, err := s.ApplyEvent(event(initial, 2, pb.AdminState_ADMIN_STATE_DOWN)); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	if err := s.ApplySnapshot("sw1", initial); err != nil {
		t.Fatal(err)
	}
	if applied, err := s.ApplyEvent(event(initial, 10, pb.AdminState_ADMIN_STATE_DOWN)); err != nil || !applied {
		t.Fatal(applied, err)
	}
	stale := proto.Clone(initial).(*pb.DeviceSnapshot)
	stale.Interfaces[0].Revision = 2
	if err := s.ApplySnapshot("sw1", stale); err != nil {
		t.Fatal(err)
	}
	for _, rev := range []uint64{9, 10} {
		if applied, err := s.ApplyEvent(event(initial, rev, pb.AdminState_ADMIN_STATE_DOWN)); err != nil || applied {
			t.Fatal(applied, err)
		}
	}
	if _, err := s.ApplyEvent(event(initial, 10, pb.AdminState_ADMIN_STATE_UP)); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	got, _ := s.Get("sw1")
	if got.Interfaces[0].Revision != 10 || got.Interfaces[0].AdminState != pb.AdminState_ADMIN_STATE_DOWN {
		t.Fatal(got)
	}
	got.Interfaces[0].Revision = 99
	clone, _ := s.Get("sw1")
	if clone.Interfaces[0].Revision != 10 {
		t.Fatal("mutable snapshot leaked")
	}
	large := event(initial, 9007199254740993, pb.AdminState_ADMIN_STATE_UP)
	if _, err := s.ApplyEvent(large); err != nil {
		t.Fatal(err)
	}
	bytes, _ := (protojson.MarshalOptions{UseProtoNames: true}).Marshal(large)
	if !strings.Contains(string(bytes), `"revision":"9007199254740993"`) || !strings.Contains(string(bytes), `"admin_state":"ADMIN_STATE_UP"`) {
		t.Fatal(string(bytes))
	}
	reboot := fixture()
	reboot.Hostname = "Rebooted"
	if err := s.ApplySnapshot("sw1", reboot); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ApplyEvent(event(initial, ^uint64(0), pb.AdminState_ADMIN_STATE_DOWN)); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	if err := s.ApplySnapshot("sw1", initial); status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	got, _ = s.Get("sw1")
	if got.BootId != reboot.BootId || got.Interfaces[0].Revision != 1 || got.Hostname != "Rebooted" {
		t.Fatal(got)
	}
}
func TestInvalidMessagesDoNotMutateCache(t *testing.T) {
	s := newStore([]Target{{DeviceID: "sw1"}})
	base := fixture()
	s.ApplySnapshot("sw1", base)
	for _, change := range []func(*pb.DeviceSnapshot){
		func(v *pb.DeviceSnapshot) { v.DeviceId = "other" }, func(v *pb.DeviceSnapshot) { v.BootId = "bad" }, func(v *pb.DeviceSnapshot) { v.Interfaces = nil }, func(v *pb.DeviceSnapshot) { v.Interfaces[0].Revision = 0 }, func(v *pb.DeviceSnapshot) { v.Interfaces[0].AdminState = 99 }, func(v *pb.DeviceSnapshot) { v.Interfaces[1].InterfaceId = "XGE01" }, func(v *pb.DeviceSnapshot) { v.Interfaces[1].InterfaceId = "xge01" }, func(v *pb.DeviceSnapshot) { v.Interfaces[0].AdminState = pb.AdminState_ADMIN_STATE_DOWN },
	} {
		bad := proto.Clone(base).(*pb.DeviceSnapshot)
		change(bad)
		if err := s.ApplySnapshot("sw1", bad); err == nil {
			t.Fatal("invalid snapshot accepted")
		}
		got, _ := s.Get("sw1")
		if !proto.Equal(got, base) {
			t.Fatal("invalid snapshot partially applied")
		}
	}
	if err := s.ApplySnapshot("sw1", nil); err == nil {
		t.Fatal("nil snapshot accepted")
	}
	for _, change := range []func(*pb.InterfaceEvent){func(e *pb.InterfaceEvent) { e.DeviceId = "unknown" }, func(e *pb.InterfaceEvent) { e.Interface.InterfaceId = "XGE99" }, func(e *pb.InterfaceEvent) { e.Interface = nil }, func(e *pb.InterfaceEvent) { e.BootId = uuid.NewString() }} {
		bad := event(base, 2, pb.AdminState_ADMIN_STATE_DOWN)
		change(bad)
		if _, err := s.ApplyEvent(bad); err == nil {
			t.Fatal("invalid event accepted")
		}
	}
	if _, err := s.ApplyEvent(nil); err == nil {
		t.Fatal("nil event accepted")
	}
}
func TestConcurrentMonotonicEvents(t *testing.T) {
	s := newStore([]Target{{DeviceID: "sw1"}})
	base := fixture()
	s.ApplySnapshot("sw1", base)
	var wg sync.WaitGroup
	for worker := range 8 {
		wg.Go(func() {
			for i := range 100 {
				if _, err := s.ApplyEvent(event(base, uint64(worker*100+i+2), pb.AdminState_ADMIN_STATE_DOWN)); err != nil {
					t.Error(err)
				}
				s.Get("sw1")
				s.List()
			}
		})
	}
	wg.Wait()
	got, _ := s.Get("sw1")
	if got.Interfaces[0].Revision != 801 {
		t.Fatal(got)
	}
}
