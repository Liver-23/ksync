package collector

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/KYVENetwork/ksync/types"
	"github.com/KYVENetwork/ksync/utils"
)

func TestBundleGapRange(t *testing.T) {
	tests := []struct {
		name               string
		fromKey            string
		toKey              string
		continuationHeight int64
		wantStart          int64
		wantEnd            int64
		wantErr            bool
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

func TestStorageFetchFailureTriggersFallbackButChecksumDoesNot(t *testing.T) {
	notFound := fmt.Errorf("failed to retrieve data from storage provider with storage id abc: %w", errors.New("got status code 404"))
	if !utils.IsStorageFetchError(notFound) {
		t.Fatal("expected storage 404 to be detected for fallback")
	}

	unavailable := fmt.Errorf("failed to retrieve data from storage provider with storage id abc: %w", errors.New("got status code 502"))
	if !utils.IsStorageFetchError(unavailable) {
		t.Fatal("expected storage 502 after retries to be detected for fallback")
	}

	checksum := errors.New("found different sha256 checksum on bundle with storage id abc: expected = x found = y")
	if utils.IsStorageFetchError(checksum) {
		t.Fatal("checksum mismatch must not trigger RPC fallback")
	}
}

func TestHandleMissingBundleFallsBackWhenStorageFetchFails(t *testing.T) {
	rpc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/status":
			_, _ = w.Write([]byte(`{"result":{"sync_info":{"latest_block_height":"10","earliest_block_height":"1"}}}`))
		case "/block":
			_, _ = w.Write([]byte(`{"result":{"block":{"header":{"height":"5"}}}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer rpc.Close()

	rpcCollector, err := NewRpcBlockCollector(rpc.URL, 0)
	if err != nil {
		t.Fatalf("init rpc collector: %v", err)
	}

	collector := NewFallbackBlockCollector(nil, rpcCollector)
	blockCh := make(chan *types.BlockItem, 1)
	downloadErr := fmt.Errorf("failed to retrieve data from storage provider with storage id missing: %w", errors.New("got status code 502"))

	nextHeight, handled, done, err := collector.handleMissingBundle(
		context.Background(),
		blockCh,
		types.FinalizedBundle{StorageId: "missing", FromKey: "5", ToKey: "5"},
		downloadErr,
		5,
		0,
	)
	if err != nil {
		t.Fatalf("fallback failed: %v", err)
	}
	if !handled {
		t.Fatal("expected storage fetch failure to fall back to block-rpc")
	}
	if done {
		t.Fatal("did not expect streaming to stop")
	}
	if nextHeight != 6 {
		t.Fatalf("nextHeight = %d, want 6", nextHeight)
	}

	select {
	case item := <-blockCh:
		if item.Height != 5 {
			t.Fatalf("got block height %d, want 5", item.Height)
		}
	default:
		t.Fatal("expected fallback to emit the missing block from block-rpc")
	}
}

func TestHandleMissingBundleIgnoresChecksumMismatch(t *testing.T) {
	collector := NewFallbackBlockCollector(nil, nil)
	_, handled, _, err := collector.handleMissingBundle(
		context.Background(),
		make(chan *types.BlockItem, 1),
		types.FinalizedBundle{StorageId: "bad", FromKey: "5", ToKey: "5"},
		errors.New("found different sha256 checksum on bundle with storage id bad: expected = x found = y"),
		5,
		0,
	)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if handled {
		t.Fatal("checksum mismatch must not fall back to block-rpc")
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
