package utils

import (
	"errors"
	"fmt"
	"testing"
)

func TestIsStorageNotFoundError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "nil", err: nil, want: false},
		{name: "plain 404", err: errors.New("got status code 404"), want: true},
		{name: "wrapped storage 404", err: fmt.Errorf("failed to retrieve data from storage provider with storage id abc: %w", errors.New("got status code 404")), want: true},
		{name: "bundle wrapper 404", err: fmt.Errorf("failed to get data from finalized bundle with storage id abc: %w", fmt.Errorf("failed to retrieve data from storage provider with storage id abc: %w", errors.New("got status code 404"))), want: true},
		{name: "checksum mismatch", err: errors.New("found different sha256 checksum on bundle with storage id abc: expected = x found = y"), want: false},
		{name: "checksum with 404 substring should still reject via checksum check first", err: errors.New("sha256 checksum failed somehow got status code 404"), want: false},
		{name: "other status", err: errors.New("got status code 500"), want: false},
		{name: "unrelated", err: errors.New("connection refused"), want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsStorageNotFoundError(tt.err); got != tt.want {
				t.Fatalf("IsStorageNotFoundError() = %v, want %v", got, tt.want)
			}
		})
	}
}
