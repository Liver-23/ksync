package utils

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KYVENetwork/ksync/flags"
	"github.com/KYVENetwork/ksync/types"
)

func TestGetDataFromFinalizedBundleHonorsMaxRetries(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	prevStorageRest := flags.StorageRest
	prevMaxRetries := flags.MaxRetries
	flags.StorageRest = server.URL
	flags.MaxRetries = 1
	defer func() {
		flags.StorageRest = prevStorageRest
		flags.MaxRetries = prevMaxRetries
	}()

	start := time.Now()
	_, err := GetDataFromFinalizedBundle(types.FinalizedBundle{
		StorageId:         "missing-bundle",
		StorageProviderId: "3",
		CompressionId:     "1",
		DataHash:          "unused",
	})
	elapsed := time.Since(start)

	if err == nil {
		t.Fatal("expected storage fetch to fail")
	}
	if !IsStorageFetchError(err) {
		t.Fatalf("expected storage fetch error for RPC fallback, got %v", err)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("storage hits = %d, want 1 (--max-retries must be the only retry budget)", got)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("storage fetch took %s, want a single attempt without GetFromUrl backoff", elapsed)
	}
}
