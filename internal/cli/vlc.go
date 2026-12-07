package cli

import (
	"fmt"
	"io"
	"runtime"
	"strings"
	"text/tabwriter"

	pb "clynos/api/state/v1"
	"clynos/internal/device"
	"clynos/internal/virtuallink"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/encoding/protojson"
)

type VLCState interface {
	Get(string) (*pb.DeviceSnapshot, error)
	List() *pb.DeviceList
}

type VLCSession struct{ state VLCState }

func NewVLCSession(state VLCState) *VLCSession            { return &VLCSession{state: state} }
func (s *VLCSession) Prompt() string                      { return "vlc> " }
func (s *VLCSession) ResetMode()                          {}
func (s *VLCSession) Help(w io.Writer, input string) bool { return writeHelp(w, vlcCommands, input) }

var vlcCommands = []*command{
	{name: "show", children: []*command{
		{name: "mac-address", description: "Show cached device and interface physical MAC addresses", action: "mac-address"},
		{name: "links", description: "Show virtual links and carrier state", action: "links"},
		{name: "devices", description: "List synchronized devices", action: "devices"},
		{name: "device", argument: "<device_id>", argumentHelp: "Stable device ID (see show devices)", description: "Show a device's cached state as JSON", action: "device"},
		{name: "interfaces", aliases: []string{"interface"}, children: []*command{
			{name: "brief", description: "Show cached interface admin states and revisions", action: "interfaces"},
		}},
		{name: "version", description: "Show ClyNoS VLC version", action: "version"},
	}},
	{name: "help", aliases: []string{"?"}, description: "Show available commands (also: ?)", action: "help"},
	{name: "exit", description: "End this session", action: "exit"},
	{name: "quit", description: "End this session", action: "exit"},
}

func (s *VLCSession) Execute(w io.Writer, input string) (bool, bool) {
	fields := strings.Fields(input)
	if len(fields) == 0 {
		return false, true
	}
	if strings.HasSuffix(strings.TrimSpace(input), "?") {
		return false, s.Help(w, strings.TrimSuffix(strings.TrimSpace(input), "?"))
	}
	c, args, problem := resolve(vlcCommands, fields)
	if problem != "" {
		writeCommandError(w, input, problem)
		return false, false
	}
	if (len(c.children) > 0 && c.action == "") || (c.argument != "" && len(args) == 0) {
		fmt.Fprint(w, "% Incomplete command.\r\n")
		return false, false
	}
	if len(args) > 1 {
		fmt.Fprint(w, "% Too many arguments.\r\n")
		return false, false
	}
	switch c.action {
	case "exit":
		return true, true
	case "help":
		s.Help(w, "")
	case "version":
		fmt.Fprintf(w, "\r\n%s\r\n\r\nVersion: %s\r\nRole: Virtual Link Controller\r\nPlatform: %s/%s\r\n", versionBanner(), device.Version, runtime.GOOS, runtime.GOARCH)
	case "device":
		snapshot, err := s.state.Get(args[0])
		if err != nil {
			fmt.Fprintf(w, "%% %s\r\n", status.Convert(err).Message())
			return false, false
		}
		data, err := (protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true, Indent: "  "}).Marshal(snapshot)
		if err != nil {
			fmt.Fprintf(w, "%% Unable to display device: %s\r\n", err)
			return false, false
		}
		fmt.Fprint(w, strings.ReplaceAll(string(data), "\n", "\r\n")+"\r\n")
	case "mac-address":
		writeCachedMACs(w, s.state.List().Devices)
	case "links":
		view, ok := s.state.(interface{ Links() []virtuallink.State })
		if !ok || len(view.Links()) == 0 {
			fmt.Fprint(w, "No virtual links configured.\r\n")
			return false, true
		}
		t := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
		fmt.Fprint(t, "Endpoint A\tEndpoint B\tStatus\tSpeed (kbps)\tReason\r\n")
		for _, link := range view.Links() {
			state := "down"
			if link.Up {
				state = "up"
			}
			fmt.Fprintf(t, "%s/%s\t%s/%s\t%s\t%d\t%s\r\n", link.A.DeviceID, link.A.InterfaceID, link.B.DeviceID, link.B.InterfaceID, state, link.SpeedKbps, link.Reason)
		}
		t.Flush()
	case "devices", "interfaces":
		devices := s.state.List().Devices
		if len(devices) == 0 {
			fmt.Fprint(w, "No synchronized devices.\r\n")
			return false, true
		}
		t := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
		if c.action == "devices" {
			fmt.Fprint(t, "Device ID\tHostname\tBoot ID\tInterfaces\r\n")
			for _, d := range devices {
				fmt.Fprintf(t, "%s\t%s\t%s\t%d\r\n", d.DeviceId, d.Hostname, d.BootId, len(d.Interfaces))
			}
		} else {
			fmt.Fprint(t, "Device ID\tInterface\tAdmin state\tSpeed (kbps)\tRevision\r\n")
			for _, d := range devices {
				for _, p := range d.Interfaces {
					fmt.Fprintf(t, "%s\t%s\t%s\t%d\t%d\r\n", d.DeviceId, p.InterfaceId, p.AdminState.String(), p.SpeedKbps, p.Revision)
				}
			}
		}
		t.Flush()
	}
	return false, true
}
