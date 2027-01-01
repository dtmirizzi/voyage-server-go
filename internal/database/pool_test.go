package database

import (
	"testing"
	"time"
)

func TestPoolSettings(t *testing.T) {
	defer SetPoolSize(maxConns)
	SetPoolSize(50)
	if PoolSize() != 50 {
		t.Errorf("%d", PoolSize())
	}
	SetPoolSize(0)
	if PoolSize() != 10 {
		t.Errorf("Java's fallback is ten, not %d", PoolSize())
	}
	begun := time.Now()
	err := Await(t.Context(), "nobody@tcp(127.0.0.1:1)/none", 200*time.Millisecond)
	if err == nil || time.Since(begun) < 200*time.Millisecond {
		t.Errorf("after %s: %v", time.Since(begun), err)
	}
}
