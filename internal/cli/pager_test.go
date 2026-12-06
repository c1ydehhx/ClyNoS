package cli

import (
	"bufio"
	"bytes"
	"clynos/internal/device"
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestPagerNavigationAndCleanup(t *testing.T) {
	var lines strings.Builder
	for i := 1; i <= 12; i++ {
		fmt.Fprintf(&lines, "line %02d\r\n", i)
	}
	size := NewTerminalSize(80)
	size.SetRows(5)
	var b bytes.Buffer
	skipLF := false
	if err := writeOutput(bufio.NewReader(strings.NewReader(" \x1b[BbGgq")), &b, lines.String(), true, size, &skipLF); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"1-4/12", "5-8/12", "6-9/12", "2-5/12", "9-12/12 (END)", "\x1b[?25h\x1b[?1049l"} {
		if !strings.Contains(b.String(), want) {
			t.Fatalf("missing %q: %q", want, b.String())
		}
	}
	for _, input := range []string{"q", "\x03", "\x04", ""} {
		b.Reset()
		skipLF = false
		err := writeOutput(bufio.NewReader(strings.NewReader(input)), &b, lines.String(), true, size, &skipLF)
		if input == "" && err != io.EOF {
			t.Fatal(err)
		}
		if !strings.HasSuffix(b.String(), "\x1b[?25h\x1b[?1049l") {
			t.Fatal("terminal was not restored")
		}
	}
	b.Reset()
	skipLF = true
	if err := writeOutput(bufio.NewReader(strings.NewReader("\nq")), &b, lines.String(), true, size, &skipLF); err != nil {
		t.Fatal(err)
	}
	if strings.Count(b.String(), "--More--") != 1 {
		t.Fatal("CRLF advanced the pager unexpectedly")
	}
	b.Reset()
	if err := writeOutput(bufio.NewReader(strings.NewReader("")), &b, lines.String(), false, size, &skipLF); err != nil || b.String() != lines.String() {
		t.Fatal("non-PTY output was paged")
	}
}

func TestPagerWidthAndCLIInput(t *testing.T) {
	if got := outputRows("123456\r\n\r\nabc\r\n", 3); strings.Join(got, "|") != "123|456||abc" {
		t.Fatal(got)
	}
	d, _ := device.New("lab", "switch", 8)
	var b bytes.Buffer
	if err := Run(strings.NewReader("show run\r\nGqshow version\rquit\r"), &b, d, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "--More--") || !strings.Contains(b.String(), "(END)") || !strings.Contains(b.String(), "Version: 0.1.0") {
		t.Fatal(b.String())
	}
	b.Reset()
	Run(strings.NewReader("show run\nquit\n"), &b, d, false)
	if strings.Contains(b.String(), "--More--") || !strings.Contains(b.String(), "interface XGE08") {
		t.Fatal(b.String())
	}
}
