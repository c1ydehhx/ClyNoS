package device

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const StartupFilename = "startup-config.cfg"
const maxStartupSize = 1024 * 1024

type startupStore struct {
	mu   sync.Mutex
	path string
}

// NewWithStartup loads saved configuration, or creates initial defaults when
// absent. Unreadable or invalid saved configuration stops startup explicitly.
func NewWithStartup(hostname, kind string, ports int, path string) (*Device, error) {
	return NewWithStartupIdentity(hostname, hostname, kind, ports, path)
}

func NewWithStartupIdentity(id, hostname, kind string, ports int, path string, profiles ...HardwareProfile) (*Device, error) {
	d, err := NewWithIdentity(id, hostname, kind, ports, profiles...)
	if err != nil {
		return nil, err
	}
	if path == "" {
		return nil, fmt.Errorf("startup config path must not be empty")
	}
	d.startup = &startupStore{path: path}
	text, err := d.StartupConfig()
	if errors.Is(err, os.ErrNotExist) {
		if err = d.saveStartup(false); err == nil {
			return d, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, fmt.Errorf("initialize startup config: %w", err)
		}
		// Another initializer won the create-only operation; use its complete file.
		text, err = d.StartupConfig()
	}
	if err != nil {
		return nil, fmt.Errorf("load startup config: %w", err)
	}
	if err := d.applyConfig(text); err != nil {
		return nil, fmt.Errorf("load startup config: %w", err)
	}
	return d, nil
}

func (d *Device) SaveStartup() error {
	return d.saveStartup(true)
}

func (d *Device) saveStartup(overwrite bool) error {
	if d.startup == nil {
		return fmt.Errorf("startup configuration storage is not configured")
	}
	s := d.startup
	s.mu.Lock()
	defer s.mu.Unlock()
	text := d.RunningConfig()
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".startup-config-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := io.WriteString(f, text); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if overwrite {
		return os.Rename(f.Name(), s.path)
	}
	// Linking a complete temporary file creates defaults atomically without
	// overwriting existing settings, including concurrent first-time startup.
	return os.Link(f.Name(), s.path)
}

func (d *Device) StartupConfig() (string, error) {
	if d.startup == nil {
		return "", fmt.Errorf("startup configuration storage is not configured")
	}
	s := d.startup
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := os.Open(s.path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("startup config must be a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxStartupSize+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxStartupSize {
		return "", fmt.Errorf("startup config exceeds %d bytes", maxStartupSize)
	}
	return string(data), nil
}

func (d *Device) StartupInfo() (os.FileInfo, error) {
	if d.startup == nil {
		return nil, fmt.Errorf("startup configuration storage is not configured")
	}
	d.startup.mu.Lock()
	defer d.startup.mu.Unlock()
	info, err := os.Stat(d.startup.path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("startup config must be a regular file")
	}
	return info, nil
}

// Parse into a separate device first, applying nothing until every line passes
// validation. Interface names and speeds remain hardware deployment settings.
func (d *Device) applyConfig(text string) error {
	d.mu.RLock()
	candidate := &Device{hostname: d.hostname, Kind: d.Kind, changes: make(chan struct{}, 1)}
	for _, p := range d.interfaces {
		candidate.interfaces = append(candidate.interfaces, Interface{Name: p.Name, Speed: p.Speed, SpeedKbps: p.SpeedKbps, MACAddress: p.MACAddress, Status: "down", Revision: 1})
	}
	d.mu.RUnlock()
	hasHostname := false
	selected := ""
	seen := make(map[string]bool)
	for index, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		var problem error
		indented := strings.HasPrefix(raw, " ") || strings.HasPrefix(raw, "\t")
		switch {
		case !indented && len(fields) == 2 && fields[0] == "hostname" && !hasHostname && selected == "":
			problem = candidate.SetHostname(fields[1])
			hasHostname = true
		case !indented && len(fields) == 2 && fields[0] == "interface" && hasHostname:
			var p Interface
			p, problem = candidate.Interface(fields[1])
			if problem == nil {
				if seen[p.Name] {
					problem = fmt.Errorf("duplicate interface %q", p.Name)
				} else {
					selected = p.Name
					seen[p.Name] = true
				}
			}
		case indented && selected != "":
			switch {
			case fields[0] == "description" && len(fields) >= 2:
				problem = candidate.SetDescription(selected, strings.TrimSpace(line[len("description"):]))
			case line == "shutdown":
				problem = candidate.SetShutdown(selected, true)
			case line == "no shutdown":
				problem = candidate.SetShutdown(selected, false)
			case line == "no description":
				problem = candidate.SetDescription(selected, "")
			default:
				problem = fmt.Errorf("unsupported interface command %q", line)
			}
		default:
			problem = fmt.Errorf("unexpected configuration line %q", line)
		}
		if problem != nil {
			return fmt.Errorf("line %d: %w", index+1, problem)
		}
	}
	if !hasHostname {
		return fmt.Errorf("configuration must contain a hostname")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range candidate.interfaces {
		candidate.interfaces[i].Revision = 1
	}
	d.hostname, d.interfaces = candidate.hostname, candidate.interfaces
	return nil
}
