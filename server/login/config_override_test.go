package login

import "testing"

// The dev override sends clients to the port the channel server actually
// listens on (cmd/voyaged VOYAGE_CHANNEL_PORT), not the 7575 formula.
func TestChannelPortOverride(t *testing.T) {
	c := DefaultConfig()
	c.ChannelPortOverride = 7585
	_, port, err := c.ChannelAddr("127.0.0.1", 0, 1)
	if err != nil {
		t.Fatal(err)
	}
	if port != 7585 {
		t.Fatalf("override port = %d, want 7585", port)
	}
}
