package servesnapshots

import (
	"fmt"
	"github.com/KYVENetwork/ksync/app"
	"github.com/KYVENetwork/ksync/app/collector"
	"github.com/KYVENetwork/ksync/flags"
	"github.com/KYVENetwork/ksync/logger"
	"github.com/KYVENetwork/ksync/metrics"
	"github.com/KYVENetwork/ksync/sync/blocksync"
	"github.com/KYVENetwork/ksync/sync/statesync"
	"github.com/KYVENetwork/ksync/types"
	"github.com/KYVENetwork/ksync/utils"
	"math"
	"time"
)

const maxRestartDelaySec = 300

func Start() error {
	logger.Logger.Info().Msg("starting serve-snapshots")

	if flags.Pruning && flags.SkipWaiting {
		return fmt.Errorf("pruning has to be disabled with --pruning=false if --skip-waiting is true")
	}

	app, err := app.NewCosmosApp()
	if err != nil {
		return fmt.Errorf("failed to init cosmos app: %w", err)
	}

	if flags.Reset {
		if err := app.ConsensusEngine.ResetAll(true); err != nil {
			return fmt.Errorf("failed to reset cosmos app: %w", err)
		}
	}

	if flags.StartHeight > 0 && !app.IsReset() {
		return fmt.Errorf("if --start-height is provided app needs to be reset")
	}

	snapshotPoolId, err := app.Source.GetSourceSnapshotPoolId()
	if err != nil {
		return fmt.Errorf("failed to get snapshot pool id: %w", err)
	}

	blockPoolId, err := app.Source.GetSourceBlockPoolId()
	if err != nil {
		return fmt.Errorf("failed to get block pool id: %w", err)
	}

	snapshotCollector, err := collector.NewKyveSnapshotCollector(snapshotPoolId, app.GetChainRest())
	if err != nil {
		return fmt.Errorf("failed to init kyve snapshot collector: %w", err)
	}

	kyveBlockCollector, err := collector.NewKyveBlockCollector(blockPoolId, app.GetChainRest())
	if err != nil {
		return fmt.Errorf("failed to init kyve block collector: %w", err)
	}

	var blockCollector types.BlockCollector = kyveBlockCollector
	var fallbackCollector *collector.FallbackBlockCollector
	if flags.BlockRpc != "" {
		rpcBlockCollector, err := collector.NewRpcBlockCollector(flags.BlockRpc, flags.BlockRpcReqTimeout)
		if err != nil {
			return fmt.Errorf("failed to init rpc block collector for fallback: %w", err)
		}
		fallbackCollector = collector.NewFallbackBlockCollector(kyveBlockCollector, rpcBlockCollector)
		blockCollector = fallbackCollector
		logger.Logger.Info().
			Str("block_rpc", flags.BlockRpc).
			Msg("enabled hybrid RPC fallback for missing KYVE block bundles")
	}

	snapshotHeight := snapshotCollector.GetSnapshotHeight(flags.StartHeight, true)
	if snapshotHeight < flags.StartHeight {
	}
	metrics.SetSnapshotHeight(snapshotHeight)

	canApplySnapshot := snapshotHeight > 0 && app.IsReset()
	canApplyBlocks := flags.TargetHeight == 0 || flags.TargetHeight > snapshotHeight

	var continuationHeight int64

	if canApplySnapshot {
		continuationHeight = snapshotHeight + 1
	} else {
		continuationHeight = app.GetContinuationHeight()
	}

	metrics.SetContinuationHeight(continuationHeight)

	if fallbackCollector != nil {
		rpcEarliest := fallbackCollector.RpcEarliestAvailableHeight()
		if rpcEarliest > continuationHeight {
			logger.Logger.Warn().
				Int64("continuation_height", continuationHeight).
				Int64("rpc_earliest_height", rpcEarliest).
				Msg("block-rpc earliest height is above continuation height; gaps below rpc earliest cannot be filled")
		}
	}

	if canApplySnapshot {
		if err := statesync.PerformStateSyncValidationChecks(snapshotCollector, snapshotHeight); err != nil {
			return fmt.Errorf("state-sync validation checks failed: %w", err)
		}
	}

	if canApplyBlocks {
		if err := blocksync.PerformBlockSyncValidationChecks(blockCollector, continuationHeight, flags.TargetHeight); err != nil {
			return fmt.Errorf("block-sync validation checks failed: %w", err)
		}
	}

	if canApplySnapshot {
		if err := app.PrepareForStateSync(snapshotHeight, snapshotCollector); err != nil {
			return fmt.Errorf("failed to prepare state-sync: %w", err)
		}
	} else if err := app.PrepareForContinuation(continuationHeight); err != nil {
		return fmt.Errorf("failed to auto select binary version: %w", err)
	}

	if canApplySnapshot {
		if err := app.StartAll(snapshotCollector.GetInterval()); err != nil {
			return fmt.Errorf("failed to start app: %w", err)
		}

		if err := startStateSyncWithRecovery(app, snapshotCollector, snapshotHeight); err != nil {
			return err
		}

		if err := app.CompleteStateSync(snapshotCollector.GetInterval()); err != nil {
			return fmt.Errorf("failed to complete state-sync: %w", err)
		}
	} else {
		if err := app.StartAll(snapshotCollector.GetInterval()); err != nil {
			return fmt.Errorf("failed to start app: %w", err)
		}
	}

	defer app.StopAll()

	if canApplyBlocks {
		// TODO: dydx needs restart here (and in height-sync), other chains too?
		if app.Genesis.GetChainId() == "dydx-mainnet-1" {
			if err := app.RestartAll(snapshotCollector.GetInterval()); err != nil {
				return fmt.Errorf("failed to restart app: %w", err)
			}
		}

		go startSnapshotApiServer(app)

		if err := blocksync.StartBlockSyncExecutor(app, blockCollector, snapshotCollector); err != nil {
			return fmt.Errorf("failed to start block-sync executor: %w", err)
		}
	}

	logger.Logger.Info().Str("duration", metrics.GetSyncDuration().String()).Msgf("successfully finished serve-snapshots")
	return nil
}

func startStateSyncWithRecovery(app *app.CosmosApp, snapshotCollector types.SnapshotCollector, snapshotHeight int64) error {
	if !flags.AutoRestart {
		if err := statesync.StartStateSyncExecutor(app, snapshotCollector, snapshotHeight); err != nil {
			return fmt.Errorf("failed to start state-sync executor: %w", err)
		}
		return nil
	}

	for attempt := 0; ; attempt++ {
		err := statesync.StartStateSyncExecutor(app, snapshotCollector, snapshotHeight)
		if err == nil {
			return nil
		}

		if !utils.IsRetriableBundleError(err) {
			return fmt.Errorf("failed to start state-sync executor: %w", err)
		}

		if flags.MaxRestarts > 0 && attempt >= flags.MaxRestarts {
			return fmt.Errorf("state-sync exceeded max restarts (%d): %w", flags.MaxRestarts, err)
		}

		delaySec := math.Min(math.Pow(2, float64(attempt)), maxRestartDelaySec)
		logger.Logger.Warn().Err(err).Int64("snapshot_height", snapshotHeight).
			Int("attempt", attempt+1).Int("delay_sec", int(delaySec)).
			Msg("retriable bundle error during state-sync, restarting")

		time.Sleep(time.Duration(delaySec) * time.Second)

		if err := app.RestartAll(snapshotCollector.GetInterval()); err != nil {
			return fmt.Errorf("failed to restart app after state-sync error: %w", err)
		}
	}
}
