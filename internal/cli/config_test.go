package cli

import (
	"bytes"
	"clynos/internal/device"
	"strings"
	"testing"
)

func TestConfigurationMode(t *testing.T) {
	d, _ := device.New("lab", "switch", 4)
	s := NewSession(d)
	for _, step := range []struct {
		input, prompt, output string
		exit, ok              bool
	}{
		{"hostname Forbidden", "lab> ", "Unknown command", false, false},
		{"configure", "lab> ", "Incomplete command", false, false},
		{"conf t", "lab(config)# ", "Enter configuration", false, true},
		{"hostname Edge-SW1", "Edge-SW1(config)# ", "", false, true},
		{"sh ver", "Edge-SW1(config)# ", "Hostname: Edge-SW1", false, true},
		{"ho Core-SW2", "Core-SW2(config)# ", "", false, true},
		{"h", "Core-SW2(config)# ", "Ambiguous command", false, false},
		{"hostname", "Core-SW2(config)# ", "Incomplete command", false, false},
		{"hostname -invalid", "Core-SW2(config)# ", "invalid hostname", false, false},
		{"hostname Good extra", "Core-SW2(config)# ", "Too many arguments", false, false},
		{"exit", "Core-SW2> ", "", false, true},
		{"hostname Forbidden", "Core-SW2> ", "Unknown command", false, false},
		{"configure terminal", "Core-SW2(config)# ", "Enter configuration", false, true},
		{"end", "Core-SW2> ", "", false, true},
		{"exit", "Core-SW2> ", "", true, true},
	} {
		var b bytes.Buffer
		exit, ok := s.Execute(&b, step.input)
		if exit != step.exit || ok != step.ok || s.Prompt() != step.prompt || !strings.Contains(b.String(), step.output) {
			t.Fatalf("%q: exit=%v ok=%v prompt=%q output=%q", step.input, exit, ok, s.Prompt(), b.String())
		}
		assertCRLF(t, b.String())
	}
}

func TestConfigurationHelp(t *testing.T) {
	d, _ := device.New("lab", "host", 0)
	s := NewSession(d)
	for _, input := range []string{"help", "?"} {
		var b bytes.Buffer
		s.Execute(&b, input)
		if strings.Contains(b.String(), "hostname") || !strings.Contains(b.String(), "configure terminal") {
			t.Fatalf("operational help exposed a configuration command: %s", b.String())
		}
	}
	s.Execute(&bytes.Buffer{}, "conf t")
	for _, step := range []struct{ input, output string }{
		{"help", "hostname <hostname>"},
		{"?", "hostname <hostname>"},
		{"hostname ?", "<hostname>"},
		{"ho ?", "<hostname>"},
		{"hostname Edge-SW1 ?", "<cr>"},
		{"hostname Edge-SW1?", "<cr>"},
		{"hostname too many ?", "Too many arguments"},
	} {
		var b bytes.Buffer
		s.Execute(&b, step.input)
		if !strings.Contains(b.String(), step.output) || d.Hostname() != "lab" {
			t.Fatalf("%q: %q, hostname=%q", step.input, b.String(), d.Hostname())
		}
	}
}

func TestModesAreLocalAndHostnameIsShared(t *testing.T) {
	d, _ := device.New("lab", "host", 0)
	first, second := NewSession(d), NewSession(d)
	first.Execute(&bytes.Buffer{}, "conf t")
	first.Execute(&bytes.Buffer{}, "hostname Shared-Host")
	if first.Prompt() != "Shared-Host(config)# " || second.Prompt() != "Shared-Host> " {
		t.Fatal("mode leaked between sessions or hostname was not shared")
	}
	var b bytes.Buffer
	if _, ok := second.Execute(&b, "hostname Wrong"); ok || !strings.Contains(b.String(), "Unknown command") {
		t.Fatal("another session inherited configuration mode")
	}
	b.Reset()
	second.Execute(&b, "show version")
	if !strings.Contains(b.String(), "Hostname: Shared-Host") {
		t.Fatal("another session did not see the running hostname")
	}
	if NewSession(d).Prompt() != "Shared-Host> " {
		t.Fatal("a new session must use operational mode and the current hostname")
	}
}

func TestInteractiveConfiguration(t *testing.T) {
	d, _ := device.New("lab", "host", 0)
	var b bytes.Buffer
	// '?' must preserve mode, prefix and the case of the argument while editing.
	input := "conf t\rhostname ?Edge-Host\rsh ver\rexit\rhostname forbidden\rquit\r"
	if err := Run(strings.NewReader(input), &b, d, true); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"lab(config)# hostname Edge-Host\r\n", "Edge-Host(config)# sh ver", "Hostname: Edge-Host", "Edge-Host> hostname forbidden", "Unknown command"} {
		if !strings.Contains(b.String(), want) {
			t.Fatalf("missing %q: %q", want, b.String())
		}
	}
	assertCRLF(t, b.String())
}

func TestConfigurationControlKeys(t *testing.T) {
	for _, input := range []string{
		"conf t\rhostname Unsubmitted\x03end\rquit\r",
		"conf t\rhostname Unsubmitted\x1aquit\r",
		"conf t\rquit\r",
	} {
		d, _ := device.New("lab", "host", 0)
		var b bytes.Buffer
		if err := Run(strings.NewReader(input), &b, d, true); err != nil || d.Hostname() != "lab" {
			t.Fatalf("control key changed hostname: %q, %v", b.String(), err)
		}
	}
}

func TestLongHostnames(t *testing.T) {
	d, _ := device.New("lab", "switch", 0)
	s := NewSession(d)
	s.Execute(&bytes.Buffer{}, "conf t")
	for _, name := range []string{"FAB63_R3_X01-D4815-28-32-LTOR-NS", strings.Repeat("H", 128)} {
		var b bytes.Buffer
		if _, ok := s.Execute(&b, "hostname "+name); !ok || s.Prompt() != name+"(config)# " {
			t.Fatalf("hostname %q was rejected: %s", name, b.String())
		}
		b.Reset()
		s.Execute(&b, "show version")
		if !strings.Contains(b.String(), "Hostname: "+name+"\r\n") {
			t.Fatalf("show version truncated the hostname: %s", b.String())
		}
	}
	var b bytes.Buffer
	if _, ok := s.Execute(&b, "hostname "+strings.Repeat("H", 129)); ok || d.Hostname() != strings.Repeat("H", 128) {
		t.Fatal("129-character hostname must be rejected without changing the name")
	}
	b.Reset()
	s.Execute(&b, "hostname ?")
	if !strings.Contains(b.String(), "1-128") || !strings.Contains(b.String(), "underscores") {
		t.Fatal("help must describe the supported hostname format")
	}
}
