package main

import (
	linkpb "clynos/api/link/v1"
	pb "clynos/api/state/v1"
	"clynos/internal/device"
	"clynos/internal/sshserver"
	"clynos/internal/telemetry"
	"context"
	"flag"
	"fmt"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	hostname := flag.String("hostname", "clynos", "CLI hostname")
	kind := flag.String("type", "switch", "host or switch")
	ports := flag.Int("ports", 0, "port count (default: host 2, switch 8)")
	listen := flag.String("listen", ":2222", "SSH listen address")
	user := flag.String("user", "admin", "SSH username")
	key := flag.String("host-key", "data/ssh_host_ed25519_key", "persistent SSH host key path")
	startup := flag.String("startup-config", "data/startup-config.cfg", "startup configuration path")
	id := flag.String("device-id", "", "stable device ID (default: initial -hostname)")
	grpcListen := flag.String("grpc-listen", ":50051", "device state gRPC address")
	vlcAddress := flag.String("vlc-address", "", "VLC event gRPC address (empty disables events)")
	retry := flag.Duration("event-retry", time.Second, "retry pending interface events")
	timeout := flag.Duration("rpc-timeout", 2*time.Second, "event RPC timeout")
	hardware := flag.String("hardware-profile", os.Getenv("CLYNOS_HARDWARE_PROFILE"), "hardware profile JSON (switch port groups; also CLYNOS_HARDWARE_PROFILE)")
	flag.Parse()
	if *retry <= 0 || *timeout <= 0 {
		return fmt.Errorf("event retry and RPC timeout must be positive")
	}
	if *id == "" {
		*id = *hostname
	}
	var profiles []device.HardwareProfile
	if *hardware != "" {
		profile, err := device.ParseHardwareProfile(*hardware)
		if err != nil {
			return err
		}
		profiles = append(profiles, profile)
	}
	d, err := device.NewWithStartupIdentity(*id, *hostname, *kind, *ports, *startup, profiles...)
	if err != nil {
		return err
	}
	signer, err := sshserver.HostKey(*key)
	if err != nil {
		return err
	}
	config, err := sshserver.Config(*user, sshPassword(), signer)
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	l, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	defer l.Close()
	stateListener, err := net.Listen("tcp", *grpcListen)
	if err != nil {
		return err
	}
	defer stateListener.Close()
	server := grpc.NewServer()
	pb.RegisterDeviceStateServiceServer(server, &telemetry.DeviceServer{Device: d})
	linkpb.RegisterDeviceLinkServiceServer(server, &telemetry.LinkServer{Device: d})
	reflection.Register(server)
	results := make(chan error, 3)
	workers := 2
	go func() { results <- sshserver.Serve(ctx, l, config, d) }()
	go func() { results <- telemetry.Serve(ctx, stateListener, server) }()
	if *vlcAddress != "" {
		workers++
		go func() { results <- telemetry.Publish(ctx, d, *vlcAddress, *retry, *timeout) }()
	}
	log.Printf("ClyNoS %s: %s (%s, %d ports), SSH %s", device.Version, d.Hostname(), d.Kind, len(d.Interfaces()), l.Addr())
	log.Printf("Device %s, boot %s, state gRPC %s", d.State().DeviceID, d.State().BootID, stateListener.Addr())
	first := <-results
	cancel()
	for i := 1; i < workers; i++ {
		if err := <-results; first == nil {
			first = err
		}
	}
	return first
}

func sshPassword() string {
	return sshserver.Password()
}
