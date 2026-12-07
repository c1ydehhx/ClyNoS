package main

import (
	"context"
	"flag"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
	"time"

	linkpb "clynos/api/link/v1"
	pb "clynos/api/state/v1"
	"clynos/internal/cli"
	"clynos/internal/sshserver"
	"clynos/internal/telemetry"
	"clynos/internal/virtuallink"
	"clynos/internal/vlc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/reflection"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}
func run() error {
	listen := flag.String("listen", ":50052", "VLC gRPC listen address")
	registry := flag.String("devices", "config/devices.json", "device registry JSON file")
	interval := flag.Duration("poll-interval", 5*time.Second, "poll interval per device")
	timeout := flag.Duration("rpc-timeout", 2*time.Second, "device RPC timeout")
	sshListen := flag.String("ssh-listen", ":2224", "VLC SSH listen address")
	user := flag.String("user", "admin", "SSH username")
	key := flag.String("host-key", "data/vlc_ssh_host_ed25519_key", "persistent VLC SSH host key")
	links := flag.String("links", "", "virtual link topology JSON file (empty disables links)")
	flag.Parse()
	targets, err := vlc.LoadTargets(*registry)
	if err != nil {
		return err
	}
	var topology []*virtuallink.Topology
	if *links != "" {
		var ids []string
		for _, t := range targets {
			ids = append(ids, t.DeviceID)
		}
		loaded, err := virtuallink.Load(*links, ids)
		if err != nil {
			return err
		}
		topology = append(topology, loaded)
	}
	controller, err := vlc.New(targets, *interval, *timeout, topology...)
	if err != nil {
		return err
	}
	defer controller.Close()
	l, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	defer l.Close()
	signer, err := sshserver.HostKey(*key)
	if err != nil {
		return err
	}
	sshConfig, err := sshserver.Config(*user, sshserver.Password(), signer)
	if err != nil {
		return err
	}
	sshListener, err := net.Listen("tcp", *sshListen)
	if err != nil {
		return err
	}
	defer sshListener.Close()
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	server := grpc.NewServer()
	pb.RegisterVLCServiceServer(server, controller)
	linkpb.RegisterVirtualLinkServiceServer(server, controller)
	reflection.Register(server)
	done := make(chan struct{})
	go func() { defer close(done); controller.Run(ctx) }()
	log.Printf("VLC listening on %s, %d devices, poll interval %s", l.Addr(), len(targets), *interval)
	results := make(chan error, 2)
	go func() { results <- telemetry.Serve(ctx, l, server) }()
	go func() {
		results <- sshserver.ServeSessions(ctx, sshListener, sshConfig, func() cli.CommandSession { return cli.NewVLCSession(controller) })
	}()
	log.Printf("VLC SSH listening on %s", sshListener.Addr())
	err = <-results
	cancel()
	if other := <-results; err == nil {
		err = other
	}
	<-done
	return err
}
