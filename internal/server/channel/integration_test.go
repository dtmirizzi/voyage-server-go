package channel

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func freePort(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port
}

// TestBinaryDatabase runs "voyaged -login -channel" and takes a character from the login
// to the world and out again. It needs what TestLikeJavaWithDatabase needs.
func TestBinaryDatabase(t *testing.T) {
	dsn, dir := os.Getenv("VOYAGE_PARITY_DB"), os.Getenv("ASSETS_PATH")
	if dsn == "" || dir == "" {
		t.Skip("needs a throwaway database in VOYAGE_PARITY_DB: this test writes")
	}
	binary := filepath.Join(t.TempDir(), "voyaged")
	if out, err := exec.Command("go", "build", "-o", binary, "../../../cmd/voyaged").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	loginPort, channelPort := freePort(t), freePort(t)
	cmd := exec.Command(binary, "-login", "-channel")
	cmd.Env = append(os.Environ(), "VOYAGE_DB="+dsn, "VOYAGE_LOGIN_PORT="+loginPort, "VOYAGE_CHANNEL_PORT="+channelPort,
		"VOYAGE_CLIENT_KEY=")
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	for _, port := range []string{loginPort, channelPort} {
		waitFor(t, func() bool {
			conn, err := net.Dial("tcp", "127.0.0.1:"+port)
			if err == nil {
				_ = conn.Close()
			}
			return err == nil
		})
	}

	for range 2 { // the second time shows that the first was logged out
		stranger := dial(t, "127.0.0.1:"+channelPort)
		stranger.send(loggedInRequest(210))
		stranger.expectSilence()

		logInAndChoose(t, "127.0.0.1:"+loginPort, "spouse", "pw", 210)
		c := dial(t, "127.0.0.1:"+channelPort)
		c.send(loggedInRequest(210))
		packets, closed := c.receiveAll(time.Second)
		if closed {
			t.Fatal("hung up on")
		}
		var alone []step // nobody else is there
		for _, s := range spouseSequence {
			if s.line != "260, MapleMap.java:2453 sendObjectPlacement" && s.line != "429 OnNotifyWeddingPartnerTransfer to player" {
				alone = append(alone, s)
			}
		}
		checkSequence(t, packets, alone)
		_ = c.conn.Close()
		time.Sleep(200 * time.Millisecond)
	}

	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-ended:
		if err != nil {
			t.Errorf("voyaged: %v", err)
		}
	case <-time.After(answerWait):
		t.Error("voyaged does not stop")
	}
}
