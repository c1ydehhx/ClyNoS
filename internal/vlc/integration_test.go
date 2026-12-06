package vlc

import (
	"bytes"
	"context"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	pb "clynos/api/state/v1"
	"clynos/internal/device"
	"clynos/internal/sshserver"
	"clynos/internal/telemetry"
	"golang.org/x/crypto/ssh"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
)

func startRPC(t *testing.T, register func(*grpc.Server)) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := grpc.NewServer()
	register(server)
	done := make(chan struct{})
	go func() { defer close(done); server.Serve(l) }()
	t.Cleanup(func() { server.Stop(); l.Close(); <-done })
	return l.Addr().String()
}
func controllerFixture(t *testing.T, d *device.Device, interval time.Duration) (*Controller, pb.VLCServiceClient, context.Context) {
	t.Helper()
	address := startRPC(t, func(s *grpc.Server) { pb.RegisterDeviceStateServiceServer(s, &telemetry.DeviceServer{Device: d}) })
	controller, err := New([]Target{{DeviceID: d.State().DeviceID, Address: address}}, interval, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(controller.Close)
	vlcAddr := startRPC(t, func(s *grpc.Server) { pb.RegisterVLCServiceServer(s, controller) })
	conn, err := grpc.NewClient(vlcAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { controller.Run(ctx) })
	t.Cleanup(func() { cancel(); wg.Wait() })
	return controller, pb.NewVLCServiceClient(conn), ctx
}
func awaitState(t *testing.T, client pb.VLCServiceClient, predicate func(*pb.DeviceSnapshot) bool) *pb.DeviceSnapshot {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	var last *pb.DeviceSnapshot
	var err error
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		last, err = client.GetDevice(ctx, &pb.DeviceRequest{DeviceId: "sw1"})
		cancel()
		if err == nil && predicate(last) {
			return last
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("state did not converge: snapshot=%v error=%v", last, err)
	return nil
}
func TestPollingWithoutEvents(t *testing.T) {
	d, _ := device.NewWithIdentity("sw1", "SW1", "switch", 2)
	_, client, _ := controllerFixture(t, d, 30*time.Millisecond)
	awaitState(t, client, func(s *pb.DeviceSnapshot) bool { return s.Interfaces[0].Revision == 1 })
	d.SetShutdown("XGE01", true)
	d.SetHostname("Renamed")
	got := awaitState(t, client, func(s *pb.DeviceSnapshot) bool { return s.Interfaces[0].Revision == 2 && s.Hostname == "Renamed" })
	if got.DeviceId != "sw1" || got.Interfaces[0].AdminState != pb.AdminState_ADMIN_STATE_DOWN {
		t.Fatal(got)
	}
}
func TestSSHShutdownDeliveredByEventBeforeNextPoll(t *testing.T) {
	t.Run("legacy", func(t *testing.T) {
		d, err := device.NewWithIdentity("sw1", "SW1", "switch", 2)
		if err != nil {
			t.Fatal(err)
		}
		testSSHShutdownEvent(t, d, "XGE01", 0, 2)
	})
	t.Run("mixed-hardware", func(t *testing.T) {
		profile := device.HardwareProfile{PortGroups: []device.PortGroup{{SpeedGbps: 100, Count: 48}, {SpeedGbps: 1, Count: 4}}}
		d, err := device.NewWithIdentity("sw1", "SW1", "switch", 0, profile)
		if err != nil {
			t.Fatal(err)
		}
		testSSHShutdownEvent(t, d, "GE04", 51, 52)
	})
}

func testSSHShutdownEvent(t *testing.T, d *device.Device, name string, index, count int) {
	t.Helper()
	deviceAddr := startRPC(t, func(s *grpc.Server) { pb.RegisterDeviceStateServiceServer(s, &telemetry.DeviceServer{Device: d}) })
	c, err := New([]Target{{DeviceID: "sw1", Address: deviceAddr}}, time.Hour, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Close)
	vlcAddr := startRPC(t, func(s *grpc.Server) { pb.RegisterVLCServiceServer(s, c) })
	conn, err := grpc.NewClient(vlcAddr, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	client := pb.NewVLCServiceClient(conn)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { c.Run(ctx) })
	wg.Go(func() {
		if err := telemetry.Publish(ctx, d, vlcAddr, 10*time.Millisecond, time.Second); err != nil {
			t.Error(err)
		}
	})
	t.Cleanup(func() { cancel(); wg.Wait() })
	before := awaitState(t, client, func(s *pb.DeviceSnapshot) bool {
		return len(s.Interfaces) == count && s.Interfaces[index].Revision == 1
	})
	if before.Interfaces[index].InterfaceId != name {
		t.Fatal(before)
	}
	key, err := sshserver.HostKey(filepath.Join(t.TempDir(), "key"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := sshserver.Config("admin", "test-password", key)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	wg.Go(func() {
		if err := sshserver.Serve(ctx, l, cfg, d); err != nil {
			t.Error(err)
		}
	})
	sshClient, err := ssh.Dial("tcp", l.Addr().String(), &ssh.ClientConfig{User: "admin", Auth: []ssh.AuthMethod{ssh.Password("test-password")}, HostKeyCallback: ssh.FixedHostKey(key.PublicKey()), Timeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer sshClient.Close()
	session, err := sshClient.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	var output bytes.Buffer
	session.Stdout = &output
	session.Stdin = strings.NewReader("conf t\nint " + strings.ToLower(name) + "\nshutdown\nend\nquit\n")
	if err := session.Shell(); err != nil {
		t.Fatal(err)
	}
	if err := session.Wait(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "Unknown command") {
		t.Fatal(output.String())
	}
	got := awaitState(t, client, func(s *pb.DeviceSnapshot) bool { return s.Interfaces[index].Revision == 2 })
	if got.BootId != before.BootId || got.Interfaces[index].AdminState != pb.AdminState_ADMIN_STATE_DOWN {
		t.Fatal(got)
	}
	// No second poll can occur within this test. Rejected new-boot events cannot
	// change the cache, and repeated event delivery is idempotent.
	fresh := fixture()
	_, err = client.ReportInterfaceEvent(context.Background(), event(fresh, 100, pb.AdminState_ADMIN_STATE_UP))
	if status.Code(err) != codes.FailedPrecondition {
		t.Fatal(err)
	}
	repeated := event(got, 2, pb.AdminState_ADMIN_STATE_DOWN)
	repeated.Interface = got.Interfaces[index]
	if _, err = client.ReportInterfaceEvent(context.Background(), repeated); err != nil {
		t.Fatal(err)
	}
}
