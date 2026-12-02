package blocksync

import (
	"context"
	"fmt"
	"github.com/KYVENetwork/ksync/app"
	"github.com/KYVENetwork/ksync/flags"
	"github.com/KYVENetwork/ksync/logger"
	"github.com/KYVENetwork/ksync/metrics"
	"github.com/KYVENetwork/ksync/types"
	"github.com/KYVENetwork/ksync/utils"
	"math"
	"time"
)

const (
	waitPollInterval   = 10 * time.Second
	maxRestartDelaySec = 300
)

func StartBlockSyncExecutor(app *app.CosmosApp, blockCollector types.BlockCollector, snapshotCollector types.SnapshotCollector) error {
	if blockCollector == nil {
		return fmt.Errorf("block collector can't be nil")
	}

	if err := bootstrapApp(app, blockCollector, snapshotCollector); err != nil {
		return fmt.Errorf("failed to bootstrap cosmos app: %w", err)
	}

	if err := app.ConsensusEngine.DoHandshake(); err != nil {
		return fmt.Errorf("failed to do handshake: %w", err)
	}

	if flags.RpcServer {
		go app.ConsensusEngine.StartRPCServer(flags.RpcServerPort)
	}

	appHeight, err := app.ConsensusEngine.GetAppHeight()
	if err != nil {
		return fmt.Errorf("failed to get height from cosmos app: %w", err)
	}

	autoRestart := flags.AutoRestart && snapshotCollector != nil

	for attempt := 0; ; attempt++ {
		err := runBlockSyncLoop(app, blockCollector, snapshotCollector, appHeight)
		if err == nil {
			return nil
		}

		if !autoRestart || !utils.IsRetriableBundleError(utils.UnwrapRetriableBundleError(err)) {
			return err
		}

		if flags.MaxRestarts > 0 && attempt >= flags.MaxRestarts {
			return fmt.Errorf("block-sync exceeded max restarts (%d): %w", flags.MaxRestarts, err)
		}

		continuationHeight := app.GetContinuationHeight()
		delaySec := math.Min(math.Pow(2, float64(attempt)), maxRestartDelaySec)

		logger.Logger.Warn().Err(err).Int64("continuation_height", continuationHeight).
			Int("attempt", attempt+1).Int("delay_sec", int(delaySec)).
			Msg("retriable bundle error, restarting block sync")

		time.Sleep(time.Duration(delaySec) * time.Second)

		if err := app.ConsensusEngine.DoHandshake(); err != nil {
			return fmt.Errorf("failed to do handshake after restart: %w", err)
		}
	}
}

func runBlockSyncLoop(app *app.CosmosApp, blockCollector types.BlockCollector, snapshotCollector types.SnapshotCollector, appHeight int64) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	blockCh := make(chan *types.BlockItem, utils.BlockBuffer)
	errorCh := make(chan error, 1)

	continuationHeight := app.GetContinuationHeight()
	go blockCollector.StreamBlocks(ctx, blockCh, errorCh, continuationHeight, flags.TargetHeight)

	snapshotPoolHeight := int64(0)

	if snapshotCollector != nil && !flags.SkipWaiting {
		var err error
		snapshotPoolHeight, err = snapshotCollector.GetCurrentHeight()
		if err != nil {
			return fmt.Errorf("failed to get snapshot pool height: %w", err)
		}

		if continuationHeight > snapshotPoolHeight+(utils.SnapshotPruningAheadFactor*snapshotCollector.GetInterval()) {
			logger.Logger.Info().Msg("synced too far ahead of snapshot pool. Waiting for snapshot pool to produce new bundles")
		}

		for continuationHeight > snapshotPoolHeight+(utils.SnapshotPruningAheadFactor*snapshotCollector.GetInterval()) {
			if err := sleepOrCollectorError(errorCh, waitPollInterval); err != nil {
				return err
			}

			snapshotPoolHeight, err = snapshotCollector.GetCurrentHeight()
			if err != nil {
				return fmt.Errorf("failed to get snapshot pool height: %w", err)
			}
		}
	}

	block, err := receiveBlockOrCollectorError(blockCh, errorCh)
	if err != nil {
		return err
	}

	for {
		select {
		case err := <-errorCh:
			return fmt.Errorf("error in block collector: %w", err)
		case nextBlock := <-blockCh:
			logger.Logger.Debug().Int64("height", block.Height).Int64("next_height", nextBlock.Height).Msg("applying blocks to engine")

			snapshotInterval := int64(0)
			if snapshotCollector != nil {
				snapshotInterval = snapshotCollector.GetInterval()
			}

			if app.CanProactiveUpgrade() && !app.HasCompletedUpgradeSwap() && utils.IsUpgradeHeight(app.GetHomePath(), block.Height) {
				if err := app.PrepareProactiveUpgrade(snapshotInterval); err != nil {
					return fmt.Errorf("failed proactive upgrade swap at height %d: %w", block.Height, err)
				}
			}

			if err := app.ConsensusEngine.ApplyBlock(block.Block, nextBlock.Block); err != nil {
				if app.CanProactiveUpgrade() && utils.IsUpgradeHeight(app.GetHomePath(), block.Height) {
					if err := app.PrepareProactiveUpgrade(snapshotInterval); err != nil {
						return fmt.Errorf("failed reactive upgrade swap at height %d: %w", block.Height, err)
					}

					if err := app.ConsensusEngine.ApplyBlock(block.Block, nextBlock.Block); err != nil {
						return fmt.Errorf("failed to apply block at upgrade height %d: %w", block.Height, err)
					}
				} else if !app.IsCosmovisor() || !utils.IsUpgradeHeight(app.GetHomePath(), block.Height) {
					return fmt.Errorf("failed to apply block in engine: %w", err)
				} else {
					app.StopAll()

					if err := app.LoadConsensusEngine(); err != nil {
						return fmt.Errorf("failed to reload engine: %w", err)
					}

					if snapshotCollector != nil {
						if err := app.StartAll(snapshotCollector.GetInterval()); err != nil {
							return err
						}
					} else if err := app.StartAll(0); err != nil {
						return err
					}

					if err := app.ConsensusEngine.DoHandshake(); err != nil {
						return fmt.Errorf("failed to do handshake: %w", err)
					}

					block = nextBlock
					continue
				}
			}

			if snapshotCollector != nil {
				if flags.Pruning && block.Height%utils.PruningInterval == 0 {
					pruneFromHeight := app.ConsensusEngine.GetBaseHeight()
					pruneToHeight := app.ConsensusEngine.GetHeight() - (utils.SnapshotPruningWindowFactor * snapshotCollector.GetInterval())

					if pruneToHeight > pruneFromHeight {
						if err := app.ConsensusEngine.PruneBlocks(pruneToHeight); err != nil {
							return fmt.Errorf("failed to prune blocks from %d to %d: %w", pruneFromHeight, pruneToHeight, err)
						}

						logger.Logger.Info().Msgf("successfully pruned blocks from %d to %d", pruneFromHeight, pruneToHeight)
					} else {
						logger.Logger.Info().Msg("found no blocks to prune. Continuing ...")
					}
				}

				if block.Height%snapshotCollector.GetInterval() == 0 && appHeight < block.Height {
					for {
						logger.Logger.Info().Msg(fmt.Sprintf("waiting until snapshot at height %d is created by cosmos app", block.Height))

						found, err := app.ConsensusEngine.IsSnapshotAvailable(block.Height)
						if err != nil {
							return fmt.Errorf("failed to check if snapshot is available at height %d: %w", block.Height, err)
						}

						if found {
							logger.Logger.Info().Msg(fmt.Sprintf("snapshot at height %d was successfully created. Continuing ...", block.Height))
							break
						}

						logger.Logger.Info().Msg(fmt.Sprintf("snapshot at height %d was not created yet. Waiting ...", block.Height))
						if err := sleepOrCollectorError(errorCh, waitPollInterval); err != nil {
							return err
						}
					}

					var err error
					snapshotPoolHeight, err = snapshotCollector.GetCurrentHeight()
					if err != nil {
						return fmt.Errorf("failed to get snapshot pool height: %w", err)
					}
				}

				if !flags.SkipWaiting {
					if nextBlock.Height > snapshotPoolHeight+(utils.SnapshotPruningAheadFactor*snapshotCollector.GetInterval()) {
						logger.Logger.Info().Msg("synced too far ahead of snapshot pool. Waiting for snapshot pool to produce new bundles")
					}

					for nextBlock.Height > snapshotPoolHeight+(utils.SnapshotPruningAheadFactor*snapshotCollector.GetInterval()) {
						if err := sleepOrCollectorError(errorCh, waitPollInterval); err != nil {
							return err
						}

						var err error
						snapshotPoolHeight, err = snapshotCollector.GetCurrentHeight()
						if err != nil {
							return fmt.Errorf("failed to get snapshot pool height: %w", err)
						}
					}
				}
			}

			metrics.SetLatestHeight(block.Height)

			if flags.TargetHeight > 0 && block.Height >= flags.TargetHeight {
				return nil
			}

			block = nextBlock
		}
	}
}

func sleepOrCollectorError(errorCh <-chan error, duration time.Duration) error {
	select {
	case err := <-errorCh:
		return fmt.Errorf("error in block collector: %w", err)
	case <-time.After(duration):
		return nil
	}
}

func receiveBlockOrCollectorError(blockCh <-chan *types.BlockItem, errorCh <-chan error) (*types.BlockItem, error) {
	select {
	case err := <-errorCh:
		return nil, fmt.Errorf("error in block collector: %w", err)
	case block := <-blockCh:
		return block, nil
	}
}
