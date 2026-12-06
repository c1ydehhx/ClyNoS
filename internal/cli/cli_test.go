package cli

import (
	"bytes"
	"clynos"
	"clynos/internal/device"
	"strings"
	"testing"
)

func TestCommands(t *testing.T) {
	d, _ := device.New("lab", "host", 0)
	for _, tc := range []struct {
		cmd, want string
		ok        bool
	}{{"show int brief", "eth2", true}, {"show interfaces brief", "1 Gbps", true}, {"show version", "0.1.0", true}, {"help", "show version", true}, {"delete all", "Unknown command", false}} {
		var b bytes.Buffer
		_, ok := Execute(&b, d, tc.cmd)
		if ok != tc.ok || !strings.Contains(b.String(), tc.want) {
			t.Fatalf("%s: %q", tc.cmd, b.String())
		}
	}
}
func TestInteractive(t *testing.T) {
	d, _ := device.New("lab", "host", 0)
	var b bytes.Buffer
	if e := Run(strings.NewReader("show versiox\b n\x03show version\nexit\n"), &b, d, true); e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(b.String(), "Version: 0.1.0") || !strings.Contains(b.String(), "lab> ") {
		t.Fatal(b.String())
	}
}
func TestLongCommand(t *testing.T) {
	d, _ := device.New("lab", "host", 0)
	var b bytes.Buffer
	Run(strings.NewReader(strings.Repeat("a", 4097)), &b, d, false)
	if !strings.Contains(b.String(), "too long") {
		t.Fatal("missing length limit")
	}
}

func TestCRLF(t *testing.T) {
	d, _ := device.New("lab", "host", 0)
	var b bytes.Buffer
	Run(strings.NewReader("show version\r\nexit\r\n"), &b, d, false)
	if strings.Count(b.String(), "lab> ") != 2 {
		t.Fatal(b.String())
	}
}

func TestAbbreviatedCommands(t *testing.T) {
	d, _ := device.New("lab", "host", 0)
	for _, tc := range []struct{ canonical, abbreviated string }{
		{"show interfaces brief", "show int bri"},
		{"show interfaces brief", "sh i b"},
		{"show interfaces brief", "s interface br"},
		{"show interfaces brief", " SHOW\tINT\tBRI "},
		{"show version", "sh ver"},
		{"show version", "s v"},
		{"help", "h"},
		{"exit", "ex"},
		{"quit", "q"},
	} {
		t.Run(tc.abbreviated, func(t *testing.T) {
			var want, got bytes.Buffer
			wantExit, wantOK := Execute(&want, d, tc.canonical)
			gotExit, gotOK := Execute(&got, d, tc.abbreviated)
			if gotExit != wantExit || gotOK != wantOK || got.String() != want.String() {
				t.Fatalf("%q differs from %q: %q", tc.abbreviated, tc.canonical, got.String())
			}
		})
	}
}

func TestInvalidCommands(t *testing.T) {
	d, _ := device.New("lab", "host", 0)
	for _, tc := range []struct{ input, want string }{
		{"show", "Incomplete command"},
		{"sh int", "Incomplete command"},
		{"show intr bri", "Unknown command"},
		{"show int brief extra", "Unknown command"},
		{"version", "Unknown command"},
		{"show versions", "Unknown command"},
	} {
		var b bytes.Buffer
		if exit, ok := Execute(&b, d, tc.input); exit || ok || !strings.Contains(b.String(), tc.want) {
			t.Fatalf("%q: %q", tc.input, b.String())
		}
	}
}

func TestAmbiguousPrefixAndExactMatch(t *testing.T) {
	candidates := []*command{{name: "show"}, {name: "shutdown"}, {name: "shell", aliases: []string{"sh"}}}
	if _, _, problem := resolve(candidates, []string{"s"}); problem != "Ambiguous" {
		t.Fatalf("ambiguous prefix was accepted: %q", problem)
	}
	for _, word := range []string{"show", "sh"} {
		if _, _, problem := resolve(candidates, []string{word}); problem != "" {
			t.Fatalf("exact keyword %q must take priority: %s", word, problem)
		}
	}
}

func TestHelp(t *testing.T) {
	d, _ := device.New("lab", "host", 0)
	var help bytes.Buffer
	Execute(&help, d, "help")
	var question bytes.Buffer
	Execute(&question, d, "?")
	if help.String() != question.String() {
		t.Fatal("? and help must list the same commands")
	}
	for _, tc := range []struct {
		input, want, absent string
		ok                  bool
	}{
		{"show ?", "show interfaces brief", "End this session", true},
		{"sh int ?", "show interfaces brief", "show version", true},
		{"show int b?", "show interfaces brief", "show version", true},
		{"sh ver ?", "<cr>", "show interfaces brief", true},
		{"bad ?", "Unknown command", "show version", false},
		{"show bad?", "Unknown command", "show interfaces brief", false},
	} {
		var b bytes.Buffer
		_, ok := Execute(&b, d, tc.input)
		if ok != tc.ok || !strings.Contains(b.String(), tc.want) || strings.Contains(b.String(), tc.absent) {
			t.Fatalf("%q: %q", tc.input, b.String())
		}
	}
}

func TestHelpPromptReturnsToFirstColumn(t *testing.T) {
	d, _ := device.New("lab", "host", 0)
	for _, input := range []string{"help\rexit\r", "?exit\r", "help\r\nexit\r\n"} {
		var b bytes.Buffer
		if err := Run(strings.NewReader(input), &b, d, true); err != nil {
			t.Fatal(err)
		}
		output := b.String()
		if !strings.Contains(output, "show version") || !strings.Contains(output, "End this session\r\nlab> ") {
			t.Fatalf("prompt did not return to the first column: %q", output)
		}
		assertCRLF(t, output)
	}
}

func TestInlineHelpPreservesInput(t *testing.T) {
	d, _ := device.New("lab", "host", 0)
	var b bytes.Buffer
	if err := Run(strings.NewReader("sh int ?bri\rexit\r"), &b, d, true); err != nil {
		t.Fatal(err)
	}
	output := b.String()
	if !strings.Contains(output, "lab> sh int bri\r\nInterface") || !strings.Contains(output, "eth2") || strings.Contains(output, "Unknown command") {
		t.Fatal(output)
	}
}

func TestVersionBanner(t *testing.T) {
	d, _ := device.New("lab", "host", 0)
	var b bytes.Buffer
	Execute(&b, d, "show version")
	// Verify the rendered artwork and metadata from the source-code constant.
	want := strings.TrimRight(strings.ReplaceAll(clynos.VersionBanner, "\r\n", "\n"), " \t\r\n")
	output := strings.ReplaceAll(b.String(), "\r\n", "\n")
	if !strings.HasPrefix(output, "\n"+want+"\n\nVersion: ") {
		t.Fatalf("version artwork differs from VersionBanner: %q", output)
	}
	for _, want := range []string{"Version: 0.1.0", "Hostname: lab", "Device: host", "Ports: 2", "Platform:"} {
		if !strings.Contains(output, want) {
			t.Fatalf("missing %q: %s", want, output)
		}
	}
	assertCRLF(t, b.String())
}

func assertCRLF(t *testing.T, output string) {
	t.Helper()
	for i, b := range []byte(output) {
		if b == '\n' && (i == 0 || output[i-1] != '\r') {
			t.Fatalf("bare LF would shift the terminal prompt: %q", output)
		}
	}
}
