package device

import (
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"

	"clynos/internal/l2"
	"github.com/google/uuid"
)

const Version = "0.1.0"
const MaxHostnameLength = 128
const MaxDeviceIDLength = 128
const MaxDescriptionLength = 256

type Interface struct {
	Name, Status, Speed, Description string
	Shutdown                         bool
	Revision                         uint64
	SpeedKbps                        uint64
	MACAddress                       l2.Address
}
type Device struct {
	mu               sync.RWMutex
	hostname         string
	Kind             string
	interfaces       []Interface
	startup          *startupStore
	deviceID, bootID string
	changes          chan struct{}
	linkUp           map[string]bool
	linkDeadline     time.Time
	macAddress       l2.Address
}

// Interfaces returns a copy so callers cannot change shared configuration.
func (d *Device) Interfaces() []Interface {
	d.mu.RLock()
	defer d.mu.RUnlock()
	out := make([]Interface, 0, len(d.interfaces))
	now := time.Now()
	for _, p := range d.interfaces {
		out = append(out, d.interfaceView(p, now))
	}
	return out
}

func (d *Device) Interface(name string) (Interface, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	for _, p := range d.interfaces {
		if strings.EqualFold(p.Name, name) {
			return d.interfaceView(p, time.Now()), nil
		}
	}
	return Interface{}, fmt.Errorf("unknown interface %q", name)
}

func (d *Device) updateInterface(name string, update func(*Interface) bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	for i := range d.interfaces {
		if strings.EqualFold(d.interfaces[i].Name, name) {
			next := d.interfaces[i]
			if !update(&next) {
				return nil
			}
			if next.Revision == ^uint64(0) {
				return fmt.Errorf("interface revision exhausted")
			}
			if next.Shutdown != d.interfaces[i].Shutdown {
				delete(d.linkUp, next.Name)
			}
			next.Revision++
			d.interfaces[i] = next
			select {
			case d.changes <- struct{}{}:
			default:
			}
			return nil
		}
	}
	return fmt.Errorf("unknown interface %q", name)
}

func (d *Device) SetDescription(name, description string) error {
	if len(description) > MaxDescriptionLength {
		return fmt.Errorf("description must be at most %d characters", MaxDescriptionLength)
	}
	for _, c := range description {
		if c < 32 || c > 126 {
			return fmt.Errorf("description must contain printable ASCII characters")
		}
	}
	return d.updateInterface(name, func(p *Interface) bool {
		if p.Description == description {
			return false
		}
		p.Description = description
		return true
	})
}

func (d *Device) SetShutdown(name string, shutdown bool) error {
	return d.updateInterface(name, func(p *Interface) bool {
		if p.Shutdown == shutdown {
			return false
		}
		p.Shutdown = shutdown
		p.Status = "down"
		if shutdown {
			p.Status = "administratively down"
		}
		return true
	})
}

// RunningConfig renders one consistent snapshot in hardware profile order.
func (d *Device) RunningConfig() string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	var b strings.Builder
	fmt.Fprintf(&b, "hostname %s\n", d.hostname)
	for _, p := range d.interfaces {
		b.WriteString("\n")
		writeInterfaceConfig(&b, p)
	}
	return b.String()
}

// InterfaceConfig renders a single interface from a consistent snapshot.
func (d *Device) InterfaceConfig(name string) (string, error) {
	p, err := d.Interface(name)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	writeInterfaceConfig(&b, p)
	return b.String(), nil
}

func writeInterfaceConfig(w io.Writer, p Interface) {
	fmt.Fprintf(w, "interface %s\n", p.Name)
	if p.Description != "" {
		fmt.Fprintf(w, "  description %s\n", p.Description)
	}
	if p.Shutdown {
		fmt.Fprint(w, "  shutdown\n")
	} else {
		fmt.Fprint(w, "  no shutdown\n")
	}
}

var identifierPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

func validateHostname(hostname string) error {
	return validateIdentifier("hostname", hostname, MaxHostnameLength)
}

func validateDeviceID(id string) error {
	return validateIdentifier("device_id", id, MaxDeviceIDLength)
}

// Share the current character rules while keeping each field's validation and
// length limit independent.
func validateIdentifier(field, value string, maxLength int) error {
	if len(value) > maxLength || !identifierPattern.MatchString(value) {
		return fmt.Errorf("invalid %s %q: use 1-%d letters, digits, dots, underscores or hyphens, starting with a letter or digit", field, value, maxLength)
	}
	return nil
}

func (d *Device) Hostname() string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.hostname
}

// SetHostname changes the running configuration shared by all CLI sessions.
func (d *Device) SetHostname(hostname string) error {
	if err := validateHostname(hostname); err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.hostname = hostname
	return nil
}

func New(hostname, kind string, ports int) (*Device, error) {
	return NewWithIdentity(hostname, hostname, kind, ports)
}

func NewWithIdentity(id, hostname, kind string, ports int, profiles ...HardwareProfile) (*Device, error) {
	if err := validateDeviceID(id); err != nil {
		return nil, err
	}
	if err := validateHostname(hostname); err != nil {
		return nil, err
	}
	if kind != "host" && kind != "switch" {
		return nil, fmt.Errorf("device type must be host or switch")
	}
	if len(profiles) > 1 {
		return nil, fmt.Errorf("only one hardware profile may be specified")
	}
	var interfaces []Interface
	if len(profiles) == 1 {
		if kind != "switch" {
			return nil, fmt.Errorf("hardware profiles are supported for switches")
		}
		if ports != 0 {
			return nil, fmt.Errorf("ports and hardware profile cannot be specified together")
		}
		var err error
		interfaces, err = profiles[0].interfaces()
		if err != nil {
			return nil, err
		}
	} else {
		if ports == 0 {
			if kind == "host" {
				ports = 2
			} else {
				ports = 8
			}
		}
		if ports < 1 || ports > MaxInterfaces {
			return nil, fmt.Errorf("ports must be between 1 and %d", MaxInterfaces)
		}
		if kind == "switch" {
			interfaces, _ = (HardwareProfile{PortGroups: []PortGroup{{SpeedGbps: 10, Count: ports}}}).interfaces()
		} else {
			for i := 1; i <= ports; i++ {
				interfaces = append(interfaces, Interface{Name: fmt.Sprintf("eth%d", i), Status: "down", Speed: "1 Gbps", SpeedKbps: 1_000_000, Revision: 1})
			}
		}
	}
	boot, err := uuid.NewRandom()
	if err != nil {
		return nil, err
	}
	d := &Device{hostname: hostname, Kind: kind, deviceID: id, bootID: boot.String(), changes: make(chan struct{}, 1), interfaces: interfaces}
	d.initializeL2()
	return d, nil
}
