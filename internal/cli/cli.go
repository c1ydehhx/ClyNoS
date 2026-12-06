package cli

import (
	"bufio"
	"clynos"
	"clynos/internal/device"
	"fmt"
	"io"
	"runtime"
	"strings"
	"text/tabwriter"
)

// Session keeps command mode local to a connection. Device configuration is shared.
type Session struct {
	device *device.Device
	config bool
}

func NewSession(d *device.Device) *Session { return &Session{device: d} }

func (s *Session) Prompt() string {
	if s.config {
		return s.device.Hostname() + "(config)# "
	}
	return s.device.Hostname() + "> "
}

func (s *Session) commands() []*command {
	if s.config {
		return configCommands
	}
	return commands
}

// Execute runs one SSH exec command in a fresh operational session.
func Execute(w io.Writer, d *device.Device, input string) (exit bool, ok bool) {
	return NewSession(d).Execute(w, input)
}

func (s *Session) Execute(w io.Writer, input string) (exit bool, ok bool) {
	d := s.device
	fields := strings.Fields(input)
	if len(fields) == 0 {
		return false, true
	}
	if strings.HasSuffix(strings.TrimSpace(input), "?") {
		return false, writeHelp(w, s.commands(), strings.TrimSuffix(strings.TrimSpace(input), "?"))
	}
	c, args, problem := resolve(s.commands(), fields)
	if problem != "" {
		writeCommandError(w, input, problem)
		return false, false
	}
	if len(c.children) > 0 || (c.argument != "" && len(args) == 0) {
		fmt.Fprint(w, "% Incomplete command.\r\n")
		return false, false
	}
	if len(args) > 1 {
		fmt.Fprint(w, "% Too many arguments.\r\n")
		return false, false
	}
	switch c.action {
	case "exit":
		if s.config {
			s.config = false
			return false, true
		}
		return true, true
	case "quit":
		return true, true
	case "configure":
		s.config = true
		fmt.Fprint(w, "Enter configuration commands. Use 'end' or 'exit' to return.\r\n")
	case "end":
		s.config = false
	case "hostname":
		if err := d.SetHostname(args[0]); err != nil {
			fmt.Fprintf(w, "%% %s\r\n", err)
			return false, false
		}
	case "help":
		writeHelp(w, s.commands(), "")
	case "interfaces":
		t := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
		fmt.Fprintln(t, "Interface\tStatus\tSpeed\tDescription\r")
		for _, p := range d.Interfaces {
			fmt.Fprintf(t, "%s\t%s\t%s\t%s\r\n", p.Name, p.Status, p.Speed, p.Description)
		}
		t.Flush()
	case "version":
		banner := strings.TrimRight(strings.ReplaceAll(clynos.VersionBanner, "\r\n", "\n"), " \t\r\n")
		banner = strings.ReplaceAll(banner, "\n", "\r\n")
		fmt.Fprintf(w, "\r\n%s\r\n\r\nVersion: %s\r\nHostname: %s\r\nDevice: %s\r\nPorts: %d\r\nPlatform: %s/%s\r\n", banner, device.Version, d.Hostname(), d.Kind, len(d.Interfaces), runtime.GOOS, runtime.GOARCH)
	}
	return false, true
}

// Run starts a CLI session using a default terminal width of 80 columns.
func Run(r io.Reader, w io.Writer, d *device.Device, terminal bool) error {
	return RunWithSize(r, w, d, terminal, NewTerminalSize(80))
}

// RunWithSize edits input using the SSH client's terminal dimensions.
func RunWithSize(r io.Reader, w io.Writer, d *device.Device, terminal bool, size *TerminalSize) error {
	br := bufio.NewReader(r)
	session := NewSession(d)
	history := &history{}
	skipLF := false
	fmt.Fprint(w, "Welcome to ClyNoS. Type 'help' for commands.\r\n")
	for {
		editor := &lineEditor{w: w, prompt: session.Prompt(), terminal: terminal, size: size}
		editor.show()
	reading:
		for {
			k, err := readKey(br)
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			if skipLF && k == '\n' {
				skipLF = false
				continue
			}
			skipLF = false
			if k == '?' && terminal {
				prefix := string(editor.text[:editor.cursor])
				cursor := editor.cursor
				editor.move(len(editor.text))
				fmt.Fprint(w, "?\r\n")
				writeHelp(w, session.commands(), prefix)
				editor.prompt = session.Prompt()
				editor.cursor = cursor
				editor.show()
				continue
			}
			switch k {
			case '\r', '\n':
				skipLF = k == '\r'
				editor.finish()
				break reading
			case 4:
				return nil
			case 3, 26:
				editor.move(len(editor.text))
				if k == 26 {
					session.config = false
					fmt.Fprint(w, "^Z\r\n")
				} else {
					fmt.Fprint(w, "^C\r\n")
				}
				editor.text = nil
				editor.cursor = 0
				editor.prompt = session.Prompt()
				history.reset()
				editor.show()
			case keyUp:
				history.browse(editor, -1)
			case keyDown:
				history.browse(editor, 1)
			case keyLeft:
				editor.move(editor.cursor - 1)
			case keyRight:
				editor.move(editor.cursor + 1)
			case keyHome:
				editor.move(0)
			case keyEnd:
				editor.move(len(editor.text))
			case 8, 127:
				editor.backspace()
			case keyDelete:
				editor.delete()
			default:
				if k >= 32 && k < 127 {
					if !editor.insert(byte(k)) {
						fmt.Fprint(w, "\r\n% Command too long\r\n")
						return nil
					}
				}
			}
		}
		line := string(editor.text)
		history.add(line)
		exit, _ := session.Execute(w, line)
		if exit {
			return nil
		}
	}
}
