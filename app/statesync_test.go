package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/KYVENetwork/ksync/flags"
	"github.com/KYVENetwork/ksync/types"
)

func TestAppVersionFromSnapshotState(t *testing.T) {
	item := &types.SnapshotDataItem{}
	item.Value.State = json.RawMessage(`{"version":{"consensus":{"block":"11","app":"6"}}}`)

	got, err := appVersionFromSnapshot(item)
	if err != nil {
		t.Fatalf("appVersionFromSnapshot() error = %v", err)
	}
	if got != 6 {
		t.Fatalf("appVersionFromSnapshot() = %d, want 6", got)
	}
}

func TestAppVersionFromSnapshotBlockFallback(t *testing.T) {
	item := &types.SnapshotDataItem{}
	item.Value.Block = json.RawMessage(`{"header":{"version":{"block":"11","app":"5"},"height":"8000000"}}`)

	got, err := appVersionFromSnapshot(item)
	if err != nil {
		t.Fatalf("appVersionFromSnapshot() error = %v", err)
	}
	if got != 5 {
		t.Fatalf("appVersionFromSnapshot() = %d, want 5", got)
	}
}

func TestShouldUseUpgradeBinaryForSnapshotUsesAppVersionBetweenUpgrades(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	upgradeInfo := []byte(`{"name":"v8","height":10960600}`)
	if err := os.WriteFile(filepath.Join(home, "data", "upgrade-info.json"), upgradeInfo, 0o644); err != nil {
		t.Fatal(err)
	}

	prevUpgradeBinary := flags.UpgradeBinary
	flags.UpgradeBinary = "/home/celestia/.celestia-app/cosmovisor/upgrades/v6/bin/celestia-appd"
	defer func() { flags.UpgradeBinary = prevUpgradeBinary }()

	app := &CosmosApp{
		homePath:   home,
		binaryPath: "/home/celestia/.celestia-app/cosmovisor/upgrades/v5/bin/celestia-appd",
	}

	// Snapshot is in the v6 era, but upgrade-info.json already describes the next upgrade (v8).
	useUpgrade, err := app.shouldUseUpgradeBinaryForSnapshot(9000000, 6)
	if err != nil {
		t.Fatalf("shouldUseUpgradeBinaryForSnapshot() error = %v", err)
	}
	if !useUpgrade {
		t.Fatal("expected --upgrade-binary for a post-upgrade snapshot while upgrade-info.json points at a later upgrade")
	}
}

func TestShouldUseUpgradeBinaryForSnapshotKeepsBinaryInCurrentEra(t *testing.T) {
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	upgradeInfo := []byte(`{"name":"v8","height":10960600}`)
	if err := os.WriteFile(filepath.Join(home, "data", "upgrade-info.json"), upgradeInfo, 0o644); err != nil {
		t.Fatal(err)
	}

	prevUpgradeBinary := flags.UpgradeBinary
	flags.UpgradeBinary = "/home/celestia/.celestia-app/cosmovisor/upgrades/v8/bin/celestia-appd"
	defer func() { flags.UpgradeBinary = prevUpgradeBinary }()

	app := &CosmosApp{
		homePath:   home,
		binaryPath: "/home/celestia/.celestia-app/cosmovisor/upgrades/v6/bin/celestia-appd",
	}

	useUpgrade, err := app.shouldUseUpgradeBinaryForSnapshot(9000000, 6)
	if err != nil {
		t.Fatalf("shouldUseUpgradeBinaryForSnapshot() error = %v", err)
	}
	if useUpgrade {
		t.Fatal("expected --binary when snapshot app version matches the --binary era")
	}
}
