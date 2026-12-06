package cli

import (
	"bufio"
	"fmt"
	"io"
	"strings"
	"sync/atomic"
)

const (
	maxLineLength = 4096
	maxHistory    = 100
)

// TerminalSize can be updated by the SSH request handler during a session.
type TerminalSize struct{ columns, rows atomic.Int64 }

func (s *TerminalSize) SetRows(rows int) {
	if rows > 0 {
		s.rows.Store(int64(rows))
	}
}

func (s *TerminalSize) Rows() int {
	if s != nil {
		if rows := s.rows.Load(); rows > 0 {
			return max(2, int(rows))
		}
	}
	return 24
}

func NewTerminalSize(columns int) *TerminalSize {
	s := &TerminalSize{}
	s.SetColumns(columns)
	return s
}

func (s *TerminalSize) SetColumns(columns int) {
	if columns > 0 {
		s.columns.Store(int64(columns))
	}
}

func (s *TerminalSize) Columns() int {
	if s != nil {
		if columns := s.columns.Load(); columns > 0 {
			return int(columns)
		}
	}
	return 80
}

type key int

const (
	keyIgnored key = 256 + iota
	keyUp
	keyDown
	keyLeft
	keyRight
	keyHome
	keyEnd
	keyDelete
	keyPageUp
	keyPageDown
)

// Consume complete CSI/SS3 sequences, including unsupported ones, so their
// printable bytes never become part of a command. Reads may span SSH packets.
func readKey(r *bufio.Reader) (key, error) {
	b, err := r.ReadByte()
	if err != nil || b != 27 {
		return key(b), err
	}
	b, err = r.ReadByte()
	if err != nil {
		return keyIgnored, err
	}
	if b != '[' && b != 'O' {
		return key(b), nil
	}
	var sequence []byte
	for {
		b, err = r.ReadByte()
		if err != nil {
			return keyIgnored, err
		}
		if len(sequence) < 32 {
			sequence = append(sequence, b)
		}
		if b >= 0x40 && b <= 0x7e {
			break
		}
	}
	switch string(sequence) {
	case "A":
		return keyUp, nil
	case "B":
		return keyDown, nil
	case "C":
		return keyRight, nil
	case "D":
		return keyLeft, nil
	case "H", "1~", "7~":
		return keyHome, nil
	case "F", "4~", "8~":
		return keyEnd, nil
	case "3~":
		return keyDelete, nil
	case "5~":
		return keyPageUp, nil
	case "6~":
		return keyPageDown, nil
	}
	return keyIgnored, nil
}

func readInputKey(r *bufio.Reader, skipLF *bool) (key, error) {
	for {
		k, err := readKey(r)
		if err != nil {
			return k, err
		}
		if *skipLF && k == '\n' {
			*skipLF = false
			continue
		}
		*skipLF = false
		return k, nil
	}
}

type history struct {
	entries     []string
	index       int
	draft       string
	draftCursor int
}

func (h *history) reset() { h.index, h.draft, h.draftCursor = len(h.entries), "", 0 }

func (h *history) add(line string) {
	if strings.TrimSpace(line) != "" && (len(h.entries) == 0 || h.entries[len(h.entries)-1] != line) {
		h.entries = append(h.entries, line)
		if len(h.entries) > maxHistory {
			h.entries = h.entries[1:]
		}
	}
	h.reset()
}

func (h *history) browse(e *lineEditor, direction int) {
	if direction < 0 {
		if h.index == 0 {
			return
		}
		if h.index == len(h.entries) {
			h.draft, h.draftCursor = string(e.text), e.cursor
		}
		h.index--
	} else {
		if h.index == len(h.entries) {
			return
		}
		h.index++
	}
	if h.index == len(h.entries) {
		e.replace(h.draft, h.draftCursor)
	} else {
		line := h.entries[h.index]
		e.replace(line, len(line))
	}
}

// The CLI accepts ASCII input. Track offsets in terminal cells, including the
// prompt, to keep editing correct when a long hostname wraps onto another row.
type lineEditor struct {
	w        io.Writer
	prompt   string
	terminal bool
	size     *TerminalSize
	text     []byte
	cursor   int
}

func (e *lineEditor) normalizeWrap(offset int) {
	// Resolve a terminal's deferred autowrap so cursor coordinates are unambiguous.
	if e.terminal && offset > 0 && offset%e.size.Columns() == 0 {
		fmt.Fprint(e.w, "\r\n")
	}
}

func (e *lineEditor) show() {
	fmt.Fprint(e.w, e.prompt)
	if e.terminal {
		fmt.Fprint(e.w, string(e.text))
		e.normalizeWrap(len(e.prompt) + len(e.text))
		e.movePhysical(len(e.prompt)+len(e.text), len(e.prompt)+e.cursor)
	}
}

func (e *lineEditor) movePhysical(from, to int) {
	if !e.terminal || from == to {
		return
	}
	width := e.size.Columns()
	fmt.Fprint(e.w, "\r")
	if rows := to/width - from/width; rows < 0 {
		fmt.Fprintf(e.w, "\x1b[%dA", -rows)
	} else if rows > 0 {
		fmt.Fprintf(e.w, "\x1b[%dB", rows)
	}
	if column := to % width; column > 0 {
		fmt.Fprintf(e.w, "\x1b[%dC", column)
	}
}

func (e *lineEditor) move(cursor int) {
	if cursor < 0 || cursor > len(e.text) {
		return
	}
	e.movePhysical(len(e.prompt)+e.cursor, len(e.prompt)+cursor)
	e.cursor = cursor
}

func (e *lineEditor) replace(text string, cursor int) {
	if e.terminal {
		e.movePhysical(len(e.prompt)+e.cursor, 0)
		fmt.Fprint(e.w, "\x1b[J")
	}
	e.text, e.cursor = []byte(text), cursor
	if e.terminal {
		e.show()
	}
}

func (e *lineEditor) insert(b byte) bool {
	if len(e.text) >= maxLineLength {
		return false
	}
	if e.cursor == len(e.text) {
		e.text = append(e.text, b)
		e.cursor++
		if e.terminal {
			fmt.Fprintf(e.w, "%c", b)
			e.normalizeWrap(len(e.prompt) + e.cursor)
		}
	} else {
		text := string(e.text[:e.cursor]) + string(b) + string(e.text[e.cursor:])
		e.replace(text, e.cursor+1)
	}
	return true
}

func (e *lineEditor) backspace() {
	if e.cursor > 0 {
		e.replace(string(e.text[:e.cursor-1])+string(e.text[e.cursor:]), e.cursor-1)
	}
}

func (e *lineEditor) delete() {
	if e.cursor < len(e.text) {
		e.replace(string(e.text[:e.cursor])+string(e.text[e.cursor+1:]), e.cursor)
	}
}

func (e *lineEditor) finish() {
	e.move(len(e.text))
	if !e.terminal || (len(e.prompt)+len(e.text))%e.size.Columns() != 0 {
		fmt.Fprint(e.w, "\r\n")
	}
}
