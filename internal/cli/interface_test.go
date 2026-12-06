package cli

import (
	"bytes"
	"clynos/internal/device"
	"strings"
	"testing"
)

func TestInterfaceConfiguration(t *testing.T) {
	d, _ := device.New("lab", "switch", 4)
	s := NewSession(d)
	for _, tc := range []struct {
		input, prompt, output string
		ok                    bool
	}{
		{"interface XGE01", "lab> ", "Unknown command", false},
		{"description forbidden", "lab> ", "Unknown command", false},
		{"conf t", "lab(config)# ", "", true},
		{"description forbidden", "lab(config)# ", "Unknown command", false},
		{"int XGE99", "lab(config)# ", "unknown interface", false},
		{"int xge04", "lab(config-if)# ", "", true},
		{"hostname Forbidden", "lab(config-if)# ", "Unknown command", false},
		{"desc Interface 04  to ClyNoS-SW02", "lab(config-if)# ", "", true},
		{"shut", "lab(config-if)# ", "", true},
		{"show run", "lab(config-if)# ", "interface XGE04\r\n  description Interface 04  to ClyNoS-SW02\r\n  shutdown\r\n", true},
		{"show int bri", "lab(config-if)# ", "administratively down", true},
		{"no shut", "lab(config-if)# ", "", true},
		{"no desc", "lab(config-if)# ", "", true},
		{"description", "lab(config-if)# ", "Incomplete command", false},
		{"shutdown extra", "lab(config-if)# ", "Unknown command", false},
		{"exit", "lab(config)# ", "", true},
		{"int XGE01", "lab(config-if)# ", "", true},
		{"end", "lab> ", "", true},
	} {
		var b bytes.Buffer
		exit, ok := s.Execute(&b, tc.input)
		if exit || ok != tc.ok || s.Prompt() != tc.prompt || !strings.Contains(b.String(), tc.output) {
			t.Fatalf("%q: ok=%v prompt=%q output=%q", tc.input, ok, s.Prompt(), b.String())
		}
		assertCRLF(t, b.String())
	}
	p, _ := d.Interface("XGE04")
	if p.Description != "" || p.Shutdown || p.Status != "down" {
		t.Fatal(p)
	}
	for _, input := range []string{"show run", "sh r", "show running-config"} {
		var b bytes.Buffer
		if _, ok := Execute(&b, d, input); !ok || b.String() != strings.ReplaceAll(d.RunningConfig(), "\n", "\r\n") {
			t.Fatalf("%s: %s", input, b.String())
		}
	}
}

func TestInterfaceModeIsolationAndHelp(t *testing.T) {
	d, _ := device.New("lab", "switch", 4)
	a, b := NewSession(d), NewSession(d)
	for _, s := range []*Session{a, b} {
		s.Execute(&bytes.Buffer{}, "conf t")
	}
	a.Execute(&bytes.Buffer{}, "int XGE01")
	b.Execute(&bytes.Buffer{}, "int XGE02")
	a.Execute(&bytes.Buffer{}, "description First link")
	b.Execute(&bytes.Buffer{}, "description Second link")
	a.Execute(&bytes.Buffer{}, "shutdown")
	first, _ := d.Interface("XGE01")
	second, _ := d.Interface("XGE02")
	if first.Description != "First link" || !first.Shutdown || second.Description != "Second link" || second.Shutdown {
		t.Fatal("interface selection leaked between sessions")
	}
	var out bytes.Buffer
	a.Execute(&out, "?")
	for _, want := range []string{"description <text>", "no shutdown", "no description"} {
		if !strings.Contains(out.String(), want) {
			t.Fatal(out.String())
		}
	}
	if strings.Contains(out.String(), "hostname") {
		t.Fatal(out.String())
	}
	out.Reset()
	a.Execute(&out, "desc ?")
	if !strings.Contains(out.String(), "printable ASCII") || strings.Contains(out.String(), "Device name") {
		t.Fatal(out.String())
	}
	out.Reset()
	a.Execute(&out, "desc Link to Core ?")
	if !strings.Contains(out.String(), "<cr>") {
		t.Fatal(out.String())
	}
	out.Reset()
	a.Execute(&out, "description "+strings.Repeat("x", 257))
	if !strings.Contains(out.String(), "at most") {
		t.Fatal(out.String())
	}
	if p, _ := d.Interface("XGE01"); p.Description != "First link" {
		t.Fatal(p)
	}
	var transcript bytes.Buffer
	Run(strings.NewReader("conf t\rint XGE01\r\x1aquit\r"), &transcript, d, true)
	if !strings.Contains(transcript.String(), "^Z\r\nlab> ") {
		t.Fatal(transcript.String())
	}
}
