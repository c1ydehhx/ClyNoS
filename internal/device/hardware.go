package device

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

const MaxInterfaces = 256

type PortGroup struct {
	SpeedGbps int `json:"speed_gbps"`
	Count     int `json:"count"`
}

type HardwareProfile struct {
	PortGroups []PortGroup `json:"port_groups"`
}

var speedPrefixes = map[int]string{1: "GE", 10: "XGE", 40: "FGE", 100: "HGE", 400: "FHGE", 800: "EHGE"}

func ParseHardwareProfile(text string) (HardwareProfile, error) {
	var profile HardwareProfile
	if len(text) > 64*1024 {
		return profile, fmt.Errorf("hardware profile exceeds 64 KiB")
	}
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&profile); err != nil {
		return profile, fmt.Errorf("invalid hardware profile: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return profile, fmt.Errorf("unexpected trailing hardware profile data")
	}
	if err := profile.Validate(); err != nil {
		return profile, err
	}
	return profile, nil
}

func (p HardwareProfile) Validate() error {
	if len(p.PortGroups) == 0 {
		return fmt.Errorf("hardware profile requires at least one port group")
	}
	total := 0
	for i, group := range p.PortGroups {
		if _, ok := speedPrefixes[group.SpeedGbps]; !ok {
			return fmt.Errorf("port group %d: unsupported speed %d Gbps (supported: 1, 10, 40, 100, 400, 800)", i+1, group.SpeedGbps)
		}
		if group.Count < 1 || group.Count > MaxInterfaces-total {
			return fmt.Errorf("port group %d: positive count required and total interfaces must not exceed %d", i+1, MaxInterfaces)
		}
		total += group.Count
	}
	return nil
}

func (p HardwareProfile) interfaces() ([]Interface, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	var interfaces []Interface
	counters := make(map[int]int)
	for _, group := range p.PortGroups {
		for range group.Count {
			counters[group.SpeedGbps]++
			interfaces = append(interfaces, Interface{
				Name:      fmt.Sprintf("%s%02d", speedPrefixes[group.SpeedGbps], counters[group.SpeedGbps]),
				SpeedKbps: uint64(group.SpeedGbps) * 1_000_000,
				Speed:     fmt.Sprintf("%d Gbps", group.SpeedGbps), Status: "down", Revision: 1,
			})
		}
	}
	return interfaces, nil
}
