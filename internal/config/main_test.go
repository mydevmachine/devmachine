package config

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	DeviceSelf = func() (*string, error) { return nil, nil }
	os.Exit(m.Run())
}
