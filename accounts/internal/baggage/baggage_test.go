package baggage

import (
	"context"
	"testing"
)

func TestDivertKey(t *testing.T) {
	tests := []struct {
		name   string
		header string
		want   string
	}{
		{name: "no header", header: "", want: ""},
		{name: "only the divert key", header: "okteto-divert=cindy", want: "cindy"},
		{name: "among other members", header: "user=1, okteto-divert=cindy ,region=eu", want: "cindy"},
		{name: "with properties", header: "okteto-divert=cindy;ttl=1", want: "cindy"},
		{name: "empty key", header: "okteto-divert=", want: ""},
		{name: "another member with the same prefix", header: "okteto-diverted=cindy", want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DivertKey(NewContext(context.Background(), tt.header)); got != tt.want {
				t.Fatalf("DivertKey() = %q, want %q", got, tt.want)
			}
		})
	}
}
