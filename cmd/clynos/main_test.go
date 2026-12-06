package main

import "testing"

func TestSSHPassword(t *testing.T) {
	for _, tc := range []struct{ name, value, want string }{
		{"default", "", "1qaz@WSX"},
		{"override", "custom-password", "custom-password"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CLYNOS_PASSWORD", tc.value)
			if got := sshPassword(); got != tc.want {
				t.Fatalf("unexpected password selection for %s", tc.name)
			}
		})
	}
}
