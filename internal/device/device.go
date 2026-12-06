package device

import (
	"fmt"
	"regexp"
	"sync"
)

const Version = "0.1.0"
const MaxHostnameLength = 128

type Interface struct{ Name, Status, Speed, Description string }
type Device struct {
	mu         sync.RWMutex
	hostname   string
	Kind       string
	Interfaces []Interface
}

var hostnamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

func validateHostname(hostname string) error {
	if len(hostname) > MaxHostnameLength || !hostnamePattern.MatchString(hostname) {
		return fmt.Errorf("invalid hostname %q: use 1-%d letters, digits, dots, underscores or hyphens, starting with a letter or digit", hostname, MaxHostnameLength)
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
	if err := validateHostname(hostname); err != nil {
		return nil, err
	}
	if kind != "host" && kind != "switch" {
		return nil, fmt.Errorf("device type must be host or switch")
	}
	if ports == 0 {
		if kind == "host" {
			ports = 2
		} else {
			ports = 8
		}
	}
	if ports < 1 || ports > 256 {
		return nil, fmt.Errorf("ports must be between 1 and 256")
	}
	d := &Device{hostname: hostname, Kind: kind}
	for i := 1; i <= ports; i++ {
		d.Interfaces = append(d.Interfaces, Interface{fmt.Sprintf("eth%d", i), "down", "1 Gbps", "--"})
	}
	return d, nil
}
