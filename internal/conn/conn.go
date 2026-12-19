// Package conn dials SSH hosts, authenticates, verifies host keys and keeps
// connections alive.
package conn

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/varadig/TwinFerry/internal/config"
)

const (
	defaultDialTimeout = 15 * time.Second
	defaultKeepalive   = 30 * time.Second
	keepaliveMisses    = 3
)

// Options describes one host and how to log in to it.
type Options struct {
	Host    string
	Port    int
	User    string
	Auth    []config.AuthMethod // empty means agent, key, password, keyboard-interactive
	KeyPath string
	SiteID  string

	HostKeys *HostKeys
	Prompter Prompter
	Secrets  SecretGetter
	Log      *slog.Logger

	DialTimeout time.Duration
	Keepalive   time.Duration
	// Agents replaces the system SSH agents, which are only used to log in
	// and never forwarded.
	Agents func(context.Context) []io.ReadWriteCloser
}

func (o *Options) dialAgents(ctx context.Context) []io.ReadWriteCloser {
	if o.Agents != nil {
		return o.Agents(ctx)
	}
	return systemAgents(ctx)
}

// Conn is a lazily dialed SSH connection that is redialed after it dies.
type Conn struct {
	opts Options
	lock chan struct{} // unlike a mutex, waiting for it honors the context

	mu     sync.Mutex
	client *ssh.Client
	done   chan struct{}
	closed bool
}

func New(o Options) *Conn {
	if o.DialTimeout <= 0 {
		o.DialTimeout = defaultDialTimeout
	}
	if o.Keepalive <= 0 {
		o.Keepalive = defaultKeepalive
	}
	if o.Log == nil {
		o.Log = slog.New(slog.DiscardHandler)
	}
	return &Conn{opts: o, lock: make(chan struct{}, 1)}
}

// ID identifies the account on the host.
func (c *Conn) ID() string {
	return "sftp://" + c.opts.User + "@" + c.addr()
}

func (c *Conn) addr() string {
	return net.JoinHostPort(c.opts.Host, strconv.Itoa(c.opts.Port))
}

var errClosed = errors.New("connection closed")

func (c *Conn) live() (*ssh.Client, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, errClosed
	}
	if c.client == nil {
		return nil, nil
	}
	select {
	case <-c.done:
		c.client = nil
		return nil, nil
	default:
		return c.client, nil
	}
}

// SSH returns the live client, dialing first when there is none.
func (c *Conn) SSH(ctx context.Context) (*ssh.Client, error) {
	select {
	case c.lock <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-c.lock }()

	if client, err := c.live(); client != nil || err != nil {
		return client, err
	}
	client, err := c.dial(ctx)
	if err != nil {
		return nil, fmt.Errorf("connect to %s: %w", c.ID(), err)
	}
	done := make(chan struct{})
	go func() {
		_ = client.Wait()
		close(done)
	}()

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		_ = client.Close()
		return nil, errClosed
	}
	c.client, c.done = client, done
	go keepalive(client, done, c.opts.Keepalive, c.opts.Log)
	c.opts.Log.Info("connected", "host", c.ID())
	return client, nil
}

func (c *Conn) dial(ctx context.Context) (*ssh.Client, error) {
	algorithms, err := c.opts.HostKeys.algorithms(c.addr())
	if err != nil {
		return nil, err
	}
	client, err := c.handshake(ctx, algorithms)
	// The server has no key of a recorded type: connect without the restriction
	// so that verification reports the key as changed.
	var negotiation *ssh.AlgorithmNegotiationError
	if algorithms != nil && errors.As(err, &negotiation) {
		return c.handshake(ctx, nil)
	}
	return client, err
}

func (c *Conn) handshake(ctx context.Context, algorithms []string) (*ssh.Client, error) {
	addr := c.addr()
	dialer := net.Dialer{Timeout: c.opts.DialTimeout}
	tcp, err := dialer.DialContext(ctx, "tcp", addr)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.Join(ErrNotReachable, err)
	}
	// The handshake has no deadline of its own because prompts happen inside it.
	stop := context.AfterFunc(ctx, func() { _ = tcp.Close() })
	defer stop()

	auth := &authChain{ctx: ctx, opts: &c.opts}
	defer auth.close()
	trusted := false
	var hostKeyErr error
	cfg := &ssh.ClientConfig{
		User:              c.opts.User,
		Auth:              auth.methods(),
		HostKeyAlgorithms: algorithms,
		HostKeyCallback: func(_ string, remote net.Addr, key ssh.PublicKey) error {
			hostKeyErr = c.opts.HostKeys.verify(ctx, c.opts.Prompter, addr, remote, key)
			trusted = hostKeyErr == nil
			return hostKeyErr
		},
	}
	sc, chans, reqs, err := ssh.NewClientConn(tcp, addr, cfg)
	if err != nil {
		_ = tcp.Close()
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case hostKeyErr != nil:
			return nil, hostKeyErr
		case trusted && (len(auth.cause) > 0 || strings.Contains(err.Error(), "authenticat")):
			return nil, errors.Join(append([]error{ErrAuthFailed, err}, auth.cause...)...)
		}
		return nil, err
	}
	return ssh.NewClient(sc, chans, reqs), nil
}

func keepalive(client *ssh.Client, done <-chan struct{}, interval time.Duration, log *slog.Logger) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	replies := make(chan error, 1)
	waiting, missed := false, 0
	for {
		select {
		case <-done:
			return
		case err := <-replies:
			if err != nil {
				_ = client.Close()
				return
			}
			waiting, missed = false, 0
		case <-ticker.C:
			if waiting {
				if missed++; missed >= keepaliveMisses {
					log.Warn("connection lost: no keepalive reply", "host", client.RemoteAddr().String())
					_ = client.Close()
					return
				}
				continue
			}
			waiting = true
			go func() {
				_, _, err := client.SendRequest("keepalive@openssh.com", true, nil)
				replies <- err
			}()
		}
	}
}

// Close disconnects; the Conn cannot be used afterwards.
func (c *Conn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	if c.client == nil {
		return nil
	}
	err := c.client.Close()
	c.client = nil
	if errors.Is(err, net.ErrClosed) {
		return nil
	}
	return err
}
