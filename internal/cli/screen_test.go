package cli

import (
	"bytes"
	"clynos/internal/device"
	"strconv"
	"strings"
	"testing"
)

// A small VT screen interprets the output independently of editor state. In
// particular, real terminals defer wrapping until the next printable character.
type testScreen struct {
	width, row, column int
	wrap               bool
	rows               [][]byte
}

func (s *testScreen) ensure() {
	for len(s.rows) <= s.row {
		s.rows = append(s.rows, bytes.Repeat([]byte{' '}, s.width))
	}
}

func (s *testScreen) render(output string) {
	for i := 0; i < len(output); i++ {
		b := output[i]
		switch b {
		case '\r':
			s.column, s.wrap = 0, false
		case '\n':
			s.row++
			s.wrap = false
		case 27:
			i += 2 // Skip ESC and '['.
			start := i
			for i < len(output) && output[i] >= '0' && output[i] <= '9' {
				i++
			}
			if i == len(output) {
				panic("incomplete CSI")
			}
			n, _ := strconv.Atoi(output[start:i])
			if n == 0 {
				n = 1
			}
			s.wrap = false
			switch output[i] {
			case 'A':
				s.row = max(0, s.row-n)
			case 'B':
				s.row += n
			case 'C':
				s.column = min(s.width-1, s.column+n)
			case 'D':
				s.column = max(0, s.column-n)
			case 'J':
				s.ensure()
				for row := s.row; row < len(s.rows); row++ {
					start := 0
					if row == s.row {
						start = s.column
					}
					for column := start; column < s.width; column++ {
						s.rows[row][column] = ' '
					}
				}
			default:
				panic("unexpected CSI")
			}
		default:
			if s.wrap {
				s.row++
				s.column = 0
				s.wrap = false
			}
			s.ensure()
			s.rows[s.row][s.column] = b
			if s.column == s.width-1 {
				s.wrap = true
			} else {
				s.column++
			}
		}
		s.ensure()
	}
}

func TestVisibleCursorAndWrappedInput(t *testing.T) {
	for _, tc := range []struct {
		name        string
		width       int
		input, want string
		cursor      int
	}{
		{"lab", 80, "show versin\x1b[Do\x1b[C", "show version", 12},
		{"lab", 80, "abcdef\x1b[D\x1b[D\x7f", "abcef", 3},
		{"lab", 10, "123456789012345\x1b[D\x1b[DZ", "1234567890123Z45", 14},
		{strings.Repeat("H", 128), 20, "show versin\x1b[Do", "show version", 11},
		{strings.Repeat("H", 128), 20, "abcdefghij\x1b[H\x1b[C\x7f", "bcdefghij", 0},
		{"lab", 10, "12345", "12345", 5}, // Prompt + input exactly fills a row.
	} {
		d, _ := device.New(tc.name, "host", 0)
		var b bytes.Buffer
		if err := RunWithSize(strings.NewReader(tc.input), &b, d, true, NewTerminalSize(tc.width)); err != nil {
			t.Fatal(err)
		}
		screen := &testScreen{width: tc.width}
		screen.render(b.String())
		flat := string(bytes.Join(screen.rows, nil))
		prompt := tc.name + "> "
		if !strings.HasSuffix(strings.TrimRight(flat, " "), prompt+tc.want) {
			t.Fatalf("width %d: visible line differs: %q", tc.width, flat)
		}
		start := strings.LastIndex(flat, prompt)
		if got, want := screen.row*tc.width+screen.column, start+len(prompt)+tc.cursor; got != want {
			t.Fatalf("width %d: cursor cell=%d want=%d, screen=%q", tc.width, got, want, flat)
		}
	}
}
