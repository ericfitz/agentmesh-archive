package sample

import (
	"runtime"
	"testing"
)

func TestWhere(t *testing.T) {
	_, file, _, _ := runtime.Caller(0)
	_ = file
}
