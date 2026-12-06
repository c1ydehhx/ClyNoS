package cli

import (
	"bufio"
	"fmt"
	"io"
	"strings"
)

func outputRows(output string, width int) []string {
	var rows []string
	for _, line := range strings.Split(strings.TrimSuffix(strings.ReplaceAll(output, "\r\n", "\n"), "\n"), "\n") {
		runes := []rune(line)
		for len(runes) > width {
			rows = append(rows, string(runes[:width]))
			runes = runes[width:]
		}
		rows = append(rows, string(runes))
	}
	return rows
}

// Only an interactive PTY can page; SSH exec and piped sessions always get the
// complete plain-text output. The alternate screen restores the previous view.
func writeOutput(r *bufio.Reader, w io.Writer, output string, terminal bool, size *TerminalSize, skipLF *bool) error {
	if output == "" {
		return nil
	}
	if !terminal || len(outputRows(output, size.Columns())) <= size.Rows()-1 {
		_, err := io.WriteString(w, output)
		return err
	}
	if _, err := io.WriteString(w, "\x1b[?1049h\x1b[?25l"); err != nil {
		return err
	}
	defer io.WriteString(w, "\x1b[?25h\x1b[?1049l")
	start := 0
	for {
		width, height := size.Columns(), size.Rows()-1
		rows := outputRows(output, width)
		last := max(0, len(rows)-height)
		start = min(start, last)
		end := min(len(rows), start+height)
		var screen strings.Builder
		screen.WriteString("\x1b[H\x1b[2J")
		for _, row := range rows[start:end] {
			screen.WriteString(row)
			screen.WriteString("\r\n")
		}
		status := fmt.Sprintf("--More-- %d-%d/%d", start+1, end, len(rows))
		if end == len(rows) {
			status += " (END)"
		}
		status += " [q quit, Space next, b back, arrows scroll, g/G first/last]"
		label := []rune(status)
		if len(label) > width {
			label = label[:width]
		}
		screen.WriteString(string(label))
		if _, err := io.WriteString(w, screen.String()); err != nil {
			return err
		}
		k, err := readInputKey(r, skipLF)
		if err != nil {
			return err
		}
		switch k {
		case 'q', 'Q', 3, 4, 26:
			return nil
		case ' ', 'f', keyPageDown:
			if start == last {
				return nil
			}
			start = min(last, start+height)
		case 'b', keyPageUp:
			start = max(0, start-height)
		case '\r', '\n', 'j', keyDown:
			*skipLF = k == '\r'
			start = min(last, start+1)
		case 'k', keyUp:
			start = max(0, start-1)
		case 'g', keyHome:
			start = 0
		case 'G', keyEnd:
			start = last
		}
	}
}
