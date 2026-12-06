package sshserver

import (
	"context"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	pb "clynos/api/state/v1"
	"clynos/internal/cli"
	"clynos/internal/device"
	"clynos/internal/telemetry"
	"clynos/internal/vlc"
	"golang.org/x/crypto/ssh"
	"google.golang.org/protobuf/encoding/protojson"
)

func TestVLCSSH(t *testing.T) {
	controller, err := vlc.New([]vlc.Target{{DeviceID: "sw1", Address: "127.0.0.1:1"}}, time.Second, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	d, _ := device.NewWithIdentity("sw1", "SW1", "switch", 2)
	d.SetShutdown("XGE02", true)
	if err := controller.Store.ApplySnapshot("sw1", telemetry.Snapshot(d)); err != nil {
		t.Fatal(err)
	}
	key, err := HostKey(filepath.Join(t.TempDir(), "vlc-key"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Config("admin", "test-password", key)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- ServeSessions(ctx, listener, cfg, func() cli.CommandSession { return cli.NewVLCSession(controller.Store) })
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("VLC SSH did not stop")
		}
	})
	clientCfg := &ssh.ClientConfig{User: "admin", Auth: []ssh.AuthMethod{ssh.Password("wrong")}, HostKeyCallback: ssh.FixedHostKey(key.PublicKey()), Timeout: time.Second}
	if client, err := ssh.Dial("tcp", listener.Addr().String(), clientCfg); err == nil {
		client.Close()
		t.Fatal("wrong password accepted")
	}
	clientCfg.Auth = []ssh.AuthMethod{ssh.Password("test-password")}
	client, err := ssh.Dial("tcp", listener.Addr().String(), clientCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	for _, tc := range []struct {
		command, want string
		bad           bool
	}{{"show devices", "SW1", false}, {"show int brief", "ADMIN_STATE_DOWN", false}, {"show version", "Virtual Link Controller", false}, {"uname -a", "Unknown command", true}, {"configure terminal", "Unknown command", true}} {
		s, err := client.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		out, err := s.CombinedOutput(tc.command)
		s.Close()
		if (err != nil) != tc.bad || !strings.Contains(string(out), tc.want) {
			t.Fatalf("%s: %s %v", tc.command, out, err)
		}
	}
	s, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	data, err := s.CombinedOutput("show device sw1")
	s.Close()
	if err != nil {
		t.Fatal(err)
	}
	snapshot := &pb.DeviceSnapshot{}
	if err := protojson.Unmarshal(data, snapshot); err != nil || snapshot.DeviceId != "sw1" || snapshot.Interfaces[1].Revision != 2 {
		t.Fatalf("%s %v", data, err)
	}
	shell := openTestShell(t, client, 6)
	shell.until(t, "vlc> ")
	shell.send(t, "?")
	if out := shell.until(t, "vlc> "); !strings.Contains(out, "show devices") {
		t.Fatal(out)
	}
	shell.send(t, "show device sw1\r")
	shell.until(t, "--More--")
	shell.send(t, "G")
	shell.until(t, "(END)")
	shell.send(t, "q")
	shell.until(t, "\x1b[?25h\x1b[?1049l")
	shell.until(t, "vlc> ")
	d.SetHostname("Updated")
	controller.Store.ApplySnapshot("sw1", telemetry.Snapshot(d))
	shell.send(t, "show devices\r")
	if out := shell.until(t, "vlc> "); !strings.Contains(out, "Updated") {
		t.Fatal(out)
	}
	shell.send(t, "exit\r")
}
func TestSharedPasswordDefaults(t *testing.T) {
	t.Setenv("CLYNOS_PASSWORD", "")
	if Password() != "1qaz@WSX" {
		t.Fatal("default password changed")
	}
	t.Setenv("CLYNOS_PASSWORD", "custom")
	if Password() != "custom" {
		t.Fatal("override ignored")
	}
}
