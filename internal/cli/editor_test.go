package cli

import (
	"bufio"
	"bytes"
	"clynos/internal/device"
	"io"
	"strings"
	"testing"
)

func TestArrowEditingAndHistory(t *testing.T) {
	for _, tc := range []struct {
		name, input                   string
		versions, interfaces, unknown int
	}{
		{"insert in middle", "show versin\x1b[Do\x1b[C\rquit\r", 1, 0, 0},
		{"backspace in middle", "show versioxn\x1b[D\x7f\rquit\r", 1, 0, 0},
		{"delete in middle", "show versioxn\x1b[D\x1b[D\x1b[3~\rquit\r", 1, 0, 0},
		{"SS3 arrows", "show versin\x1bODo\x1bOC\rquit\r", 1, 0, 0},
		{"home and end", "how version\x1b[Hs\x1b[F\rquit\r", 1, 0, 0},
		{"cursor boundaries", "\x1b[Dshow version\x1b[C\rquit\r", 1, 0, 0},
		{"previous command", "show version\r\x1b[A\rquit\r", 2, 0, 0},
		{"oldest history clamps", "show version\r\x1b[A\x1b[A\x1b[A\rquit\r", 2, 0, 0},
		{"empty history", "\x1b[A\x1b[Bshow version\rquit\r", 1, 0, 0},
		{"restore draft and cursor", "show version\rshow versin\x1b[D\x1b[A\x1b[Bo\x1b[C\rquit\r", 2, 0, 0},
		{"browse both directions", "show version\rshow int brief\rshow int bri\x1b[A\x1b[A\x1b[B\x1b[B\rquit\r", 1, 2, 0},
		{"history copy is editable", "show versin\r\x1b[A\x1b[Do\x1b[C\r\x1b[A\x1b[A\x1b[Do\x1b[C\rquit\r", 2, 0, 1},
		{"unknown escape is ignored", "show\x1b[99~ version\rquit\r", 1, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, _ := device.New("lab", "host", 0)
			var b bytes.Buffer
			if err := Run(strings.NewReader(tc.input), &b, d, true); err != nil {
				t.Fatal(err)
			}
			out := b.String()
			if strings.Count(out, "Version: 0.1.0") != tc.versions || strings.Count(out, "Description\r\n") != tc.interfaces || strings.Count(out, "% Unknown command") != tc.unknown {
				t.Fatalf("unexpected executed commands: %q", out)
			}
		})
	}
}

func TestQuestionAtCursorPreservesSuffix(t *testing.T) {
	d, _ := device.New("lab", "host", 0)
	var b bytes.Buffer
	input := "show version\x1b[D\x1b[D?\x1b[C\x1b[C\rquit\r"
	if err := Run(strings.NewReader(input), &b, d, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "Show ClyNoS version") || strings.Count(b.String(), "Version: 0.1.0") != 1 || strings.Contains(b.String(), "Unknown command") {
		t.Fatal("help changed the command being edited: " + b.String())
	}
}

func TestHistoryIsSessionLocalAndBounded(t *testing.T) {
	d, _ := device.New("lab", "host", 0)
	Run(strings.NewReader("show version\rquit\r"), io.Discard, d, true)
	var b bytes.Buffer
	Run(strings.NewReader("\x1b[A\rquit\r"), &b, d, true)
	if strings.Contains(b.String(), "Version:") {
		t.Fatal("history leaked between sessions")
	}
	h := &history{}
	for i := 0; i < maxHistory+10; i++ {
		h.add(strings.Repeat("a", i+1))
	}
	if len(h.entries) != maxHistory || len(h.entries[0]) != 11 {
		t.Fatal("history did not discard its oldest entries")
	}
}

type byteReader struct{ io.Reader }

func (r byteReader) Read(b []byte) (int, error) { return r.Reader.Read(b[:1]) }

func TestFragmentedEscapeSequences(t *testing.T) {
	r := bufio.NewReader(byteReader{strings.NewReader("\x1b[A\x1bOB\x1b[C\x1bOD\x1b[99~x")})
	for _, want := range []key{keyUp, keyDown, keyRight, keyLeft, keyIgnored, 'x'} {
		if got, err := readKey(r); err != nil || got != want {
			t.Fatalf("key=%v want=%v err=%v", got, want, err)
		}
	}
}
