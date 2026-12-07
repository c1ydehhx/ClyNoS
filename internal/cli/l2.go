package cli

import (
	"fmt"
	"io"
	"text/tabwriter"

	pb "clynos/api/state/v1"
	"clynos/internal/device"
)

func writeDeviceMACs(w io.Writer, d *device.Device) {
	t := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprint(t, "Scope\tPhysical MAC address\r\n")
	fmt.Fprintf(t, "device\t%s\r\n", d.MACAddress())
	for _, p := range d.Interfaces() {
		fmt.Fprintf(t, "%s\t%s\r\n", p.Name, p.MACAddress)
	}
	t.Flush()
}
func writeCachedMACs(w io.Writer, devices []*pb.DeviceSnapshot) {
	if len(devices) == 0 {
		fmt.Fprint(w, "No synchronized devices.\r\n")
		return
	}
	t := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	fmt.Fprint(t, "Device ID\tScope\tPhysical MAC address\r\n")
	for _, d := range devices {
		mac := d.MacAddress
		if mac == "" {
			mac = "unknown"
		}
		fmt.Fprintf(t, "%s\tdevice\t%s\r\n", d.DeviceId, mac)
		for _, p := range d.Interfaces {
			mac := p.MacAddress
			if mac == "" {
				mac = "unknown"
			}
			fmt.Fprintf(t, "%s\t%s\t%s\r\n", d.DeviceId, p.InterfaceId, mac)
		}
	}
	t.Flush()
}
