package device

import (
	"fmt"
	"strings"
	"sync"
	"testing"
)

func TestNew(t *testing.T) {
	for _, tc := range []struct {
		kind string
		n    int
	}{{"host", 2}, {"switch", 8}} {
		d, e := New("lab", tc.kind, 0)
		if e != nil || len(d.Interfaces()) != tc.n {
			t.Fatalf("%+v %v", d, e)
		}
		if d.Interfaces()[0].Status != "down" {
			t.Fatal("unconnected ports must be down")
		}
	}
	for _, tc := range []struct {
		h, k string
		p    int
	}{{"bad name", "host", 2}, {"ok", "router", 2}, {"ok", "host", -1}, {"ok", "switch", 257}} {
		if _, e := New(tc.h, tc.k, tc.p); e == nil {
			t.Fatal(tc)
		}
	}
}

func TestSetHostname(t *testing.T) {
	d, _ := New("original", "switch", 0)
	for _, name := range []string{"Edge-SW1", "host.lab", "a", "FAB63_R3_X01-D4815-28-32-LTOR-NS", strings.Repeat("a", 63), strings.Repeat("a", 64), strings.Repeat("a", 127), strings.Repeat("a", 128)} {
		if err := d.SetHostname(name); err != nil || d.Hostname() != name {
			t.Fatalf("valid hostname %q: %v", name, err)
		}
		if created, err := New(name, "host", 0); err != nil || created.Hostname() != name {
			t.Fatalf("startup rejected valid hostname %q: %v", name, err)
		}
	}
	before := d.Hostname()
	for _, name := range []string{"", "bad name", "-bad", "_bad", "bad/name", "bad@name", "主機", strings.Repeat("a", 129)} {
		if err := d.SetHostname(name); err == nil || d.Hostname() != before {
			t.Fatalf("invalid hostname %q changed the running configuration", name)
		}
		if _, err := New(name, "host", 0); err == nil {
			t.Fatalf("startup and CLI validation differ for %q", name)
		}
	}
}

func TestConcurrentHostnameAccess(t *testing.T) {
	d, _ := New("lab", "switch", 0)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for j := range 100 {
				if i%2 == 0 {
					if err := d.SetHostname(fmt.Sprintf("sw-%d-%d", i, j)); err != nil {
						t.Error(err)
					}
				} else if d.Hostname() == "" {
					t.Error("hostname was empty during a concurrent update")
				}
			}
		})
	}
	wg.Wait()
}
