package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/KYVENetwork/ksync/logger"
	"github.com/KYVENetwork/ksync/types"
	"github.com/KYVENetwork/ksync/utils"
)

// FallbackBlockCollector prefers KYVE block bundles and fills missing storage
// gaps (HTTP 404 after retries) from an archive RPC, then resumes KYVE.
type FallbackBlockCollector struct {
	kyve *KyveBlockCollector
	rpc  *RpcBlockCollector
}

func NewFallbackBlockCollector(kyve *KyveBlockCollector, rpc *RpcBlockCollector) *FallbackBlockCollector {
	return &FallbackBlockCollector{kyve: kyve, rpc: rpc}
}

func (collector *FallbackBlockCollector) GetEarliestAvailableHeight() int64 {
	// KYVE remains the primary source; RPC only fills storage gaps.
	return collector.kyve.GetEarliestAvailableHeight()
}

func (collector *FallbackBlockCollector) GetLatestAvailableHeight() int64 {
	return collector.kyve.GetLatestAvailableHeight()
}

// RpcEarliestAvailableHeight exposes the archive RPC prune floor for startup checks.
func (collector *FallbackBlockCollector) RpcEarliestAvailableHeight() int64 {
	return collector.rpc.GetEarliestAvailableHeight()
}

func (collector *FallbackBlockCollector) GetBlock(height int64) ([]byte, error) {
	block, err := collector.kyve.GetBlock(height)
	if err == nil {
		return block, nil
	}

	if !utils.IsStorageNotFoundError(err) {
		return nil, err
	}

	if err := collector.rpc.RefreshStatus(); err != nil {
		return nil, fmt.Errorf("cannot fall back to block-rpc for height %d: %w", height, err)
	}

	rpcEarliest := collector.rpc.GetEarliestAvailableHeight()
	rpcLatest := collector.rpc.GetLatestAvailableHeight()
	if err := rpcCoversHeightRange(height, height, rpcEarliest, rpcLatest); err != nil {
		return nil, fmt.Errorf("cannot fall back to block-rpc for height %d: %w", height, err)
	}

	logger.Logger.Warn().
		Int64("height", height).
		Int64("rpc_earliest", rpcEarliest).
		Int64("rpc_latest", rpcLatest).
		Str("block_rpc", collector.rpc.rpc).
		Msg("KYVE bundle storage returned 404, falling back to block-rpc")

	return collector.rpc.GetBlock(height)
}

func (collector *FallbackBlockCollector) StreamBlocks(ctx context.Context, blockCh chan<- *types.BlockItem, errorCh chan<- error, continuationHeight, targetHeight int64) {
	paginationKey, err := collector.kyve.getPaginationKeyForBlockHeight(continuationHeight)
	if err != nil {
		sendCollectorError(ctx, errorCh, fmt.Errorf("failed to get pagination key for continuation height %d: %w", continuationHeight, err))
		return
	}

BundleCollector:
	for {
		if ctx.Err() != nil {
			return
		}

		bundlesPage, nextKey, err := utils.GetFinalizedBundlesPage(collector.kyve.chainRest, collector.kyve.poolId, utils.BundlesPageLimit, paginationKey, false)
		if err != nil {
			sendCollectorError(ctx, errorCh, fmt.Errorf("failed to get finalized bundles page: %w", err))
			return
		}

		for _, finalizedBundle := range bundlesPage {
			maxBundleHeight, err := strconv.ParseInt(finalizedBundle.ToKey, 10, 64)
			if err != nil {
				sendCollectorError(ctx, errorCh, fmt.Errorf("failed to parse bundle to key to int64: %w", err))
				return
			}

			if maxBundleHeight < continuationHeight {
				continue
			}

			deflated, err := utils.GetDataFromFinalizedBundle(finalizedBundle)
			if err != nil {
				if utils.IsStorageNotFoundError(err) {
					continuationHeight, err = collector.fillGapFromRpc(ctx, blockCh, finalizedBundle, continuationHeight, targetHeight)
					if err != nil {
						sendCollectorError(ctx, errorCh, err)
						return
					}
					if targetHeight > 0 && continuationHeight > targetHeight+1 {
						break BundleCollector
					}
					continue
				}

				sendCollectorError(ctx, errorCh, fmt.Errorf("failed to get data from finalized bundle with storage id %s: %w", finalizedBundle.StorageId, err))
				return
			}

			var bundle types.Bundle
			if err := json.Unmarshal(deflated, &bundle); err != nil {
				sendCollectorError(ctx, errorCh, fmt.Errorf("failed to unmarshal bundle: %w", err))
				return
			}

			for _, dataItem := range bundle {
				height, err := strconv.ParseInt(dataItem.Key, 10, 64)
				if err != nil {
					sendCollectorError(ctx, errorCh, fmt.Errorf("failed parse block height from key %s: %w", dataItem.Key, err))
					return
				}

				if height < continuationHeight {
					continue
				}

				block, err := collector.kyve.extractRawBlockFromDataItemValue(dataItem.Value)
				if err != nil {
					sendCollectorError(ctx, errorCh, fmt.Errorf("failed to extract block %d from data item value: %w", height, err))
					return
				}

				if !sendBlockItem(ctx, blockCh, &types.BlockItem{
					Height: height,
					Block:  block,
				}) {
					return
				}

				continuationHeight = height + 1

				if targetHeight > 0 && height >= targetHeight+1 {
					break BundleCollector
				}
			}
		}

		if nextKey == "" {
			if !sleepOrDone(ctx, 30*time.Second) {
				return
			}
			continue
		}

		if !sleepOrDone(ctx, time.Duration(utils.RequestTimeoutMS)) {
			return
		}
		paginationKey = nextKey
	}
}

func bundleGapRange(fromKey, toKey string, continuationHeight int64) (start, end int64, err error) {
	start, err = strconv.ParseInt(fromKey, 10, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to parse bundle from key %s: %w", fromKey, err)
	}
	end, err = strconv.ParseInt(toKey, 10, 64)
	if err != nil {
		return 0, 0, fmt.Errorf("failed to parse bundle to key %s: %w", toKey, err)
	}
	if continuationHeight > start {
		start = continuationHeight
	}
	return start, end, nil
}

// rpcCoversHeightRange reports whether [start, end] is fully inside the RPC prune window.
func rpcCoversHeightRange(start, end, rpcEarliest, rpcLatest int64) error {
	if start > end {
		return fmt.Errorf("invalid height range: start %d > end %d", start, end)
	}
	if start < rpcEarliest {
		return fmt.Errorf("need height %d but rpc earliest is %d", start, rpcEarliest)
	}
	if end > rpcLatest {
		return fmt.Errorf("need height %d but rpc latest is %d", end, rpcLatest)
	}
	return nil
}

func (collector *FallbackBlockCollector) fillGapFromRpc(
	ctx context.Context,
	blockCh chan<- *types.BlockItem,
	finalizedBundle types.FinalizedBundle,
	continuationHeight, targetHeight int64,
) (int64, error) {
	start, toKey, err := bundleGapRange(finalizedBundle.FromKey, finalizedBundle.ToKey, continuationHeight)
	if err != nil {
		return continuationHeight, err
	}

	neededEnd := toKey
	if targetHeight > 0 && targetHeight+1 < neededEnd {
		neededEnd = targetHeight + 1
	}

	if err := collector.rpc.RefreshStatus(); err != nil {
		return continuationHeight, fmt.Errorf(
			"cannot fill missing bundle %s from block-rpc: %w",
			finalizedBundle.StorageId, err,
		)
	}

	rpcEarliest := collector.rpc.GetEarliestAvailableHeight()
	rpcLatest := collector.rpc.GetLatestAvailableHeight()
	if err := rpcCoversHeightRange(start, neededEnd, rpcEarliest, rpcLatest); err != nil {
		return continuationHeight, fmt.Errorf(
			"cannot fill missing bundle %s from block-rpc: required heights %d-%d not available: %w",
			finalizedBundle.StorageId, start, neededEnd, err,
		)
	}

	logger.Logger.Warn().
		Str("storage_id", finalizedBundle.StorageId).
		Int64("from_height", start).
		Int64("to_height", toKey).
		Int64("needed_end", neededEnd).
		Int64("rpc_earliest", rpcEarliest).
		Int64("rpc_latest", rpcLatest).
		Str("block_rpc", collector.rpc.rpc).
		Msg("KYVE bundle storage returned 404, filling gap from block-rpc")

	for height := start; height <= toKey; height++ {
		if ctx.Err() != nil {
			return continuationHeight, ctx.Err()
		}

		block, err := collector.rpc.GetBlock(height)
		if err != nil {
			return continuationHeight, fmt.Errorf("failed to fill missing bundle gap from block-rpc at height %d: %w", height, err)
		}

		if !sendBlockItem(ctx, blockCh, &types.BlockItem{
			Height: height,
			Block:  block,
		}) {
			return continuationHeight, ctx.Err()
		}
		continuationHeight = height + 1

		if targetHeight > 0 && height >= targetHeight+1 {
			break
		}

		if !sleepOrDone(ctx, collector.rpc.blockRpcReqTimeout) {
			return continuationHeight, ctx.Err()
		}
	}

	return continuationHeight, nil
}
