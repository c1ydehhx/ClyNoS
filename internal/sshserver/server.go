package sshserver

import (
	"clynos/internal/cli"
	"clynos/internal/device"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/subtle"
	"encoding/pem"
	"fmt"
	"golang.org/x/crypto/ssh"
	"net"
	"os"
	"path/filepath"
	"sync"
	"time"
)

func Password() string {
	if value := os.Getenv("CLYNOS_PASSWORD"); value != "" {
		return value
	}
	return "1qaz@WSX"
}

func HostKey(path string) (ssh.Signer, error) {
	b, err := os.ReadFile(path)
	if err == nil {
		return ssh.ParsePrivateKey(b)
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	block, err := ssh.MarshalPrivateKey(key, "")
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	if err = pem.Encode(f, block); err != nil {
		f.Close()
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	return ssh.NewSignerFromKey(key)
}
func Config(user, password string, signer ssh.Signer) (*ssh.ServerConfig, error) {
	if user == "" || password == "" {
		return nil, fmt.Errorf("SSH username and password are required")
	}
	c := &ssh.ServerConfig{MaxAuthTries: 3, PasswordCallback: func(m ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if m.User() == user && subtle.ConstantTimeCompare(p, []byte(password)) == 1 {
			return nil, nil
		}
		return nil, fmt.Errorf("authentication failed")
	}}
	c.AddHostKey(signer)
	return c, nil
}
func Serve(ctx context.Context, l net.Listener, c *ssh.ServerConfig, d *device.Device) error {
	return ServeSessions(ctx, l, c, func() cli.CommandSession { return cli.NewSession(d) })
}

// ServeSessions creates an independent CLI for every SSH shell or exec channel.
func ServeSessions(ctx context.Context, l net.Listener, c *ssh.ServerConfig, newSession func() cli.CommandSession) error {
	var wg sync.WaitGroup
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			l.Close()
		case <-done:
		}
	}()
	defer wg.Wait()
	for {
		conn, err := l.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer conn.Close()
			finished := make(chan struct{})
			defer close(finished)
			go func() {
				select {
				case <-ctx.Done():
					conn.Close()
				case <-finished:
				}
			}()
			conn.SetDeadline(time.Now().Add(10 * time.Second))
			sc, channels, requests, err := ssh.NewServerConn(conn, c)
			if err != nil {
				return
			}
			defer sc.Close()
			conn.SetDeadline(time.Time{})
			go ssh.DiscardRequests(requests)
			var sessions sync.WaitGroup
			defer sessions.Wait()
			for ch := range channels {
				if ch.ChannelType() != "session" {
					ch.Reject(ssh.UnknownChannelType, "only CLI sessions are supported")
					continue
				}
				channel, reqs, err := ch.Accept()
				if err != nil {
					continue
				}
				sessions.Add(1)
				go func() {
					defer sessions.Done()
					defer channel.Close()
					terminal := false
					size := cli.NewTerminalSize(80)
					started := false
					for req := range reqs {
						switch req.Type {
						case "pty-req":
							if started {
								req.Reply(false, nil)
								continue
							}
							var p struct {
								Term                         string
								Columns, Rows, Width, Height uint32
								Modes                        string
							}
							valid := ssh.Unmarshal(req.Payload, &p) == nil
							terminal = valid
							if valid {
								size.SetColumns(int(p.Columns))
								size.SetRows(int(p.Rows))
							}
							req.Reply(valid, nil)
						case "window-change":
							var p struct{ Columns, Rows, Width, Height uint32 }
							valid := terminal && ssh.Unmarshal(req.Payload, &p) == nil
							if valid {
								size.SetColumns(int(p.Columns))
								size.SetRows(int(p.Rows))
							}
							req.Reply(valid, nil)
						case "shell", "exec":
							if started {
								req.Reply(false, nil)
								continue
							}
							started = true
							command := ""
							if req.Type == "exec" {
								var p struct{ Command string }
								if ssh.Unmarshal(req.Payload, &p) != nil {
									req.Reply(false, nil)
									return
								}
								command = p.Command
							} else if len(req.Payload) != 0 {
								req.Reply(false, nil)
								return
							}
							req.Reply(true, nil)
							go func() {
								defer channel.Close()
								session := newSession()
								status := uint32(0)
								if req.Type == "shell" {
									if cli.RunSession(channel, channel, session, terminal, size) != nil {
										status = 1
									}
								} else {
									_, ok := session.Execute(channel, command)
									if !ok {
										status = 1
									}
								}
								channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
							}()
						default:
							req.Reply(false, nil)
						}
					}
				}()
			}
		}()
	}
}
