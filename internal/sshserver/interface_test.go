package sshserver

import (
	"bufio"
	"context"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"clynos/internal/device"
	"golang.org/x/crypto/ssh"
)

type testShell struct {
	session *ssh.Session
	input   io.WriteCloser
	output  *bufio.Reader
}

func openTestShell(t *testing.T, client *ssh.Client, rows int) *testShell {
	t.Helper()
	s, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := s.RequestPty("xterm", rows, 80, ssh.TerminalModes{}); err != nil {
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
	return &testShell{s, in, bufio.NewReader(out)}
}

func (s *testShell) send(t *testing.T, input string) {
	t.Helper()
	if _, err := io.WriteString(s.input, input); err != nil {
		t.Fatal(err)
	}
}

func (s *testShell) until(t *testing.T, suffix string) string {
	t.Helper()
	result := make(chan string, 1)
	go func() {
		var b strings.Builder
		for {
			c, err := s.output.ReadByte()
			if err != nil {
				result <- b.String()
				return
			}
			b.WriteByte(c)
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

func TestSSHInterfaceConfigAndPager(t *testing.T) {
	key, err := HostKey(filepath.Join(t.TempDir(), "hostkey"))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Config("admin", "test-password", key)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	startupPath := filepath.Join(t.TempDir(), device.StartupFilename)
	d, err := device.NewWithStartup("sw1", "switch", 12, startupPath)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, l, cfg, d) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("server did not shut down")
		}
	})
	client, err := ssh.Dial("tcp", l.Addr().String(), &ssh.ClientConfig{User: "admin", Auth: []ssh.AuthMethod{ssh.Password("test-password")}, HostKeyCallback: ssh.FixedHostKey(key.PublicKey()), Timeout: 3 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	a, b := openTestShell(t, client, 24), openTestShell(t, client, 24)
	a.until(t, "sw1> ")
	b.until(t, "sw1> ")
	a.send(t, "conf t\rint xge04\r")
	a.until(t, "sw1(config-if)# ")
	a.send(t, "description Interface 04 to ClyNoS-SW02\r")
	a.until(t, "sw1(config-if)# ")
	a.send(t, "shutdown\r")
	a.until(t, "sw1(config-if)# ")
	a.send(t, "int XGE07\r")
	a.until(t, "sw1(config-if)# ")
	a.send(t, "description Seventh link\r")
	a.until(t, "sw1(config-if)# ")
	a.send(t, "int XGE04\r")
	a.until(t, "sw1(config-if)# ")
	a.send(t, "show this\r")
	if out := a.until(t, "sw1(config-if)# "); !strings.Contains(out, "interface XGE04\r\n  description Interface 04 to ClyNoS-SW02\r\n  shutdown\r\n") || strings.Contains(out, "interface XGE07\r\n") {
		t.Fatal(out)
	}
	a.send(t, "where\r")
	if out := a.until(t, "sw1(config-if)# "); !strings.Contains(out, "Current interface: XGE04\r\n") {
		t.Fatal(out)
	}
	a.send(t, "show run int XGE07\r")
	if out := a.until(t, "sw1(config-if)# "); !strings.Contains(out, "interface XGE07\r\n  description Seventh link\r\n  no shutdown\r\n") {
		t.Fatal(out)
	}
	a.send(t, "where\r")
	if out := a.until(t, "sw1(config-if)# "); !strings.Contains(out, "Current interface: XGE04\r\n") {
		t.Fatal("query changed selected interface: " + out)
	}
	b.send(t, "conf t\rint XGE02\r")
	b.until(t, "sw1(config-if)# ")
	b.send(t, "description Separate session\r")
	b.until(t, "sw1(config-if)# ")
	b.send(t, "where\r")
	if out := b.until(t, "sw1(config-if)# "); !strings.Contains(out, "Current interface: XGE02\r\n") {
		t.Fatal(out)
	}
	exec := func(command string) string {
		t.Helper()
		s, err := client.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		out, err := s.CombinedOutput(command)
		if err != nil {
			t.Fatal(err)
		}
		return string(out)
	}
	config := exec("show run")
	if out := exec("sh r i xge04"); out != "interface XGE04\r\n  description Interface 04 to ClyNoS-SW02\r\n  shutdown\r\n" {
		t.Fatal(out)
	}
	for _, command := range []string{"show this", "where", "show run int XGE99"} {
		s, err := client.NewSession()
		if err != nil {
			t.Fatal(err)
		}
		out, err := s.CombinedOutput(command)
		s.Close()
		if err == nil || !strings.Contains(string(out), "command") && !strings.Contains(string(out), "unknown interface") {
			t.Fatalf("%s: %q %v", command, out, err)
		}
	}
	for _, want := range []string{"hostname sw1\r\n", "interface XGE04\r\n  description Interface 04 to ClyNoS-SW02\r\n  shutdown\r\n", "interface XGE02\r\n  description Separate session\r\n  no shutdown\r\n", "interface XGE12\r\n"} {
		if !strings.Contains(config, want) {
			t.Fatal(config)
		}
	}
	if strings.Contains(config, "--More--") || strings.Contains(config, "\x1b") {
		t.Fatal("SSH exec must return unpaged plain configuration")
	}
	brief := exec("show int bri")
	if !strings.Contains(brief, "administratively down") || !strings.Contains(brief, "Interface 04 to ClyNoS-SW02") {
		t.Fatal(brief)
	}
	a.send(t, "hostname forbidden\r")
	if out := a.until(t, "sw1(config-if)# "); !strings.Contains(out, "Unknown command") {
		t.Fatal(out)
	}
	a.send(t, "no shutdown\r")
	a.until(t, "sw1(config-if)# ")
	a.send(t, "no description\r")
	a.until(t, "sw1(config-if)# ")
	a.send(t, "exit\r")
	a.until(t, "sw1(config)# ")
	a.send(t, "int XGE99\r")
	if out := a.until(t, "sw1(config)# "); !strings.Contains(out, "unknown interface") {
		t.Fatal(out)
	}
	a.send(t, "end\r")
	a.until(t, "sw1> ")
	if out := exec("show run"); strings.Contains(out, "Interface 04 to") || !strings.Contains(out, "Separate session") {
		t.Fatal(out)
	}
	if out := exec("copy run start"); !strings.Contains(out, "Copy complete") {
		t.Fatal(out)
	}
	saved := exec("cat startup-config.cfg")
	if saved != exec("show run") || saved != exec("show start") {
		t.Fatal("saved configuration differs from running snapshot")
	}
	if out := exec("dir"); !strings.Contains(out, device.StartupFilename) {
		t.Fatal(out)
	}
	a.send(t, "conf t\rint XGE07\r")
	a.until(t, "sw1(config-if)# ")
	a.send(t, "description Unsaved change\r")
	a.until(t, "sw1(config-if)# ")
	a.send(t, "end\r")
	a.until(t, "sw1> ")
	if out := exec("cat startup-config.cfg"); out != saved {
		t.Fatal("startup config changed without copy")
	}
	booted, err := device.NewWithStartup("default", "switch", 12, startupPath)
	if err != nil || strings.ReplaceAll(booted.RunningConfig(), "\n", "\r\n") != saved {
		t.Fatalf("saved SSH config did not reload: %v", err)
	}

	pager := openTestShell(t, client, 6)
	pager.until(t, "sw1> ")
	pager.send(t, "show run\r\n")
	pager.until(t, "--More-- 1-5/")
	pager.send(t, " ")
	pager.until(t, "--More-- 6-10/")
	pager.send(t, "G")
	pager.until(t, "(END)")
	pager.send(t, "g")
	pager.until(t, "--More-- 1-5/")
	pager.send(t, "q")
	pager.until(t, "\x1b[?25h\x1b[?1049l")
	pager.until(t, "sw1> ")
	// The pager must consume only its own keys, leaving the CLI usable.
	pager.send(t, "conf t\r")
	pager.until(t, "sw1(config)# ")
	pager.send(t, "end\r")
	pager.until(t, "sw1> ")
	if ok, err := pager.session.SendRequest("window-change", true, ssh.Marshal(struct{ Columns, Rows, Width, Height uint32 }{80, 10, 0, 0})); err != nil || !ok {
		t.Fatal(err)
	}
	pager.send(t, "show run\r")
	pager.until(t, "--More-- 1-9/")
	pager.send(t, "\x03")
	pager.until(t, "sw1> ")
}
