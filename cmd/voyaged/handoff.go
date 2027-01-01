package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/server/channel"
	"github.com/dtmirizzi/voyage-go/internal/server/login"
)

// A channel lets a client in by the hardware id it gave the login server from the same
// address. Java's servers share that in SessionCoordinator.java. The login server here
// has no such hook, but it stores the hardware id and the move to a channel, and hands its
// Store the context it was served with. So each connection is served with a context of its
// own that knows the address, and handoffStore puts the two together.

type loginClientKey struct{}

// loginClient is what is known of one login connection. Only its session uses it.
type loginClient struct{ remoteIP, hwid string }

// handoffStore adds every client that is sent to a channel to a Handoff.
type handoffStore struct {
	login.Store
	handoff *channel.Handoff
}

func (s handoffStore) SetHWID(ctx context.Context, id int32, hwid string) error {
	if c, ok := ctx.Value(loginClientKey{}).(*loginClient); ok {
		c.hwid = hwid
	}
	return s.Store.SetHWID(ctx, id, hwid)
}

func (s handoffStore) SetLoginState(ctx context.Context, id int32, state database.LoginState, at time.Time) error {
	if c, ok := ctx.Value(loginClientKey{}).(*loginClient); ok && state == database.ServerTransition && c.hwid != "" {
		s.handoff.Put(c.remoteIP, c.hwid)
	}
	return s.Store.SetLoginState(ctx, id, state, at)
}

// serveLoginWithHandoff is login.Server.ListenAndServe with a context per connection.
func serveLoginWithHandoff(ctx context.Context, cfg login.Config, store login.Store, handoff *channel.Handoff, bypass *lateBypass) error {
	srv, err := login.New(cfg, handoffStore{store, handoff}, slog.New(quietHandler{slog.Default().Handler()}))
	if err != nil {
		return err
	}
	bypass.list.Store(srv.LoginBypass())
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", ":"+strconv.Itoa(cfg.Port))
	if err != nil {
		return fmt.Errorf("login: %w", err)
	}
	slog.Info(loginListening, "addr", ln.Addr().String())
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()
	var clients sync.WaitGroup
	defer clients.Wait()
	for {
		conn, err := ln.Accept()
		if ctx.Err() != nil {
			if err == nil {
				_ = conn.Close()
			}
			return nil
		}
		if errors.Is(err, net.ErrClosed) {
			return fmt.Errorf("login: %w", err)
		}
		if err != nil { // such as too many open files: it may pass
			slog.Warn("accept failed", "err", err)
			time.Sleep(50 * time.Millisecond)
			continue
		}
		client := &loginClient{remoteIP: channel.RemoteIP(conn.RemoteAddr())}
		clients.Go(func() {
			// it returns net.ErrClosed when the client has left
			_ = srv.Serve(context.WithValue(ctx, loginClientKey{}, client), listenOnce(conn))
		})
	}
}

// onceListener accepts one connection, and closes when that does.
type onceListener struct {
	addr   net.Addr
	conns  chan net.Conn
	closed chan struct{}
	close  func()
}

func listenOnce(conn net.Conn) *onceListener {
	l := &onceListener{addr: conn.LocalAddr(), conns: make(chan net.Conn, 1), closed: make(chan struct{})}
	l.close = sync.OnceFunc(func() { close(l.closed) })
	l.conns <- &closingConn{conn, l}
	return l
}

func (l *onceListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}

// Close also closes a connection that was not accepted.
func (l *onceListener) Close() error {
	l.close()
	select {
	case c := <-l.conns:
		return c.Close()
	default:
		return nil
	}
}

func (l *onceListener) Addr() net.Addr { return l.addr }

type closingConn struct {
	net.Conn
	l *onceListener
}

func (c *closingConn) Close() error {
	c.l.close()
	return c.Conn.Close()
}

// loginListening is what login.Server.Serve logs when called, here for every connection.
const loginListening = "login server listening"

// quietHandler drops that message.
type quietHandler struct{ slog.Handler }

func (h quietHandler) Handle(ctx context.Context, r slog.Record) error {
	if r.Message == loginListening {
		return nil
	}
	return h.Handler.Handle(ctx, r)
}

func (h quietHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return quietHandler{h.Handler.WithAttrs(attrs)}
}

func (h quietHandler) WithGroup(name string) slog.Handler {
	return quietHandler{h.Handler.WithGroup(name)}
}
