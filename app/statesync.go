package app

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/KYVENetwork/ksync/flags"
	"github.com/KYVENetwork/ksync/logger"
	"github.com/KYVENetwork/ksync/utils"
)

// PrepareForStateSync selects the app binary for snapshot restore:
// pre-upgrade snapshots use --binary, post-upgrade snapshots use --upgrade-binary.
func (app *CosmosApp) PrepareForStateSync(snapshotHeight int64) error {
	useUpgrade, err := app.shouldUseUpgradeBinaryForSnapshot(snapshotHeight)
	if err != nil {
		return err
	}

	if !useUpgrade {
		logger.Logger.Info().Msgf("using --binary for state-sync at height %d (pre-upgrade snapshot)", snapshotHeight)
		return nil
	}

	resolved, err := exec.LookPath(flags.UpgradeBinary)
	if err != nil {
		return fmt.Errorf("failed to resolve --upgrade-binary %q: %w", flags.UpgradeBinary, err)
	}

	if err := app.applyBinaryPath(resolved); err != nil {
		return fmt.Errorf("failed to apply upgrade binary for state-sync: %w", err)
	}

	if err := app.loadConsensusEngineWithOverride(flags.UpgradeEngine); err != nil {
		return fmt.Errorf("failed to load upgrade consensus engine for state-sync: %w", err)
	}

	app.usingUpgradeBinary = true
	logger.Logger.Info().Msgf(
		"using --upgrade-binary %q with engine %s for state-sync at height %d (post-upgrade snapshot)",
		app.binaryPath,
		app.ConsensusEngine.GetName(),
		snapshotHeight,
	)
	return nil
}

// CompleteStateSync restarts the app after a post-upgrade snapshot restore.
func (app *CosmosApp) CompleteStateSync(snapshotInterval int64) error {
	if !app.usingUpgradeBinary {
		return nil
	}

	app.StopAll()
	app.usingUpgradeBinary = false

	if err := app.StartAll(snapshotInterval); err != nil {
		return fmt.Errorf("failed to restart app after state-sync: %w", err)
	}

	logger.Logger.Info().Msgf(
		"resumed after state-sync with binary %q and engine %s",
		app.binaryPath,
		app.ConsensusEngine.GetName(),
	)
	return nil
}

func (app *CosmosApp) shouldUseUpgradeBinaryForSnapshot(snapshotHeight int64) (bool, error) {
	if flags.UpgradeBinary == "" {
		return false, nil
	}

	upgrade, err := utils.ReadUpgradeInfo(app.homePath)
	if err != nil {
		return false, nil
	}

	return snapshotHeight >= upgrade.Height, nil
}

func (app *CosmosApp) applyBinaryPath(binaryPath string) error {
	resolved, err := exec.LookPath(binaryPath)
	if err != nil {
		return err
	}

	app.binaryPath = resolved
	app.isCosmovisor = strings.HasSuffix(resolved, "cosmovisor")
	app.isStoryProtocol = strings.HasSuffix(resolved, "storyd")
	return nil
}
