package vlc

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"strconv"
	"sync"
	"time"

	linkpb "clynos/api/link/v1"
	pb "clynos/api/state/v1"
	"clynos/internal/virtuallink"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type Target struct {
	DeviceID string `json:"device_id"`
	Address  string `json:"address"`
}

func LoadTargets(path string) ([]Target, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1024*1024 {
		return nil, fmt.Errorf("device registry must be a regular file of at most 1 MiB")
	}
	var config struct {
		Devices []Target `json:"devices"`
	}
	dec := json.NewDecoder(io.LimitReader(f, 1024*1024))
	dec.DisallowUnknownFields()
	if err = dec.Decode(&config); err != nil {
		return nil, err
	}
	var extra any
	if err = dec.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("unexpected trailing registry data")
	}
	if err = validateTargets(config.Devices); err != nil {
		return nil, err
	}
	return config.Devices, nil
}
func validateTargets(targets []Target) error {
	if len(targets) == 0 {
		return fmt.Errorf("at least one device is required")
	}
	seen := make(map[string]bool)
	for _, t := range targets {
		host, port, e := net.SplitHostPort(t.Address)
		number, nerr := strconv.Atoi(port)
		if !token.MatchString(t.DeviceID) || seen[t.DeviceID] || e != nil || host == "" || nerr != nil || number < 1 || number > 65535 {
			return fmt.Errorf("invalid or duplicate device target %q", t.DeviceID)
		}
		seen[t.DeviceID] = true
	}
	return nil
}

type Controller struct {
	pb.UnimplementedVLCServiceServer
	linkpb.UnimplementedVirtualLinkServiceServer
	topology          *virtuallink.Topology
	linkChanges       chan struct{}
	Store             *Store
	targets           []Target
	conns             []*grpc.ClientConn
	clients           []pb.DeviceStateServiceClient
	interval, timeout time.Duration
}

func New(targets []Target, interval, timeout time.Duration, topologies ...*virtuallink.Topology) (*Controller, error) {
	if err := validateTargets(targets); err != nil {
		return nil, err
	}
	if interval <= 0 || timeout <= 0 {
		return nil, fmt.Errorf("poll interval and RPC timeout must be positive")
	}
	if len(topologies) > 1 {
		return nil, fmt.Errorf("only one topology may be specified")
	}
	var ids []string
	for _, t := range targets {
		ids = append(ids, t.DeviceID)
	}
	var links []virtuallink.Link
	if len(topologies) == 1 {
		if topologies[0] == nil {
			return nil, fmt.Errorf("nil topology")
		}
		links = topologies[0].Links()
	}
	topology, err := virtuallink.New(links, ids)
	if err != nil {
		return nil, err
	}
	c := &Controller{topology: topology, linkChanges: make(chan struct{}, 1), Store: newStore(targets), targets: append([]Target(nil), targets...), interval: interval, timeout: timeout}
	for _, t := range targets {
		conn, err := grpc.NewClient(t.Address, grpc.WithTransportCredentials(insecure.NewCredentials()))
		if err != nil {
			c.Close()
			return nil, err
		}
		c.conns = append(c.conns, conn)
		c.clients = append(c.clients, pb.NewDeviceStateServiceClient(conn))
	}
	return c, nil
}
func (c *Controller) Close() {
	for _, conn := range c.conns {
		conn.Close()
	}
}
func (c *Controller) Run(ctx context.Context) {
	var wg sync.WaitGroup
	if len(c.topology.Links()) > 0 {
		wg.Go(func() { c.runLinks(ctx) })
	}
	for i, t := range c.targets {
		wg.Go(func() {
			ticker := time.NewTicker(c.interval)
			defer ticker.Stop()
			for {
				call, cancel := context.WithTimeout(ctx, c.timeout)
				snapshot, err := c.clients[i].GetInterfaces(call, &pb.Empty{})
				cancel()
				if err == nil {
					err = c.Store.ApplySnapshot(t.DeviceID, snapshot)
				}
				if err != nil {
					c.Store.MarkUnavailable(t.DeviceID)
				}
				c.requestLinks()
				if err != nil && ctx.Err() == nil {
					log.Printf("VLC poll %s failed: %v", t.DeviceID, err)
				}
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
				}
			}
		})
	}
	wg.Wait()
}
func (c *Controller) ReportInterfaceEvent(_ context.Context, event *pb.InterfaceEvent) (*pb.EventAck, error) {
	applied, err := c.Store.ApplyEvent(event)
	if err != nil {
		return nil, err
	}
	if applied {
		c.requestLinks()
	}
	return &pb.EventAck{Applied: applied}, nil
}
func (c *Controller) GetDevice(_ context.Context, r *pb.DeviceRequest) (*pb.DeviceSnapshot, error) {
	return c.Store.Get(r.GetDeviceId())
}
func (c *Controller) ListDevices(context.Context, *pb.Empty) (*pb.DeviceList, error) {
	return c.Store.List(), nil
}
