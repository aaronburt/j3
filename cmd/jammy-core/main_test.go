package main

import "testing"

func TestBrowserProxyAddr(t *testing.T) {
	cases := []struct {
		name string
		env  string
		want string
		ok   bool
	}{
		{"default", "", "172.31.0.2:3129", true},
		{"explicit", "172.31.0.2:3130", "172.31.0.2:3130", true},
		{"loopback", "127.0.0.1:3129", "127.0.0.1:3129", true},
		{"empty host", ":3129", "", false},
		{"ipv4 unspecified", "0.0.0.0:3129", "", false},
		{"ipv6 unspecified", "[::]:3129", "", false},
		{"mapped unspecified", "[::ffff:0.0.0.0]:3129", "", false},
		{"missing port", "172.31.0.2", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("JAMMY_BROWSER_PROXY_ADDR", tc.env)
			got, err := browserProxyAddr()
			if tc.ok {
				if err != nil || got != tc.want {
					t.Fatalf("got %q, %v; want %q", got, err, tc.want)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error, got %q", got)
			}
		})
	}
}
