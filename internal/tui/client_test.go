package tui

import (
	"testing"
	"time"
)

func TestRetryBackoffIsOneSecond(t *testing.T) {
	if retryBackoff != time.Second {
		t.Fatalf("retryBackoff = %v, want 1s", retryBackoff)
	}
}
