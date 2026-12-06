package cli

import (
	"bytes"
	"clynos/internal/device"
	"strings"
	"testing"
)

func TestInterfaceConfigQueries(t *testing.T) {
	d, _ := device.New("lab", "switch", 8)
	d.SetDescription("XGE01", "First interface")
	d.SetShutdown("XGE01", true)
	d.SetDescription("XGE07", "Seventh interface")
	s := NewSession(d)
	exec := func(input string, expectedOK bool) string {
		t.Helper()
		var b bytes.Buffer
		if exit, ok := s.Execute(&b, input); exit || ok != expectedOK {
			t.Fatalf("%q: exit=%v ok=%v output=%q", input, exit, ok, b.String())
		}
		assertCRLF(t, b.String())
		return b.String()
	}
	first := "interface XGE01\r\n  description First interface\r\n  shutdown\r\n"
	seventh := "interface XGE07\r\n  description Seventh interface\r\n  no shutdown\r\n"
	for _, input := range []string{"show run int XGE01", "show running-config interface xge01", "sh r i XGE01"} {
		if out := exec(input, true); out != first {
			t.Fatalf("%s: %q", input, out)
		}
	}
	for _, input := range []string{"show this", "where"} {
		if out := exec(input, false); !strings.Contains(out, "Unknown command") {
			t.Fatal(out)
		}
	}
	exec("conf t", true)
	if out := exec("show run int XGE07", true); out != seventh {
		t.Fatal(out)
	}
	for _, input := range []string{"show this", "where"} {
		exec(input, false)
	}
	exec("int XGE01", true)
	if out := exec("sho th", true); out != first {
		t.Fatal(out)
	}
	exec("sh th", false) // "sh" also matches shutdown in interface mode.
	if out := exec("where", true); out != "Current interface: XGE01\r\n" {
		t.Fatal(out)
	}
	if out := exec("show run int XGE07", true); out != seventh {
		t.Fatal(out)
	}
	if out := exec("where", true); !strings.Contains(out, "XGE01") {
		t.Fatal("query changed selection")
	}
	for _, input := range []string{"show run int", "show run int XGE99", "show run int XGE01 extra", "show this extra", "where extra"} {
		exec(input, false)
	}
	if out := exec("show this", true); out != first {
		t.Fatal("failed query changed selection")
	}
	exec("int XGE07", true)
	if out := exec("where", true); !strings.Contains(out, "XGE07") {
		t.Fatal(out)
	}
	if out := exec("show this", true); out != seventh {
		t.Fatal(out)
	}
	exec("exit", true)
	exec("where", false)
	exec("show this", false)
	if out := exec("show run", true); out != strings.ReplaceAll(d.RunningConfig(), "\n", "\r\n") {
		t.Fatal("full show run changed")
	}
}

func TestContextHelpAndIsolation(t *testing.T) {
	d, _ := device.New("lab", "switch", 8)
	a, b := NewSession(d), NewSession(d)
	for _, s := range []*Session{a, b} {
		s.Execute(&bytes.Buffer{}, "conf t")
	}
	a.Execute(&bytes.Buffer{}, "int XGE01")
	b.Execute(&bytes.Buffer{}, "int XGE07")
	for _, tc := range []struct {
		s    *Session
		name string
	}{{a, "XGE01"}, {b, "XGE07"}} {
		var out bytes.Buffer
		tc.s.Execute(&out, "where")
		if out.String() != "Current interface: "+tc.name+"\r\n" {
			t.Fatal(out.String())
		}
	}
	for _, tc := range []struct{ input, want string }{
		{"show run ?", "<cr>"}, {"show run ?", "show running-config interface <interface>"},
		{"show run int ?", "Existing interface name"}, {"show this ?", "<cr>"}, {"?", "where"},
	} {
		var out bytes.Buffer
		a.Execute(&out, tc.input)
		if !strings.Contains(out.String(), tc.want) {
			t.Fatalf("%q: %s", tc.input, out.String())
		}
	}
	operational, global := NewSession(d), NewSession(d)
	global.Execute(&bytes.Buffer{}, "conf t")
	for _, s := range []*Session{operational, global} {
		var out bytes.Buffer
		s.Execute(&out, "help")
		if strings.Contains(out.String(), "show this") || strings.Contains(out.String(), "where") {
			t.Fatal("context commands exposed outside interface mode")
		}
	}
}
