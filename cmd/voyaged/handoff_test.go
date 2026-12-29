package main

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/database"
	"github.com/dtmirizzi/voyage-go/internal/server/channel"
	"github.com/dtmirizzi/voyage-go/internal/server/login"
)

type nullStore struct{ login.Store }

func (nullStore) SetHWID(context.Context, int32, string) error { return nil }
func (nullStore) SetLoginState(context.Context, int32, database.LoginState, time.Time) error {
	return nil
}

func TestHandoffStore(t *testing.T) {
	handoff := new(channel.Handoff)
	store := handoffStore{nullStore{}, handoff}
	client := func(ip string) context.Context {
		return context.WithValue(t.Context(), loginClientKey{}, &loginClient{remoteIP: ip})
	}
	a, b := client("a"), client("b")
	_ = store.SetHWID(a, 1, "AAAA0000")
	_ = store.SetHWID(b, 2, "BBBB0000")
	_ = store.SetLoginState(a, 1, database.LoggedIn, time.Now())
	if _, ok := handoff.Take("a"); ok {
		t.Error("handed over before the move")
	}
	_ = store.SetLoginState(a, 1, database.ServerTransition, time.Now())
	if hwid, ok := handoff.Take("a"); hwid != "AAAA0000" || !ok {
		t.Errorf("a: %q, %v", hwid, ok)
	}
	if _, ok := handoff.Take("b"); ok {
		t.Error("b was handed over too")
	}
}

func TestListenOnce(t *testing.T) {
	near, far := net.Pipe()
	defer func() { _ = far.Close() }()
	l := listenOnce(near)
	conn, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan error)
	go func() {
		_, err := l.Accept()
		accepted <- err
	}()
	_ = conn.Close()
	_ = conn.Close()
	if err := <-accepted; !errors.Is(err, net.ErrClosed) {
		t.Errorf("second accept: %v", err)
	}

	near, far2 := net.Pipe()
	defer func() { _ = far2.Close() }()
	_ = listenOnce(near).Close()
	if _, err := near.Write([]byte{1}); err == nil {
		t.Error("a connection nobody accepted stays open")
	}
}
