package admin

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestServeStatic(t *testing.T) {
	s := &Server{cfg: Config{Password: "testpass"}, log: slog.Default()}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	tests := []struct {
		path string
		code int
		ct   string
	}{
		{"/", 200, "text/html"},
		{"/index.html", 200, "text/html"},
		{"/main.js", 200, "text/javascript"},
		{"/api.js", 200, "text/javascript"},
		{"/players.js", 200, "text/javascript"},
		{"/server.js", 200, "text/javascript"},
		{"/ui.js", 200, "text/javascript"},
		{"/admin.css", 200, "text/css"},
		// Path filter rejects invalid names
		{"/../../etc/passwd", 404, "text/plain"},
		{"/foo.bar", 404, "text/plain"},
		{"/Capital.js", 404, "text/plain"},
		{"/main.html/extra", 404, "text/plain"},
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			res, err := ts.Client().Get(ts.URL + tt.path)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()

			if res.StatusCode != tt.code {
				t.Errorf("GET %s: got status %d, want %d", tt.path, res.StatusCode, tt.code)
			}
			ct := res.Header.Get("Content-Type")
			if !strings.HasPrefix(ct, tt.ct) {
				t.Errorf("GET %s: got Content-Type %q, want prefix %q", tt.path, ct, tt.ct)
			}
			if tt.code == 404 {
				body, _ := io.ReadAll(res.Body)
				if string(body) != "Not here." {
					t.Errorf("GET %s: got body %q, want %q", tt.path, string(body), "Not here.")
				}
			}
		})
	}
}

func TestSessionFlow(t *testing.T) {
	s := &Server{cfg: Config{Password: "testpass"}, log: slog.Default(), started: mustParseTime("2024-01-01T00:00:00Z")}
	s.sessions = make(map[string]time.Time)
	s.adminFails = make(map[string]failRec)

	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	client := ts.Client()

	// --- GET /api/session before sign-in ---
	res, err := client.Get(ts.URL + "/api/session")
	if err != nil {
		t.Fatal(err)
	}
	var sess map[string]any
	mustDecode(t, res.Body, &sess)
	if sess["in"] != false {
		t.Errorf("session before login: in = %v, want false", sess["in"])
	}
	if sess["password"] != true {
		t.Errorf("session before login: password = %v, want true", sess["password"])
	}
	res.Body.Close()

	// --- POST /api/login without X-Voyage-Admin header -> 403 ---
	res, err = client.Post(ts.URL+"/api/login", "application/json", bodyReader(`{"password":"testpass"}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 403 {
		t.Errorf("POST /api/login without header: got %d, want 403", res.StatusCode)
	}
	res.Body.Close()

	// --- POST /api/login with wrong password -> 401 ---
	req, _ := http.NewRequest("POST", ts.URL+"/api/login", bodyReader(`{"password":"wrong"}`))
	req.Header.Set("X-Voyage-Admin", "1")
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 401 {
		t.Errorf("POST /api/login wrong password: got %d, want 401", res.StatusCode)
	}
	var errResp map[string]any
	mustDecode(t, res.Body, &errResp)
	if errResp["error"] != "Wrong password." {
		t.Errorf("wrong password error: got %v, want 'Wrong password.'", errResp["error"])
	}
	res.Body.Close()

	// Java's lockout: 5 failed tries (401 each), then 429 while locked — even with
	// the right password, until LOCK_MS passes.  AdminServer.login.
	for i := 0; i < 3; i++ { // one wrong try already above -> 4 so far
		req, _ = http.NewRequest("POST", ts.URL+"/api/login", bodyReader(`{"password":"wrong"}`))
		req.Header.Set("X-Voyage-Admin", "1")
		res, err = client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
	}
	// 5th failure -> 401 (lock takes effect after recording it), 6th -> 429.
	for _, want := range []int{401, 429} {
		req, _ = http.NewRequest("POST", ts.URL+"/api/login", bodyReader(`{"password":"wrong"}`))
		req.Header.Set("X-Voyage-Admin", "1")
		res, err = client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != want {
			t.Errorf("status %d: got %d, want %d", want, res.StatusCode, want)
		}
		res.Body.Close()
	}
	// While locked, even the right password is refused.
	req, _ = http.NewRequest("POST", ts.URL+"/api/login", bodyReader(`{"password":"testpass"}`))
	req.Header.Set("X-Voyage-Admin", "1")
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 429 {
		t.Errorf("locked with right password: got %d, want 429", res.StatusCode)
	}
	res.Body.Close()

	// Fresh server (lock cleared) for the successful login flow.
	s2 := New(s.cfg, s.db, s.tokens, nil, s.log)
	ts2 := httptest.NewServer(s2.Handler())
	defer ts2.Close()
	ts = ts2

	// --- Correct password -> 200 + cookie ---
	req, _ = http.NewRequest("POST", ts.URL+"/api/login", bodyReader(`{"password":"testpass"}`))
	req.Header.Set("X-Voyage-Admin", "1")
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 {
		t.Errorf("correct password: got %d, want 200", res.StatusCode)
	}
	var loginResp map[string]any
	mustDecode(t, res.Body, &loginResp)
	if loginResp["in"] != true {
		t.Errorf("login response: in = %v, want true", loginResp["in"])
	}
	// Check cookie was set
	cookies := res.Cookies()
	var hasCookie bool
	for _, c := range cookies {
		if c.Name == "voyage_server_admin" {
			hasCookie = true
			if c.HttpOnly != true || c.SameSite != http.SameSiteStrictMode {
				t.Errorf("cookie flags wrong: HttpOnly=%v, SameSite=%v", c.HttpOnly, c.SameSite)
			}
			break
		}
	}
	if !hasCookie {
		t.Error("no voyage_server_admin cookie in response")
	}
	res.Body.Close()

	// --- Authenticated GET /api/session ---
	jar, _ := cookiejar.New(nil)
	client.Jar = jar
	// Login again with cookie jar
	req, _ = http.NewRequest("POST", ts.URL+"/api/login", bodyReader(`{"password":"testpass"}`))
	req.Header.Set("X-Voyage-Admin", "1")
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()

	res, err = client.Get(ts.URL + "/api/session")
	if err != nil {
		t.Fatal(err)
	}
	mustDecode(t, res.Body, &sess)
	if sess["in"] != true {
		t.Errorf("session after login: in = %v, want true", sess["in"])
	}
	res.Body.Close()

	// --- Authenticated GET /api/status ---
	res, err = client.Get(ts.URL + "/api/status")
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 {
		t.Errorf("GET /api/status authenticated: got %d, want 200", res.StatusCode)
	}
	res.Body.Close()

	// --- POST /api/logout ---
	req, _ = http.NewRequest("POST", ts.URL+"/api/logout", bodyReader(`{}`))
	req.Header.Set("X-Voyage-Admin", "1")
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 {
		t.Errorf("POST /api/logout: got %d, want 200", res.StatusCode)
	}
	res.Body.Close()

	// --- After logout, session should show not signed in ---
	res, err = client.Get(ts.URL + "/api/session")
	if err != nil {
		t.Fatal(err)
	}
	mustDecode(t, res.Body, &sess)
	if sess["in"] != false {
		t.Errorf("session after logout: in = %v, want false", sess["in"])
	}
	res.Body.Close()
}

func TestUnauthenticatedAccess(t *testing.T) {
	s := &Server{cfg: Config{Password: "testpass"}, log: slog.Default()}
	s.sessions = make(map[string]time.Time)
	s.adminFails = make(map[string]failRec)

	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	client := ts.Client()

	// All authenticated routes should return 401 without a session cookie
	routes := []string{
		"/api/status",
		"/api/players",
		"/api/log",
		"/api/settings",
	}
	for _, route := range routes {
		t.Run(route, func(t *testing.T) {
			res, err := client.Get(ts.URL + route)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if res.StatusCode != 401 {
				t.Errorf("GET %s: got %d, want 401", route, res.StatusCode)
			}
			var body map[string]any
			mustDecode(t, res.Body, &body)
			if body["error"] != "Sign in." {
				t.Errorf("GET %s: error = %v, want 'Sign in.'", route, body["error"])
			}
		})
	}

	// PUT/POST routes without X-Voyage-Admin header should get 403
	t.Run("PUT /api/settings without header", func(t *testing.T) {
		req, _ := http.NewRequest("PUT", ts.URL+"/api/settings", bodyReader(`{}`))
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != 403 {
			t.Errorf("PUT /api/settings without header: got %d, want 403", res.StatusCode)
		}
	})
}

func TestUnknownRoute(t *testing.T) {
	s := &Server{cfg: Config{Password: "testpass"}, log: slog.Default(), started: mustParseTime("2024-01-01T00:00:00Z")}
	s.sessions = make(map[string]time.Time)
	s.adminFails = make(map[string]failRec)

	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	// Login
	client := ts.Client()
	jar, _ := cookiejar.New(nil)
	client.Jar = jar
	req, _ := http.NewRequest("POST", ts.URL+"/api/login", bodyReader(`{"password":"testpass"}`))
	req.Header.Set("X-Voyage-Admin", "1")
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()

	// Unknown route
	res, err = client.Get(ts.URL + "/api/nonexistent")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 404 {
		t.Errorf("unknown route: got %d, want 404", res.StatusCode)
	}
	var body map[string]any
	mustDecode(t, res.Body, &body)
	if body["error"] != "No such thing." {
		t.Errorf("unknown route error: got %v, want 'No such thing.'", body["error"])
	}
}

func TestStatus(t *testing.T) {
	s := &Server{cfg: Config{Password: "testpass"}, log: slog.Default(), started: mustParseTime("2024-01-01T00:00:00Z")}
	s.sessions = make(map[string]time.Time)
	s.adminFails = make(map[string]failRec)

	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	client := ts.Client()
	jar, _ := cookiejar.New(nil)
	client.Jar = jar
	login(t, client, ts.URL, "testpass")

	res, err := client.Get(ts.URL + "/api/status")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()

	if res.StatusCode != 200 {
		t.Errorf("GET /api/status: got %d, want 200", res.StatusCode)
	}
	var status map[string]any
	mustDecode(t, res.Body, &status)

	// Check expected fields
	if status["online"] == nil {
		t.Error("status missing 'online'")
	}
	if status["since"] == nil {
		t.Error("status missing 'since'")
	}
	if status["players"] == nil {
		t.Error("status missing 'players'")
	}
	if status["bots"] == nil {
		t.Error("status missing 'bots'")
	}
	if status["worlds"] == nil {
		t.Error("status missing 'worlds'")
	}
	if status["memory"] == nil {
		t.Error("status missing 'memory'")
	}

	// since should be epoch ms (our fixed time)
	since, ok := status["since"].(float64)
	if !ok {
		t.Errorf("since is not a number: %T", status["since"])
	} else if since != 1704067200000 {
		t.Errorf("since = %v, want 1704067200000", since)
	}
}

func TestControlShutdown(t *testing.T) {
	s := &Server{cfg: Config{Password: "testpass"}, log: slog.Default(), started: time.Now()}
	s.sessions = make(map[string]time.Time)
	s.adminFails = make(map[string]failRec)

	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	client := ts.Client()
	jar, _ := cookiejar.New(nil)
	client.Jar = jar
	login(t, client, ts.URL, "testpass")

	// POST /api/control with bad action
	req, _ := http.NewRequest("POST", ts.URL+"/api/control", bodyReader(`{"action":"bad"}`))
	req.Header.Set("X-Voyage-Admin", "1")
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 400 {
		t.Errorf("bad control action: got %d, want 400", res.StatusCode)
	}
}

func TestNotice(t *testing.T) {
	s := &Server{cfg: Config{Password: "testpass"}, log: slog.Default(), started: time.Now()}
	s.sessions = make(map[string]time.Time)
	s.adminFails = make(map[string]failRec)

	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	client := ts.Client()
	jar, _ := cookiejar.New(nil)
	client.Jar = jar
	login(t, client, ts.URL, "testpass")

	// POST /api/notice with empty text -> 400
	req, _ := http.NewRequest("POST", ts.URL+"/api/notice", bodyReader(`{"text":""}`))
	req.Header.Set("X-Voyage-Admin", "1")
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 400 {
		t.Errorf("empty notice: got %d, want 400", res.StatusCode)
	}

	// POST /api/notice with valid text and nobody to send it -> 503
	req, _ = http.NewRequest("POST", ts.URL+"/api/notice", bodyReader(`{"text":"Hello everyone!"}`))
	req.Header.Set("X-Voyage-Admin", "1")
	res, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	// with no game channel to send it, it is not reported as sent
	if res.StatusCode != 503 {
		t.Errorf("valid notice: got %d, want 503", res.StatusCode)
	}
}

func TestLog(t *testing.T) {
	s := &Server{cfg: Config{Password: "testpass"}, log: slog.Default(), started: time.Now()}
	s.sessions = make(map[string]time.Time)
	s.adminFails = make(map[string]failRec)

	// Add some log lines
	s.appendLog("log", "test message 1")
	s.appendLog("warn", "test warning")
	s.appendLog("error", "test error")

	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	client := ts.Client()
	jar, _ := cookiejar.New(nil)
	client.Jar = jar
	login(t, client, ts.URL, "testpass")

	res, err := client.Get(ts.URL + "/api/log")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()

	if res.StatusCode != 200 {
		t.Errorf("GET /api/log: got %d, want 200", res.StatusCode)
	}

	var logResp map[string]any
	mustDecode(t, res.Body, &logResp)

	lines, ok := logResp["lines"].([]any)
	if !ok {
		t.Fatalf("log response missing 'lines' array, got %T", logResp["lines"])
	}
	if len(lines) < 3 {
		t.Errorf("expected at least 3 log lines, got %d", len(lines))
	}

	// Test with after parameter
	res, err = client.Get(ts.URL + "/api/log?after=1")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()

	mustDecode(t, res.Body, &logResp)
	lines, _ = logResp["lines"].([]any)
	if len(lines) != 2 {
		t.Errorf("expected 2 lines after n=1, got %d", len(lines))
	}
}

func TestPlayersNoDB(t *testing.T) {
	s := &Server{cfg: Config{Password: "testpass"}, log: slog.Default(), started: time.Now()}
	s.sessions = make(map[string]time.Time)
	s.adminFails = make(map[string]failRec)

	ts := httptest.NewServer(s.Handler())
	defer ts.Close()

	client := ts.Client()
	jar, _ := cookiejar.New(nil)
	client.Jar = jar
	login(t, client, ts.URL, "testpass")

	res, err := client.Get(ts.URL + "/api/players")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()

	if res.StatusCode != 200 {
		t.Errorf("GET /api/players: got %d, want 200", res.StatusCode)
	}

	var playersResp map[string]any
	mustDecode(t, res.Body, &playersResp)

	if playersResp["players"] == nil {
		t.Error("players response missing 'players'")
	}
	if playersResp["total"] == nil {
		t.Error("players response missing 'total'")
	}
	if playersResp["characters"] == nil {
		t.Error("players response missing 'characters'")
	}
}

// ---- helpers ----

func mustParseTime(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func mustDecode(t *testing.T, r io.Reader, v any) {
	t.Helper()
	if err := json.NewDecoder(r).Decode(v); err != nil {
		t.Fatal(err)
	}
}

func bodyReader(s string) io.Reader {
	return strings.NewReader(s)
}

func login(t *testing.T, client *http.Client, baseURL, password string) {
	t.Helper()
	req, _ := http.NewRequest("POST", baseURL+"/api/login", bodyReader(fmt.Sprintf(`{"password":"%s"}`, password)))
	req.Header.Set("X-Voyage-Admin", "1")
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 200 {
		t.Fatalf("login failed: got %d, want 200", res.StatusCode)
	}
}
