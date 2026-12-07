package cli

import (
	"bufio"
	"bytes"
	"clynos"
	"clynos/internal/device"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
	"text/tabwriter"
)

// Session keeps command mode local to a connection. Device configuration is shared.
type Session struct {
	device        *device.Device
	config        bool
	interfaceName string
}

func NewSession(d *device.Device) *Session { return &Session{device: d} }

// CommandSession lets device and controller CLIs share editing, history and paging.
type CommandSession interface {
	Prompt() string
	Execute(io.Writer, string) (bool, bool)
	Help(io.Writer, string) bool
	ResetMode()
}

func (s *Session) Help(w io.Writer, input string) bool { return writeHelp(w, s.commands(), input) }
func (s *Session) ResetMode()                          { s.config = false; s.interfaceName = "" }

func (s *Session) Prompt() string {
	if s.interfaceName != "" {
		return s.device.Hostname() + "(config-if)# "
	}
	if s.config {
		return s.device.Hostname() + "(config)# "
	}
	return s.device.Hostname() + "> "
}

func (s *Session) commands() []*command {
	if s.interfaceName != "" {
		return interfaceCommands
	}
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
	if (len(c.children) > 0 && c.action == "") || (c.argument != "" && len(args) == 0) {
		fmt.Fprint(w, "% Incomplete command.\r\n")
		return false, false
	}
	if len(args) > 1 && !c.multiple {
		fmt.Fprint(w, "% Too many arguments.\r\n")
		return false, false
	}
	switch c.action {
	case "exit":
		if s.interfaceName != "" {
			s.interfaceName = ""
			return false, true
		}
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
		s.interfaceName = ""
	case "interface":
		p, err := d.Interface(args[0])
		if err != nil {
			fmt.Fprintf(w, "%% %s\r\n", err)
			return false, false
		}
		s.interfaceName = p.Name
	case "description", "no-description":
		text := ""
		if c.action == "description" {
			trimmed := strings.TrimSpace(input)
			text = strings.TrimSpace(trimmed[len(fields[0]):])
		}
		if err := d.SetDescription(s.interfaceName, text); err != nil {
			fmt.Fprintf(w, "%% %s\r\n", err)
			return false, false
		}
	case "shutdown", "no-shutdown":
		if err := d.SetShutdown(s.interfaceName, c.action == "shutdown"); err != nil {
			fmt.Fprintf(w, "%% %s\r\n", err)
			return false, false
		}
	case "hostname":
		if err := d.SetHostname(args[0]); err != nil {
			fmt.Fprintf(w, "%% %s\r\n", err)
			return false, false
		}
	case "help":
		writeHelp(w, s.commands(), "")
	case "running":
		fmt.Fprint(w, strings.ReplaceAll(d.RunningConfig(), "\n", "\r\n"))
	case "running-interface", "this":
		name := s.interfaceName
		if c.action == "running-interface" {
			name = args[0]
		}
		text, err := d.InterfaceConfig(name)
		if err != nil {
			fmt.Fprintf(w, "%% %s\r\n", err)
			return false, false
		}
		fmt.Fprint(w, strings.ReplaceAll(text, "\n", "\r\n"))
	case "where":
		fmt.Fprintf(w, "Current interface: %s\r\n", s.interfaceName)
	case "save":
		if err := d.SaveStartup(); err != nil {
			fmt.Fprintf(w, "%% Unable to save startup config: %s\r\n", err)
			return false, false
		}
		fmt.Fprintf(w, "Copy complete: running-config -> %s\r\n", device.StartupFilename)
	case "dir":
		info, err := d.StartupInfo()
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprint(w, "Directory of flash:/\r\n\r\nNo files.\r\n")
			return false, true
		}
		if err != nil {
			fmt.Fprintf(w, "%% Unable to list configuration files: %s\r\n", err)
			return false, false
		}
		fmt.Fprintf(w, "Directory of flash:/\r\n\r\nSize (bytes)  Name\r\n%d  %s\r\n", info.Size(), device.StartupFilename)
	case "cat", "startup":
		if c.action == "cat" && args[0] != device.StartupFilename {
			fmt.Fprintf(w, "%% File not found: %s\r\n", args[0])
			return false, false
		}
		text, err := d.StartupConfig()
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(w, "%% File not found: %s\r\n", device.StartupFilename)
			return false, false
		}
		if err != nil {
			fmt.Fprintf(w, "%% Unable to read startup config: %s\r\n", err)
			return false, false
		}
		fmt.Fprint(w, strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n"))
	case "mac-address":
		writeDeviceMACs(w, d)
	case "interfaces":
		t := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
		fmt.Fprintln(t, "Interface\tStatus\tSpeed\tDescription\r")
		for _, p := range d.Interfaces() {
			description := p.Description
			if description == "" {
				description = "--"
			}
			fmt.Fprintf(t, "%s\t%s\t%s\t%s\r\n", p.Name, p.Status, p.Speed, description)
		}
		t.Flush()
	case "version":
		banner := versionBanner()
		fmt.Fprintf(w, "\r\n%s\r\n\r\nVersion: %s\r\nHostname: %s\r\nDevice: %s\r\nPorts: %d\r\nPlatform: %s/%s\r\n", banner, device.Version, d.Hostname(), d.Kind, len(d.Interfaces()), runtime.GOOS, runtime.GOARCH)
	}
	return false, true
}

func versionBanner() string {
	banner := strings.TrimRight(strings.ReplaceAll(clynos.VersionBanner, "\r\n", "\n"), " \t\r\n")
	return strings.ReplaceAll(banner, "\n", "\r\n")
}

// Run starts a CLI session using a default terminal width of 80 columns.
func Run(r io.Reader, w io.Writer, d *device.Device, terminal bool) error {
	return RunWithSize(r, w, d, terminal, NewTerminalSize(80))
}

// RunWithSize edits input using the SSH client's terminal dimensions.
func RunWithSize(r io.Reader, w io.Writer, d *device.Device, terminal bool, size *TerminalSize) error {
	return RunSession(r, w, NewSession(d), terminal, size)
}

func RunSession(r io.Reader, w io.Writer, session CommandSession, terminal bool, size *TerminalSize) error {
	br := bufio.NewReader(r)
	history := &history{}
	skipLF := false
	fmt.Fprint(w, "Welcome to ClyNoS. Type 'help' for commands.\r\n")
	for {
		editor := &lineEditor{w: w, prompt: session.Prompt(), terminal: terminal, size: size}
		editor.show()
	reading:
		for {
			k, err := readInputKey(br, &skipLF)
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			if k == '?' && terminal {
				prefix := string(editor.text[:editor.cursor])
				cursor := editor.cursor
				editor.move(len(editor.text))
				fmt.Fprint(w, "?\r\n")
				session.Help(w, prefix)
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
					session.ResetMode()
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
		var output bytes.Buffer
		exit, ok := session.Execute(&output, line)
		if err := writeOutput(br, w, output.String(), terminal && ok, size, &skipLF); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		if exit {
			return nil
		}
	}
}
