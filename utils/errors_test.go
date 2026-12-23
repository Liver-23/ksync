package utils

import (
	"errors"
	"fmt"
	"testing"
)

func TestIsStorageFetchError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "wrapped 404 retrieve", err: fmt.Errorf("failed to retrieve data from storage provider with storage id abc: %w", errors.New("got status code 404")), want: true},
		{name: "wrapped 502 retrieve", err: fmt.Errorf("failed to get data from finalized bundle with storage id abc: %w", fmt.Errorf("failed to retrieve data from storage provider with storage id abc: %w", errors.New("got status code 502"))), want: true},
		{name: "connection refused retrieve", err: fmt.Errorf("failed to retrieve data from storage provider with storage id abc: %w", errors.New("dial tcp 127.0.0.1:18080: connect: connection refused")), want: true},
		{name: "checksum mismatch", err: errors.New("found different sha256 checksum on bundle with storage id abc: expected = x found = y"), want: false},
		{name: "decompress failure", err: errors.New("failed to decompress bundle: invalid gzip"), want: false},
		{name: "bundle metadata 404", err: fmt.Errorf("failed to get finalized bundle for block height 10: %w", errors.New("got status code 404")), want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsStorageFetchError(tt.err); got != tt.want {
				t.Fatalf("IsStorageFetchError() = %v, want %v", got, tt.want)
			}
		})
	}
}
