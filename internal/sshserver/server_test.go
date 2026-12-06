package sshserver

import (
	"bufio"
	"clynos/internal/device"
	"context"
	"golang.org/x/crypto/ssh"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSSHIntegration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hostkey")
	key, e := HostKey(path)
	if e != nil {
		t.Fatal(e)
	}
	again, e := HostKey(path)
	if e != nil || string(key.PublicKey().Marshal()) != string(again.PublicKey().Marshal()) {
		t.Fatal("host key not persistent")
	}
	cfg, e := Config("admin", "test-password", key)
	if e != nil {
		t.Fatal(e)
	}
	l, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	d, _ := device.New("sw1", "switch", 4)
	go func() { done <- Serve(ctx, l, cfg, d) }()
	clientCfg := &ssh.ClientConfig{User: "admin", Auth: []ssh.AuthMethod{ssh.Password("wrong")}, HostKeyCallback: ssh.FixedHostKey(key.PublicKey()), Timeout: time.Second * 3}
	if c, e := ssh.Dial("tcp", l.Addr().String(), clientCfg); e == nil {
		c.Close()
		t.Fatal("bad password accepted")
	}
	clientCfg.Auth = []ssh.AuthMethod{ssh.Password("test-password")}
	client, e := ssh.Dial("tcp", l.Addr().String(), clientCfg)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	for _, tc := range []struct {
		cmd, want string
		bad       bool
	}{{"show version", "▗▄▄▖", false}, {"sh ver", "Version: 0.1.0", false}, {"show int brief", "XGE04", false}, {"sh int bri", "XGE04", false}, {"help", "show interfaces brief", false}, {"?", "show interfaces brief", false}, {"show ?", "show version", false}, {"show", "Incomplete command", true}, {"uname -a", "Unknown command", true}} {
		s, e := client.NewSession()
		if e != nil {
			t.Fatal(e)
		}
		out, e := s.CombinedOutput(tc.cmd)
		s.Close()
		if (e != nil) != tc.bad || !strings.Contains(string(out), tc.want) {
			t.Fatalf("%s: %s %v", tc.cmd, out, e)
		}
	}
	t.Run("interactive help preserves input", func(t *testing.T) {
		s, err := client.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if err := s.RequestPty("xterm", 24, 80, ssh.TerminalModes{}); err != nil {
			t.Fatal(err)
		}
		in, err := s.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		out, err := s.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Shell(); err != nil {
			t.Fatal(err)
		}
		reader := bufio.NewReader(out)
		readUntil := func(suffix string) string {
			t.Helper()
			result := make(chan string, 1)
			go func() {
				var b strings.Builder
				for {
					ch, err := reader.ReadByte()
					if err != nil {
						result <- b.String()
						return
					}
					b.WriteByte(ch)
					if strings.HasSuffix(b.String(), suffix) {
						result <- b.String()
						return
					}
				}
			}()
			select {
			case output := <-result:
				if !strings.HasSuffix(output, suffix) {
					t.Fatalf("session ended before %q: %q", suffix, output)
				}
				return output
			case <-time.After(5 * time.Second):
				t.Fatalf("timed out waiting for %q", suffix)
				return ""
			}
		}
		readUntil("sw1> ")
		io.WriteString(in, "?") // Help must appear before Enter is sent.
		output := readUntil("sw1> ")
		if !strings.Contains(output, "show version") || !strings.Contains(output, "\r\nsw1> ") {
			t.Fatal(output)
		}
		// Exercise editing and history over SSH, waiting for command output rather
		// than intermediate prompts emitted while repainting an edited line.
		io.WriteString(in, "show versin\x1b[Do\x1b[C\r")
		readUntil("Hostname: sw1\r\n")
		readUntil("sw1> ")
		io.WriteString(in, "\x1b[A\r")
		readUntil("Hostname: sw1\r\n")
		readUntil("sw1> ")
		io.WriteString(in, "show int bri\x1b[A\x1b[B\r")
		readUntil("XGE04")
		readUntil("sw1> ")
		if strings.Contains(output, "hostname") {
			t.Fatal("operational help must not expose hostname")
		}
		io.WriteString(in, "sh int ?")
		output = readUntil("sw1> sh int ")
		if !strings.Contains(output, "show interfaces brief") || strings.Contains(output, "show version") {
			t.Fatal(output)
		}
		io.WriteString(in, "bri\r")
		if output := readUntil("sw1> "); !strings.Contains(output, "XGE04") {
			t.Fatal(output)
		}
		io.WriteString(in, "help\r")
		output = readUntil("sw1> ")
		if !strings.Contains(output, "show version") || !strings.Contains(output, "\r\nsw1> ") {
			t.Fatal(output)
		}
		io.WriteString(in, "hostname Forbidden\r")
		if output := readUntil("sw1> "); !strings.Contains(output, "Unknown command") {
			t.Fatal("hostname was accepted outside configuration mode: " + output)
		}
		io.WriteString(in, "conf t\r")
		readUntil("sw1(config)# ")
		io.WriteString(in, "hostname ?")
		if output := readUntil("sw1(config)# hostname "); !strings.Contains(output, "<hostname>") {
			t.Fatal(output)
		}
		io.WriteString(in, "Core-SW1\r")
		readUntil("Core-SW1(config)# ")
		defer d.SetHostname("sw1") // Restore the name for subsequent test sessions.

		// A separate SSH connection sees the shared name but starts in operational mode.
		observer, err := ssh.Dial("tcp", l.Addr().String(), clientCfg)
		if err != nil {
			t.Fatal(err)
		}
		defer observer.Close()
		for _, tc := range []struct {
			command, want string
			bad           bool
		}{
			{"show version", "Hostname: Core-SW1", false},
			{"hostname Forbidden", "Unknown command", true},
			{"help", "configure terminal", false},
		} {
			other, err := observer.NewSession()
			if err != nil {
				t.Fatal(err)
			}
			out, err := other.CombinedOutput(tc.command)
			other.Close()
			if (err != nil) != tc.bad || !strings.Contains(string(out), tc.want) {
				t.Fatalf("observer %q: %s %v", tc.command, out, err)
			}
			if tc.command == "help" && strings.Contains(string(out), "hostname") {
				t.Fatal("configuration mode leaked to another connection")
			}
		}
		io.WriteString(in, "hostname -invalid\r")
		if output := readUntil("Core-SW1(config)# "); !strings.Contains(output, "invalid hostname") {
			t.Fatal(output)
		}
		for _, name := range []string{"FAB63_R3_X01-D4815-28-32-LTOR-NS", strings.Repeat("H", 128)} {
			io.WriteString(in, "hostname "+name+"\r")
			readUntil(name + "(config)# ")
			io.WriteString(in, "show version\r")
			readUntil("Hostname: " + name + "\r\n")
			readUntil(name + "(config)# ")
		}
		io.WriteString(in, "hostname "+strings.Repeat("H", 129)+"\r")
		readUntil("invalid hostname")
		readUntil(strings.Repeat("H", 128) + "(config)# ")
		if err := s.WindowChange(24, 40); err != nil {
			t.Fatal(err)
		}
		io.WriteString(in, "show versin\x1b[Do\x1b[C\r")
		readUntil("Hostname: " + strings.Repeat("H", 128) + "\r\n")
		readUntil(strings.Repeat("H", 128) + "(config)# ")
		io.WriteString(in, "hostname Core-SW1\r")
		readUntil("Core-SW1(config)# ")
		io.WriteString(in, "exit\r")
		readUntil("Core-SW1> ") // Exit configuration mode without disconnecting.
		io.WriteString(in, "hostname Forbidden\r")
		if output := readUntil("Core-SW1> "); !strings.Contains(output, "Unknown command") {
			t.Fatal(output)
		}
		io.WriteString(in, "conf t\rend\r")
		readUntil("Core-SW1> ")
		io.WriteString(in, "exit\r")
		if err := s.Wait(); err != nil {
			t.Fatal(err)
		}
	})
	s, e := client.NewSession()
	if e != nil {
		t.Fatal(e)
	}
	if e = s.RequestPty("xterm", 24, 80, ssh.TerminalModes{}); e != nil {
		t.Fatal(e)
	}
	in, _ := s.StdinPipe()
	out, _ := s.StdoutPipe()
	if e = s.Shell(); e != nil {
		t.Fatal(e)
	}
	result := make(chan string, 1)
	go func() { b, _ := io.ReadAll(out); result <- string(b) }()
	io.WriteString(in, "show version\rexit\r")
	select {
	case output := <-result:
		if !strings.Contains(output, "sw1> ") || !strings.Contains(output, "Version: 0.1.0") {
			t.Fatal(output)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shell timed out")
	}
	s.Close()
	// Shutdown must also close an idle unauthenticated connection.
	idle, e := net.Dial("tcp", l.Addr().String())
	if e != nil {
		t.Fatal(e)
	}
	defer idle.Close()
	cancel()
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown timed out")
	}
}
func TestRequireCredentials(t *testing.T) {
	if _, e := Config("admin", "", nil); e == nil {
		t.Fatal("empty password accepted")
	}
}
