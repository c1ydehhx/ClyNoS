package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"time"

	linkpb "clynos/api/link/v1"
	pb "clynos/api/state/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
func run() error {
	address := flag.String("address", "localhost:50052", "gRPC address")
	timeout := flag.Duration("timeout", 3*time.Second, "RPC timeout")
	flag.Parse()
	if *timeout <= 0 {
		return fmt.Errorf("timeout must be positive")
	}
	args := flag.Args()
	if len(args) == 0 {
		return fmt.Errorf("usage: vlcctl [-address host:port] list | links | get <device_id> | snapshot | event (JSON stdin)")
	}
	conn, err := grpc.NewClient(*address, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	client := pb.NewVLCServiceClient(conn)
	var message proto.Message
	switch {
	case args[0] == "links" && len(args) == 1:
		message, err = linkpb.NewVirtualLinkServiceClient(conn).ListLinks(ctx, &linkpb.Empty{})
	case args[0] == "list" && len(args) == 1:
		message, err = client.ListDevices(ctx, &pb.Empty{})
	case args[0] == "get" && len(args) == 2:
		message, err = client.GetDevice(ctx, &pb.DeviceRequest{DeviceId: args[1]})
	case args[0] == "snapshot" && len(args) == 1:
		message, err = pb.NewDeviceStateServiceClient(conn).GetInterfaces(ctx, &pb.Empty{})
	case args[0] == "event" && len(args) == 1:
		data, e := io.ReadAll(io.LimitReader(os.Stdin, 1024*1024+1))
		if e != nil {
			return e
		}
		if len(data) > 1024*1024 {
			return fmt.Errorf("event is too large")
		}
		event := &pb.InterfaceEvent{}
		if e = protojson.Unmarshal(data, event); e != nil {
			return e
		}
		message, err = client.ReportInterfaceEvent(ctx, event)
	default:
		return fmt.Errorf("invalid command")
	}
	if err != nil {
		return err
	}
	out, err := (protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true, Indent: "  "}).Marshal(message)
	if err != nil {
		return err
	}
	fmt.Println(string(out))
	return nil
}
