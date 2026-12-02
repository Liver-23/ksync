package collector

import (
	"errors"
	"fmt"
	"testing"

	"github.com/KYVENetwork/ksync/utils"
)

func TestBundleGapRange(t *testing.T) {
	tests := []struct {
		name                string
		fromKey             string
		toKey               string
		continuationHeight  int64
		wantStart           int64
		wantEnd             int64
		wantErr             bool
	}{
		{
			name:               "full bundle range",
			fromKey:            "100",
			toKey:              "199",
			continuationHeight: 100,
			wantStart:          100,
			wantEnd:            199,
		},
		{
			name:               "continuation inside bundle",
			fromKey:            "100",
			toKey:              "199",
			continuationHeight: 150,
			wantStart:          150,
			wantEnd:            199,
		},
		{
			name:               "invalid from key",
			fromKey:            "abc",
			toKey:              "199",
			continuationHeight: 100,
			wantErr:            true,
		},
		{
			name:               "invalid to key",
			fromKey:            "100",
			toKey:              "xyz",
			continuationHeight: 100,
			wantErr:            true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start, end, err := bundleGapRange(tt.fromKey, tt.toKey, tt.continuationHeight)
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if start != tt.wantStart || end != tt.wantEnd {
				t.Fatalf("got start=%d end=%d, want start=%d end=%d", start, end, tt.wantStart, tt.wantEnd)
			}
		})
	}
}

func TestStorageNotFoundTriggersFallbackButChecksumDoesNot(t *testing.T) {
	notFound := fmt.Errorf("failed to get data from finalized bundle with storage id abc: %w", errors.New("got status code 404"))
	if !utils.IsStorageNotFoundError(notFound) {
		t.Fatal("expected storage 404 to be detected for fallback")
	}

	checksum := errors.New("found different sha256 checksum on bundle with storage id abc: expected = x found = y")
	if utils.IsStorageNotFoundError(checksum) {
		t.Fatal("checksum mismatch must not trigger RPC fallback")
	}
}

func TestRpcCoversHeightRange(t *testing.T) {
	tests := []struct {
		name        string
		start       int64
		end         int64
		rpcEarliest int64
		rpcLatest   int64
		wantErr     bool
	}{
		{name: "fully covered", start: 100, end: 199, rpcEarliest: 1, rpcLatest: 1000, wantErr: false},
		{name: "exact window", start: 100, end: 200, rpcEarliest: 100, rpcLatest: 200, wantErr: false},
		{name: "below earliest", start: 50, end: 100, rpcEarliest: 100, rpcLatest: 1000, wantErr: true},
		{name: "above latest", start: 900, end: 1100, rpcEarliest: 1, rpcLatest: 1000, wantErr: true},
		{name: "invalid range", start: 200, end: 100, rpcEarliest: 1, rpcLatest: 1000, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := rpcCoversHeightRange(tt.start, tt.end, tt.rpcEarliest, tt.rpcLatest)
			if tt.wantErr && err == nil {
				t.Fatal("expected error")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}
