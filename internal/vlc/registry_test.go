package vlc

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRegistryValidation(t *testing.T) {
	for _, text := range []string{`{}`, `{"devices":[]}`, `{"devices":[{"device_id":"a","address":"host:50051","extra":1}]}`, `{"devices":[{"device_id":"a","address":"host:0"}]}`, `{"devices":[{"device_id":"a","address":"host:1"},{"device_id":"a","address":"other:2"}]}`, `{"devices":[{"device_id":"a","address":"host:1"}]} {}`} {
		path := filepath.Join(t.TempDir(), "devices.json")
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadTargets(path); err == nil {
			t.Fatal("invalid registry accepted:", text)
		}
	}
	targets := []Target{{DeviceID: "sw1", Address: "127.0.0.1:1"}}
	if c, err := New(targets, 0, time.Second); err == nil {
		c.Close()
		t.Fatal("zero interval accepted")
	}
	if c, err := New(targets, time.Second, 0); err == nil {
		c.Close()
		t.Fatal("zero timeout accepted")
	}
}
