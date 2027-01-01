package main

// The admin page of a whole process: what it reaches, and its Restart and Shutdown.

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dtmirizzi/voyage-go/internal/config"
	"github.com/dtmirizzi/voyage-go/internal/database"
)

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	return ln.Addr().(*net.TCPAddr).Port
}

// startProcess runs voyaged against the test database and signs in to its admin page.
func startProcess(t *testing.T, withChannel bool) (call func(method, path, body string) (int, map[string]any), ended <-chan error) {
	t.Helper()
	db, err := sql.Open("mysql", database.TestDSN())
	if err == nil {
		err = db.Ping()
		_ = db.Close()
	}
	if err != nil {
		t.Skipf("no test database: %v", err)
	}
	port := freePort(t)
	t.Setenv("VOYAGE_DB", database.TestDSN())
	t.Setenv("VOYAGE_SHARED_DB", "1") // other packages' tests use it at the same time
	t.Setenv("VOYAGE_ADMIN_PORT", strconv.Itoa(port))
	t.Setenv("ADMIN_HOST", "127.0.0.1")
	t.Setenv("ADMIN_PASSWORD", "pw-for-test")
	t.Setenv("VOYAGE_LOGIN_PORT", strconv.Itoa(freePort(t)))
	t.Setenv("VOYAGE_CHANNEL_PORT", strconv.Itoa(freePort(t)))

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		done <- run(ctx, true, withChannel, 0)
	}()
	t.Cleanup(func() { cancel(); <-stopped })

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	base := "http://127.0.0.1:" + strconv.Itoa(port)
	try := func(method, path, body string) (int, map[string]any, error) {
		req, err := http.NewRequest(method, base+path, strings.NewReader(body))
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("X-Voyage-Admin", "1")
		res, err := client.Do(req)
		if err != nil {
			return 0, nil, err
		}
		defer func() { _ = res.Body.Close() }()
		b, err := io.ReadAll(res.Body)
		if err != nil {
			return 0, nil, err
		}
		var out map[string]any
		return res.StatusCode, out, json.Unmarshal(b, &out)
	}
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		code, out, err := try("POST", "/api/login", `{"password":"pw-for-test"}`)
		if err == nil && code == 200 {
			break
		}
		if time.Now().After(end) {
			t.Fatalf("no admin page: %d %v %v", code, out, err)
		}
	}
	return func(method, path, body string) (int, map[string]any) {
		t.Helper()
		code, out, err := try(method, path, body)
		if err != nil {
			t.Fatalf("%s %s: %v", method, path, err)
		}
		return code, out
	}, done
}

func waitEnd(t *testing.T, ended <-chan error) error {
	t.Helper()
	select {
	case err := <-ended:
		return err
	case <-time.After(30 * time.Second):
		t.Fatal("still running")
		return nil
	}
}

// Without a channel the page says that it cannot reach the game, and Restart still
// ends the process for a restart.
func TestAdminOfALoginOnlyProcess(t *testing.T) {
	call, ended := startProcess(t, false)
	for path, body := range map[string]string{
		"/api/players/kick": `{"name":"Bo"}`,
		"/api/notice":       `{"text":"hello"}`,
	} {
		if code, out := call("POST", path, body); code != 503 {
			t.Errorf("%s: %d %v", path, code, out)
		}
	}
	if code, out := call("GET", "/api/status", ""); code != 200 || out["online"] != false {
		t.Errorf("status: %d %v", code, out)
	}
	if code, out := call("POST", "/api/control", `{"action":"restart"}`); code != 200 {
		t.Fatalf("restart: %d %v", code, out)
	}
	if err := waitEnd(t, ended); !errors.Is(err, errRestart) {
		t.Errorf("run ended with %v", err)
	}
}

func TestAdminOfAProcessWithAChannel(t *testing.T) {
	assets := resolveAssetsPath(config.Default().Server.AssetsPath)
	if !isDir(assets) {
		t.Skip("no game data")
	}
	call, ended := startProcess(t, true)
	for end := time.Now().Add(2 * time.Minute); ; time.Sleep(50 * time.Millisecond) {
		if _, out := call("GET", "/api/status", ""); out["online"] == true {
			break
		}
		select {
		case err := <-ended:
			t.Fatalf("run ended: %v", err)
		default:
		}
		if time.Now().After(end) {
			t.Fatal("the channel did not come up")
		}
	}
	if code, out := call("POST", "/api/notice", `{"text":"hello"}`); code != 200 {
		t.Errorf("notice: %d %v", code, out)
	}
	if code, out := call("POST", "/api/control", `{"action":"shutdown"}`); code != 200 {
		t.Fatalf("shutdown: %d %v", code, out)
	}
	if err := waitEnd(t, ended); err != nil {
		t.Errorf("run ended with %v", err)
	}
}

// A process whose admin page is off keeps running.
func TestServeAdminWithoutAPageWaits(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- serveAdmin(ctx, nil) }()
	select {
	case err := <-done:
		t.Fatalf("returned %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
}
