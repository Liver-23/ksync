package collector

import (
	"context"
	"time"

	"github.com/KYVENetwork/ksync/types"
)

func sendBlockItem(ctx context.Context, blockCh chan<- *types.BlockItem, item *types.BlockItem) bool {
	select {
	case <-ctx.Done():
		return false
	case blockCh <- item:
		return true
	}
}

func sendCollectorError(ctx context.Context, errorCh chan<- error, err error) {
	select {
	case <-ctx.Done():
	case errorCh <- err:
	}
}

func sleepOrDone(ctx context.Context, duration time.Duration) bool {
	timer := time.NewTimer(duration)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
