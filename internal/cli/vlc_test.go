package cli

import (
	"bytes"
	pb "clynos/api/state/v1"
	"encoding/json"
	"fmt"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"strings"
	"testing"
)

type testVLCView struct{ snapshot *pb.DeviceSnapshot }

func (v *testVLCView) Get(id string) (*pb.DeviceSnapshot, error) {
	if v.snapshot == nil || v.snapshot.DeviceId != id {
		return nil, status.Error(codes.NotFound, "device has not been polled successfully")
	}
	return v.snapshot, nil
}
func (v *testVLCView) List() *pb.DeviceList {
	out := &pb.DeviceList{}
	if v.snapshot != nil {
		out.Devices = []*pb.DeviceSnapshot{v.snapshot}
	}
	return out
}
func testVLCData() *testVLCView {
	return &testVLCView{snapshot: &pb.DeviceSnapshot{DeviceId: "sw1", Hostname: "SW1", BootId: "550e8400-e29b-41d4-a716-446655440000", Interfaces: []*pb.InterfaceState{{InterfaceId: "XGE01", AdminState: pb.AdminState_ADMIN_STATE_UP, Revision: 1}, {InterfaceId: "XGE02", AdminState: pb.AdminState_ADMIN_STATE_DOWN, Revision: 9007199254740993}}}}
}
func TestVLCCommands(t *testing.T) {
	view := testVLCData()
	s := NewVLCSession(view)
	before := proto.Clone(view.snapshot)
	for _, tc := range []struct {
		input, want string
		ok          bool
	}{
		{"show devices", "SW1", true}, {"show int bri", "ADMIN_STATE_DOWN", true}, {"sh i b", "9007199254740993", true},
		{"show version", "Virtual Link Controller", true}, {"?", "show device <device_id>", true}, {"help", "show interfaces brief", true},
		{"show device missing", "not been polled", false}, {"show device", "Incomplete command", false}, {"show dev sw1", "Ambiguous command", false},
		{"show device sw1 extra", "Too many arguments", false}, {"configure terminal", "Unknown command", false}, {"shutdown", "Unknown command", false},
		{"uname -a", "Unknown command", false},
	} {
		var b bytes.Buffer
		exit, ok := s.Execute(&b, tc.input)
		if exit || ok != tc.ok || !strings.Contains(b.String(), tc.want) {
			t.Fatalf("%q: %v %q", tc.input, ok, b.String())
		}
		assertCRLF(t, b.String())
	}
	var b bytes.Buffer
	s.Execute(&b, "show device sw1")
	var got map[string]any
	if err := json.Unmarshal(b.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got["device_id"] != "sw1" || got["interfaces"].([]any)[1].(map[string]any)["revision"] != "9007199254740993" {
		t.Fatal(got)
	}
	if !proto.Equal(before, view.snapshot) {
		t.Fatal("VLC CLI modified cached state")
	}
	view.snapshot.Hostname = "Updated"
	b.Reset()
	s.Execute(&b, "show devices")
	if !strings.Contains(b.String(), "Updated") {
		t.Fatal("CLI did not read current cache")
	}
	if exit, ok := s.Execute(&b, "quit"); !exit || !ok {
		t.Fatal("quit did not end session")
	}
	empty := NewVLCSession(&testVLCView{})
	b.Reset()
	empty.Execute(&b, "show devices")
	if !strings.Contains(b.String(), "No synchronized devices") {
		t.Fatal(b.String())
	}
}
func TestVLCTerminalEditingHelpAndPager(t *testing.T) {
	view := testVLCData()
	var out bytes.Buffer
	input := "?sh int bri\r\x1b[A\rquit\r"
	if err := RunSession(strings.NewReader(input), &out, NewVLCSession(view), true, NewTerminalSize(80)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "vlc> ") || strings.Count(out.String(), "Admin state") != 2 || strings.Contains(out.String(), "Unknown command") {
		t.Fatal(out.String())
	}
	many := &testVLCView{snapshot: &pb.DeviceSnapshot{DeviceId: "sw1", Hostname: "SW1", BootId: view.snapshot.BootId}}
	for i := range 40 {
		many.snapshot.Interfaces = append(many.snapshot.Interfaces, &pb.InterfaceState{InterfaceId: fmt.Sprintf("XGE%02d", i+1), Revision: 1, AdminState: pb.AdminState_ADMIN_STATE_UP})
	}
	out.Reset()
	input = "show int bri\rGqquit\r"
	if err := RunSession(strings.NewReader(input), &out, NewVLCSession(many), true, NewTerminalSize(80)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "--More--") || !strings.Contains(out.String(), "XGE40") || !strings.Contains(out.String(), "\x1b[?25h\x1b[?1049lvlc> quit") {
		t.Fatal(out.String())
	}
}
