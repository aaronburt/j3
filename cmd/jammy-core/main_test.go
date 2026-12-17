package main

import (
	"slices"
	"testing"
)

func TestParseOrigins(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"empty", "", nil},
		{"comma separated", "a.example,b.example", []string{"a.example", "b.example"}},
		{"trim and drop empties", " jammy.example.com , , other.example ,", []string{"jammy.example.com", "other.example"}},
		{"only separators", " , ,, ", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := parseOrigins(tc.in); !slices.Equal(got, tc.want) {
				t.Fatalf("got %v want %v", got, tc.want)
			}
		})
	}
}
