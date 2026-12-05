package sample

import "testing"

type walker struct{}

func (walker) Walk(string, any) error { return nil }

func TestShadow(t *testing.T) {
	filepath := walker{}
	_ = filepath.Walk(".", nil)
}
