package main

import (
	"clynos/internal/device"
	"clynos/internal/sshserver"
	"context"
	"flag"
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	hostname := flag.String("hostname", "clynos", "CLI hostname")
	kind := flag.String("type", "switch", "host or switch")
	ports := flag.Int("ports", 0, "port count (default: host 2, switch 8)")
	listen := flag.String("listen", ":2222", "SSH listen address")
	user := flag.String("user", "admin", "SSH username")
	key := flag.String("host-key", "data/ssh_host_ed25519_key", "persistent SSH host key path")
	startup := flag.String("startup-config", "data/startup-config.cfg", "startup configuration path")
	flag.Parse()
	d, err := device.NewWithStartup(*hostname, *kind, *ports, *startup)
	if err != nil {
		log.Fatal(err)
	}
	signer, err := sshserver.HostKey(*key)
	if err != nil {
		log.Fatal(err)
	}
	config, err := sshserver.Config(*user, sshPassword(), signer)
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	l, err := net.Listen("tcp", *listen)
	if err != nil {
		log.Fatal(err)
	}
	defer l.Close()
	log.Printf("ClyNoS %s: %s (%s, %d ports), SSH %s", device.Version, d.Hostname(), d.Kind, len(d.Interfaces()), l.Addr())
	if err := sshserver.Serve(ctx, l, config, d); err != nil {
		log.Fatal(err)
	}
}

func sshPassword() string {
	if password := os.Getenv("CLYNOS_PASSWORD"); password != "" {
		return password
	}
	return "1qaz@WSX"
}
