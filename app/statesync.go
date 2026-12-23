package app

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"

	"github.com/KYVENetwork/ksync/flags"
	"github.com/KYVENetwork/ksync/logger"
	"github.com/KYVENetwork/ksync/types"
	"github.com/KYVENetwork/ksync/utils"
)

// PrepareForStateSync selects the app binary for snapshot restore:
// pre-upgrade snapshots use --binary, post-upgrade snapshots use --upgrade-binary.
func (app *CosmosApp) PrepareForStateSync(snapshotHeight int64, snapshotCollector types.SnapshotCollector) error {
	appVersion, err := app.snapshotAppVersionForBinarySelection(snapshotHeight, snapshotCollector)
	if err != nil {
		return err
	}

	useUpgrade, err := app.shouldUseUpgradeBinaryForSnapshot(snapshotHeight, appVersion)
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

	if err := app.loadConsensusEngineForUpgrade(); err != nil {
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

func (app *CosmosApp) snapshotAppVersionForBinarySelection(snapshotHeight int64, snapshotCollector types.SnapshotCollector) (uint64, error) {
	if flags.UpgradeBinary == "" {
		return 0, nil
	}

	upgrade, err := utils.ReadUpgradeInfo(app.homePath)
	if err == nil && snapshotHeight >= upgrade.Height {
		return 0, nil
	}

	if snapshotCollector == nil {
		return 0, fmt.Errorf("snapshot collector can't be nil")
	}

	bundleId, err := snapshotCollector.FindSnapshotBundleIdForHeight(snapshotHeight)
	if err != nil {
		return 0, fmt.Errorf("failed to find snapshot bundle id for height %d: %w", snapshotHeight, err)
	}

	item, err := snapshotCollector.GetSnapshotFromBundleId(bundleId)
	if err != nil {
		return 0, fmt.Errorf("failed to get snapshot from bundle id %d: %w", bundleId, err)
	}

	appVersion, err := appVersionFromSnapshot(item)
	if err != nil {
		return 0, fmt.Errorf("failed to read app version from snapshot at height %d: %w", snapshotHeight, err)
	}

	return appVersion, nil
}

func (app *CosmosApp) shouldUseUpgradeBinaryForSnapshot(snapshotHeight int64, appVersion uint64) (bool, error) {
	if flags.UpgradeBinary == "" {
		return false, nil
	}

	upgrade, err := utils.ReadUpgradeInfo(app.homePath)
	if err == nil && snapshotHeight >= upgrade.Height {
		return true, nil
	}

	// upgrade-info.json tracks the *next* upgrade. A reset node has no local
	// chain state, so use the snapshot app version for the same era check as continuation.
	useUpgrade, _, err := app.shouldUseUpgradeBinaryForAppVersion(appVersion, snapshotHeight)
	return useUpgrade, err
}

func appVersionFromSnapshot(item *types.SnapshotDataItem) (uint64, error) {
	if item == nil {
		return 0, fmt.Errorf("snapshot is nil")
	}

	if version, err := appVersionFromStateJSON(item.Value.State); err == nil {
		return version, nil
	}

	if version, err := appVersionFromBlockJSON(item.Value.Block); err == nil {
		return version, nil
	}

	return 0, fmt.Errorf("snapshot state and block do not contain an app version")
}

func appVersionFromStateJSON(raw json.RawMessage) (uint64, error) {
	if len(raw) == 0 {
		return 0, fmt.Errorf("empty snapshot state")
	}

	var state struct {
		Version struct {
			Consensus struct {
				App json.RawMessage `json:"app"`
			} `json:"consensus"`
		} `json:"version"`
	}
	if err := json.Unmarshal(raw, &state); err != nil {
		return 0, err
	}

	return parseAppVersion(state.Version.Consensus.App)
}

func appVersionFromBlockJSON(raw json.RawMessage) (uint64, error) {
	if len(raw) == 0 {
		return 0, fmt.Errorf("empty snapshot block")
	}

	var block struct {
		Header struct {
			Version struct {
				App json.RawMessage `json:"app"`
			} `json:"version"`
		} `json:"header"`
	}
	if err := json.Unmarshal(raw, &block); err != nil {
		return 0, err
	}

	return parseAppVersion(block.Header.Version.App)
}

func parseAppVersion(raw json.RawMessage) (uint64, error) {
	if len(raw) == 0 {
		return 0, fmt.Errorf("missing app version")
	}

	var asString string
	if err := json.Unmarshal(raw, &asString); err == nil {
		version, err := strconv.ParseUint(asString, 10, 64)
		if err != nil {
			return 0, fmt.Errorf("invalid app version %q: %w", asString, err)
		}
		return version, nil
	}

	var asNumber uint64
	if err := json.Unmarshal(raw, &asNumber); err != nil {
		return 0, fmt.Errorf("invalid app version %s: %w", string(raw), err)
	}
	return asNumber, nil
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
