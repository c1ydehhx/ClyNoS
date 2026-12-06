package telemetry

import (
	"context"
	"errors"
	"google.golang.org/grpc"
	"net"
)

func Serve(ctx context.Context, l net.Listener, server *grpc.Server) error {
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			server.Stop()
		case <-done:
		}
	}()
	err := server.Serve(l)
	if errors.Is(err, grpc.ErrServerStopped) || ctx.Err() != nil {
		return nil
	}
	return err
}
