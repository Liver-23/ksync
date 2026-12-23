package app

import (
	"fmt"
	"github.com/KYVENetwork/ksync/app/genesis"
	"github.com/KYVENetwork/ksync/app/source"
	"github.com/KYVENetwork/ksync/engines/celestia-core-v34"
	celestia_core_v38 "github.com/KYVENetwork/ksync/engines/celestia-core-v38"
	celestia_core_v39 "github.com/KYVENetwork/ksync/engines/celestia-core-v39"
	"github.com/KYVENetwork/ksync/engines/cometbft-v37"
	"github.com/KYVENetwork/ksync/engines/cometbft-v38"
	"github.com/KYVENetwork/ksync/engines/tendermint-v34"
	"github.com/KYVENetwork/ksync/flags"
	"github.com/KYVENetwork/ksync/logger"
	"github.com/KYVENetwork/ksync/metrics"
	"github.com/KYVENetwork/ksync/types"
	"github.com/KYVENetwork/ksync/utils"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

type CosmosApp struct {
	binaryPath          string
	blockSyncBinaryPath string
	isCosmovisor        bool
	isStoryProtocol     bool
	homePath            string
	chainRest           string
	upgradeSwapped      bool
	usingUpgradeBinary  bool

	cmd *exec.Cmd

	Genesis         *genesis.Genesis
	Source          *source.Source
	ConsensusEngine types.Engine
}

func NewCosmosApp() (*CosmosApp, error) {
	app := &CosmosApp{}

	if err := app.LoadBinaryPath(); err != nil {
		return nil, fmt.Errorf("failed to load binary path: %w", err)
	}

	if err := app.LoadHomePath(); err != nil {
		return nil, fmt.Errorf("failed to load home path from binary: %w", err)
	}

	if err := app.LoadChainRest(); err != nil {
		return nil, fmt.Errorf("failed to load chain rest endpoint: %w", err)
	}

	if err := app.LoadConsensusEngine(); err != nil {
		return nil, fmt.Errorf("failed to load consensus engine from binary: %w", err)
	}

	appGenesis, err := genesis.NewGenesis(app.GetHomePath())
	if err != nil {
		return nil, fmt.Errorf("failed to init genesis: %w", err)
	}

	app.Genesis = appGenesis

	appSource, err := source.NewSource(app.Genesis.GetChainId())
	if err != nil {
		return nil, fmt.Errorf("failed to init source: %w", err)
	}

	app.Source = appSource

	return app, nil
}

func (app *CosmosApp) GetBinaryPath() string {
	return app.binaryPath
}

func (app *CosmosApp) GetHomePath() string {
	return app.homePath
}

func (app *CosmosApp) GetChainRest() string {
	return app.chainRest
}

func (app *CosmosApp) IsCosmovisor() bool {
	return app.isCosmovisor
}

func (app *CosmosApp) IsStoryProtocol() bool {
	return app.isStoryProtocol
}

func (app *CosmosApp) IsReset() bool {
	return app.ConsensusEngine.GetHeight() == 0
}

func (app *CosmosApp) GetContinuationHeight() int64 {
	height := app.ConsensusEngine.GetHeight() + 1
	if height == 1 {
		return app.Genesis.GetInitialHeight()
	}

	return height
}

func (app *CosmosApp) AutoSelectBinaryVersion(height int64) error {
	if !flags.AutoSelectBinaryVersion {
		return nil
	}

	if !app.isCosmovisor {
		return fmt.Errorf("cannot auto-select version because binary is not cosmovisor")
	}

	upgradeName, err := app.Source.GetUpgradeNameForHeight(height)
	if err != nil {
		return fmt.Errorf("failed to get upgrade name for height %d: %w", height, err)
	}

	upgradePath := fmt.Sprintf("%s/cosmovisor/upgrades/%s", app.homePath, upgradeName)
	if upgradeName == "genesis" {
		upgradePath = fmt.Sprintf("%s/cosmovisor/genesis", app.homePath)
	}

	if _, err := os.Stat(upgradePath); err != nil {
		return fmt.Errorf("upgrade \"%s\" not installed in cosmovisor", upgradeName)
	}

	symlinkPath := fmt.Sprintf("%s/cosmovisor/current", app.homePath)

	if _, err := os.Lstat(symlinkPath); err == nil {
		if err := os.Remove(symlinkPath); err != nil {
			return fmt.Errorf("failed to remove symlink from path %s: %w", symlinkPath, err)
		}
	}

	logger.Logger.Debug().Str("upgradePath", upgradePath).Str("symlinkPath", symlinkPath).Msg("created symlink to upgrade directory")

	if err := os.Symlink(upgradePath, symlinkPath); err != nil {
		return fmt.Errorf("failed to create symlink to upgrade directory: %w", err)
	}

	logger.Logger.Info().Msgf("selected binary version \"%s\" from height %d for cosmovisor", upgradeName, height)
	return app.LoadConsensusEngine()
}

// PrepareForContinuation selects the correct app binary when resuming block-sync.
// If the next block to apply is at or past the upgrade height, --upgrade-binary is used
// automatically so a manual restart with a different --binary is not required.
func (app *CosmosApp) PrepareForContinuation(continuationHeight int64) error {
	if err := app.AutoSelectBinaryVersion(continuationHeight); err != nil {
		return err
	}

	if flags.UpgradeBinary == "" {
		return nil
	}

	useUpgrade, reason, err := app.shouldUseUpgradeBinaryForContinuation(continuationHeight)
	if err != nil {
		return err
	}

	if !useUpgrade {
		app.logContinuationBinaryDecision(continuationHeight, false, reason)
		return nil
	}

	upgradeResolved, err := exec.LookPath(flags.UpgradeBinary)
	if err != nil {
		return fmt.Errorf("failed to resolve --upgrade-binary: %w", err)
	}

	if app.binaryPath == upgradeResolved {
		if err := app.loadConsensusEngineForUpgrade(); err != nil {
			return fmt.Errorf("failed to load post-upgrade consensus engine: %w", err)
		}

		app.upgradeSwapped = true
		logger.Logger.Info().Msgf(
			"continuation using --upgrade-binary %q with engine %s (%s, from height %d)",
			app.binaryPath,
			app.ConsensusEngine.GetName(),
			reason,
			continuationHeight,
		)
		return nil
	}

	previousBinary := app.binaryPath
	previousEngine := app.ConsensusEngine.GetName()

	logger.Logger.Info().Msgf(
		"continuation switching app binary: %q (%s) -> --upgrade-binary (%s, from height %d)",
		previousBinary,
		previousEngine,
		reason,
		continuationHeight,
	)

	if err := app.applyBinaryPath(upgradeResolved); err != nil {
		return fmt.Errorf("failed to apply upgrade binary: %w", err)
	}

	if err := app.loadConsensusEngineForUpgrade(); err != nil {
		return fmt.Errorf("failed to load post-upgrade consensus engine: %w", err)
	}

	app.upgradeSwapped = true
	logger.Logger.Info().Msgf(
		"continuation swap completed, now using %q with engine %s",
		app.binaryPath,
		app.ConsensusEngine.GetName(),
	)
	return nil
}

func (app *CosmosApp) shouldUseUpgradeBinaryForContinuation(continuationHeight int64) (bool, string, error) {
	upgrade, upgradeErr := utils.ReadUpgradeInfo(app.homePath)
	if upgradeErr == nil && continuationHeight >= upgrade.Height {
		return true, fmt.Sprintf("%q at height %d", upgrade.Name, upgrade.Height), nil
	}

	// upgrade-info.json tracks the *next* cosmovisor upgrade (e.g. v8 @ 10960600).
	// When resuming between upgrades (e.g. v6 era at 8665000), detect from the chain.
	height := app.ConsensusEngine.GetHeight()
	if height == 0 {
		return false, "", nil
	}

	chainAppVersion, err := app.ConsensusEngine.GetChainAppVersion()
	if err != nil {
		return false, "", fmt.Errorf("failed to read chain app version: %w", err)
	}

	return app.shouldUseUpgradeBinaryForAppVersion(chainAppVersion, height)
}

func (app *CosmosApp) shouldUseUpgradeBinaryForAppVersion(appVersion uint64, height int64) (bool, string, error) {
	binaryMajor, ok := utils.InferCosmovisorAppMajor(app.binaryPath)
	if !ok {
		upgradeMajor, upgradeOK := utils.InferCosmovisorAppMajor(flags.UpgradeBinary)
		if !upgradeOK {
			return false, "", fmt.Errorf(
				"cannot infer app major from --binary %q (use a cosmovisor upgrades/vN/ path)",
				app.binaryPath,
			)
		}

		if appVersion >= upgradeMajor {
			return true, fmt.Sprintf(
				"chain app version %d at height %d is at or past --upgrade-binary era (v%d)",
				appVersion,
				height,
				upgradeMajor,
			), nil
		}

		return false, fmt.Sprintf(
			"chain app version %d at height %d is below --upgrade-binary era (v%d)",
			appVersion,
			height,
			upgradeMajor,
		), nil
	}

	if appVersion > binaryMajor {
		return true, fmt.Sprintf(
			"chain app version %d at height %d exceeds --binary era (v%d)",
			appVersion,
			height,
			binaryMajor,
		), nil
	}

	return false, fmt.Sprintf(
		"chain app version %d at height %d matches --binary era (v%d)",
		appVersion,
		height,
		binaryMajor,
	), nil
}

func (app *CosmosApp) logContinuationBinaryDecision(continuationHeight int64, useUpgrade bool, reason string) {
	height := app.ConsensusEngine.GetHeight()
	chainAppVersion, err := app.ConsensusEngine.GetChainAppVersion()
	if err != nil {
		logger.Logger.Info().Msgf(
			"continuation binary decision at height %d: use --binary %q (%s)",
			continuationHeight,
			app.binaryPath,
			reason,
		)
		return
	}

	binaryMajor, ok := utils.InferCosmovisorAppMajor(app.binaryPath)
	if !ok {
		binaryMajor = 0
	}

	upgradeInfo := "unavailable"
	if upgrade, err := utils.ReadUpgradeInfo(app.homePath); err == nil {
		upgradeInfo = fmt.Sprintf("%q@%d", upgrade.Name, upgrade.Height)
	}

	if useUpgrade {
		return
	}

	logger.Logger.Info().Msgf(
		"continuation keeping --binary %q (store height %d, chain app version %d, --binary era v%d, next upgrade-info %s; %s)",
		app.binaryPath,
		height,
		chainAppVersion,
		binaryMajor,
		upgradeInfo,
		reason,
	)
}

func (app *CosmosApp) HasCompletedUpgradeSwap() bool {
	return app.upgradeSwapped
}

func (app *CosmosApp) CanProactiveUpgrade() bool {
	if flags.UpgradeBinary != "" {
		return true
	}

	upgrade, err := utils.ReadUpgradeInfo(app.homePath)
	if err != nil {
		return false
	}

	upgradePath := fmt.Sprintf("%s/cosmovisor/upgrades/%s", app.homePath, upgrade.Name)
	if _, err := os.Stat(upgradePath); err == nil {
		return true
	}

	return app.isCosmovisor
}

func (app *CosmosApp) PrepareProactiveUpgrade(snapshotInterval int64) error {
	if app.upgradeSwapped {
		return nil
	}

	upgrade, err := utils.ReadUpgradeInfo(app.homePath)
	if err != nil {
		return fmt.Errorf("failed to read upgrade info: %w", err)
	}

	logger.Logger.Info().Msgf("proactive upgrade swap for %q at height %d", upgrade.Name, upgrade.Height)

	app.StopAll()

	if err := app.switchToUpgradeBinary(upgrade.Name); err != nil {
		return err
	}

	if err := app.loadConsensusEngineForUpgrade(); err != nil {
		return fmt.Errorf("failed to load post-upgrade consensus engine: %w", err)
	}

	if err := app.StartAll(snapshotInterval); err != nil {
		return fmt.Errorf("failed to start post-upgrade app: %w", err)
	}

	if err := app.ConsensusEngine.PrepareBlockExecutor(); err != nil {
		return fmt.Errorf("failed to prepare post-upgrade block executor: %w", err)
	}

	app.upgradeSwapped = true
	logger.Logger.Info().Msgf("proactive upgrade swap completed, now using %q with engine %s", app.binaryPath, app.ConsensusEngine.GetName())
	return nil
}

func (app *CosmosApp) switchToUpgradeBinary(upgradeName string) error {
	if flags.UpgradeBinary != "" {
		binaryPath, err := exec.LookPath(flags.UpgradeBinary)
		if err != nil {
			return fmt.Errorf("failed to resolve --upgrade-binary: %w", err)
		}

		app.binaryPath = binaryPath
		app.isCosmovisor = strings.HasSuffix(binaryPath, "cosmovisor")
		logger.Logger.Info().Msgf("selected upgrade binary %q", binaryPath)
		return nil
	}

	upgradePath := fmt.Sprintf("%s/cosmovisor/upgrades/%s", app.homePath, upgradeName)
	if _, err := os.Stat(upgradePath); err != nil {
		return fmt.Errorf("upgrade %q not found at %s (set --upgrade-binary)", upgradeName, upgradePath)
	}

	symlinkPath := fmt.Sprintf("%s/cosmovisor/current", app.homePath)
	if _, err := os.Lstat(symlinkPath); err == nil {
		if err := os.Remove(symlinkPath); err != nil {
			return fmt.Errorf("failed to remove cosmovisor current symlink: %w", err)
		}
	}

	if err := os.Symlink(upgradePath, symlinkPath); err != nil {
		return fmt.Errorf("failed to update cosmovisor current symlink: %w", err)
	}

	binDir := fmt.Sprintf("%s/bin", upgradePath)
	preferredNames := []string{"celestia-appd-standalone", "celestia-appd"}
	if flags.DaemonName != "" {
		preferredNames = append([]string{flags.DaemonName}, preferredNames...)
	}

	for _, name := range preferredNames {
		candidate := fmt.Sprintf("%s/%s", binDir, name)
		if info, err := os.Stat(candidate); err == nil && !info.IsDir() && info.Mode()&0111 != 0 {
			app.binaryPath = candidate
			app.isCosmovisor = false
			logger.Logger.Info().Msgf("selected upgrade binary %q from cosmovisor", candidate)
			return nil
		}
	}

	entries, err := os.ReadDir(binDir)
	if err != nil {
		return fmt.Errorf("failed to read upgrade bin directory: %w", err)
	}

	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}

		candidate := fmt.Sprintf("%s/%s", binDir, entry.Name())
		if info, err := os.Stat(candidate); err == nil && info.Mode()&0111 != 0 {
			app.binaryPath = candidate
			app.isCosmovisor = false
			logger.Logger.Info().Msgf("selected upgrade binary %q from cosmovisor", candidate)
			return nil
		}
	}

	return fmt.Errorf("no executable found in %s", binDir)
}

func (app *CosmosApp) StartAll(snapshotInterval int64) error {
	// we close the dbs again before starting the actual cosmos app
	// because on some versions the cosmos app accesses the blockstore.db,
	// during the boot phase, although it should not do that. So if we would not
	// close the dbs before starting the cosmos app binary it would panic
	if err := app.ConsensusEngine.CloseDBs(); err != nil {
		return fmt.Errorf("failed to close dbs in engine: %w", err)
	}

	if err := app.StartBinary(snapshotInterval); err != nil {
		return fmt.Errorf("failed to start app: %w", err)
	}

	// we start the proxy app before opening the dbs since
	// when the proxy app completes we can be sure that the
	// app binary has fully booted
	if err := app.ConsensusEngine.StartProxyApp(); err != nil {
		return fmt.Errorf("failed to start proxy app: %w", err)
	}

	if err := app.ConsensusEngine.OpenDBs(); err != nil {
		return fmt.Errorf("failed to open dbs in engine: %w", err)
	}

	return nil
}

func (app *CosmosApp) StopAll() {
	// we do not return on error here since we are shutting the
	// application down anyway and ensure that everything else
	// can get closed
	if err := app.ConsensusEngine.StopProxyApp(); err != nil {
		logger.Logger.Error().Msgf("failed to stop proxy app: %s", err)
	}

	if err := app.ConsensusEngine.CloseDBs(); err != nil {
		logger.Logger.Error().Msgf("failed to close dbs in engine: %s", err)
	}

	app.StopBinary()
}

func (app *CosmosApp) RestartAll(snapshotInterval int64) error {
	app.StopAll()
	return app.StartAll(snapshotInterval)
}

func (app *CosmosApp) StartBinary(snapshotInterval int64) error {
	if app.cmd != nil {
		return nil
	}

	cmd := exec.Command(app.binaryPath)
	libraryPath := app.getLDLibraryPath()
	cmd.Env = append(os.Environ(), fmt.Sprintf("LD_LIBRARY_PATH=%s", libraryPath))

	if app.isCosmovisor {
		cmd.Args = append(cmd.Args, "run")
		cmd.Env = append(cmd.Env, "COSMOVISOR_DISABLE_LOGS=true", "UNSAFE_SKIP_BACKUP=true")

		if flags.DaemonName != "" && flags.DaemonHome != "" {
			cmd.Env = append(cmd.Env, fmt.Sprintf("DAEMON_NAME=%s", flags.DaemonName), fmt.Sprintf("DAEMON_HOME=%s", flags.DaemonHome))
		}
	}

	cmd.Args = append(cmd.Args, "start",
		"--home",
		app.homePath,
		"--with-tendermint=false",
		"--address",
		app.ConsensusEngine.GetProxyAppAddress(),
	)

	if flags.Debug {
		cmd.Args = append(cmd.Args, "--log_level", "debug")
	}

	if snapshotInterval > 0 {
		cmd.Args = append(
			cmd.Args,
			"--state-sync.snapshot-interval",
			strconv.FormatInt(snapshotInterval, 10),
		)

		if flags.Pruning {
			cmd.Args = append(
				cmd.Args,
				"--pruning",
				"custom",
				"--pruning-keep-recent",
				strconv.FormatInt(utils.SnapshotPruningWindowFactor*snapshotInterval, 10),
				"--pruning-interval",
				"10",
			)

			if flags.KeepSnapshots {
				cmd.Args = append(
					cmd.Args,
					"--state-sync.snapshot-keep-recent",
					"0",
				)
			} else {
				cmd.Args = append(
					cmd.Args,
					"--state-sync.snapshot-keep-recent",
					strconv.FormatInt(utils.SnapshotPruningWindowFactor, 10),
				)
			}
		} else {
			cmd.Args = append(
				cmd.Args,
				"--state-sync.snapshot-keep-recent",
				"0",
				"--pruning",
				"nothing",
			)
		}
	}

	cmd.Args = append(cmd.Args, strings.Split(flags.AppFlags, ",")...)

	if flags.AppLogs {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	}

	logger.Logger.Info().Msgf("starting cosmos app %q", app.binaryPath)

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start cosmos app: %w", err)
	}

	logger.Logger.Debug().Strs("args", cmd.Args).Str("LD_LIBRARY_PATH", libraryPath).Int("processId", cmd.Process.Pid).Msg("app binary started")

	app.cmd = cmd
	return nil
}

func (app *CosmosApp) StartBinaryP2P() error {
	if app.cmd != nil {
		return nil
	}

	cmd := exec.Command(app.binaryPath)
	libraryPath := app.getLDLibraryPath()
	cmd.Env = append(os.Environ(), fmt.Sprintf("LD_LIBRARY_PATH=%s", libraryPath))

	if app.isCosmovisor {
		cmd.Args = append(cmd.Args, "run")
		cmd.Env = append(cmd.Env, "COSMOVISOR_DISABLE_LOGS=true")

		if flags.DaemonName != "" && flags.DaemonHome != "" {
			cmd.Env = append(cmd.Env, fmt.Sprintf("DAEMON_NAME=%s", flags.DaemonName), fmt.Sprintf("DAEMON_HOME=%s", flags.DaemonHome))
		}
	}

	cmd.Args = append(cmd.Args, "start",
		"--home",
		app.homePath,
		"--p2p.pex=false",
		"--p2p.persistent_peers",
		"",
		"--p2p.private_peer_ids",
		"",
		"--p2p.unconditional_peer_ids",
		"",
	)

	if flags.Debug {
		cmd.Args = append(cmd.Args, "--log_level", "debug")
	}

	cmd.Args = append(cmd.Args, strings.Split(flags.AppFlags, ",")...)

	if flags.AppLogs {
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
	}

	logger.Logger.Info().Msgf("starting cosmos app %q in p2p mode", app.binaryPath)

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start cosmos app: %w", err)
	}

	logger.Logger.Debug().Strs("args", cmd.Args).Str("LD_LIBRARY_PATH", libraryPath).Int("processId", cmd.Process.Pid).Msg("app binary started")

	app.cmd = cmd
	return nil
}

func (app *CosmosApp) StopBinary() {
	if app.cmd == nil {
		return
	}

	// if KSYNC received an interrupt we can be sure that the subprocess
	// received it too so we don't need to stop it
	if metrics.GetInterrupt() {
		return
	}

	// ensure that we don't stop any other process in the goroutine below
	// after this method returns
	pId := app.cmd.Process.Pid
	logger.Logger.Debug().Int("processId", pId).Msg("stopping app binary")

	defer func() {
		app.cmd = nil
	}()

	// we try multiple times to send a SIGTERM signal to the app because
	// not every time the app properly receives it, therefore we try until the
	// app actually exits
	go func() {
		for app.cmd != nil && pId == app.cmd.Process.Pid {
			logger.Logger.Debug().Int("processId", app.cmd.Process.Pid).Msg("sending SIGTERM signal to binary process")
			_ = app.cmd.Process.Signal(syscall.SIGTERM)
			time.Sleep(5 * time.Second)
		}
	}()

	if _, err := app.cmd.Process.Wait(); err != nil {
		logger.Logger.Error().Msgf("failed to wait for process with id %d to be terminated: %s", app.cmd.Process.Pid, err)
	}

	logger.Logger.Debug().Int("processId", app.cmd.Process.Pid).Msg("app binary stopped")
	return
}

func (app *CosmosApp) LoadBinaryPath() error {
	if err := app.applyBinaryPath(flags.BinaryPath); err != nil {
		return err
	}

	app.blockSyncBinaryPath = app.binaryPath
	app.isCosmovisor = strings.HasSuffix(app.binaryPath, "cosmovisor")
	app.isStoryProtocol = strings.HasSuffix(app.binaryPath, "storyd")

	logger.Logger.Info().Msgf("loaded app binary %q", app.binaryPath)
	return nil
}

func (app *CosmosApp) LoadHomePath() error {
	if flags.HomePath != "" {
		app.homePath = flags.HomePath
		return nil
	}

	cmd := exec.Command(app.binaryPath)
	cmd.Env = append(os.Environ(), fmt.Sprintf("LD_LIBRARY_PATH=%s", app.getLDLibraryPath()))

	if app.isCosmovisor {
		cmd.Args = append(cmd.Args, "run")
		cmd.Env = append(cmd.Env, "COSMOVISOR_DISABLE_LOGS=true")

		if flags.DaemonName != "" && flags.DaemonHome != "" {
			cmd.Env = append(cmd.Env, fmt.Sprintf("DAEMON_NAME=%s", flags.DaemonName), fmt.Sprintf("DAEMON_HOME=%s", flags.DaemonHome))
		}
	}

	cmd.Args = append(cmd.Args, "start", "--help")

	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed to get output of binary: %w", err)
	}

	// determine if app is story protocol by looking at default home path
	if strings.Contains(string(out), ".story") {
		app.isStoryProtocol = true
	}

	// here we search for a specific line in the binary output when simply
	// executed without arguments. In the output, the default home path
	// is printed, which is parsed and used by KSYNC
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, "--home") {
			if strings.Count(line, "\"") != 2 {
				return fmt.Errorf("failed to find home flag in binary output")
			}

			app.homePath = strings.Split(line, "\"")[1]
			logger.Logger.Info().Msgf("loaded home path \"%s\" from app binary", app.homePath)
			return nil
		}
	}

	return fmt.Errorf("failed to find home path in binary output")
}

func (app *CosmosApp) LoadChainRest() (err error) {
	app.chainRest, err = func() (string, error) {
		if flags.ChainRest != "" {
			return strings.TrimSuffix(flags.ChainRest, "/"), nil
		}

		switch flags.ChainId {
		case utils.ChainIdMainnet:
			return utils.RestEndpointMainnet, nil
		case utils.ChainIdKaon:
			return utils.RestEndpointKaon, nil
		case utils.ChainIdKorellia:
			return utils.RestEndpointKorellia, nil
		default:
			return "", fmt.Errorf("flag --chain-id has to be either \"%s\", \"%s\" or \"%s\"", utils.ChainIdMainnet, utils.ChainIdKaon, utils.ChainIdKorellia)
		}
	}()

	if err != nil {
		return err
	}

	logger.Logger.Info().Msgf("loaded chain rest endpoint \"%s\"", app.GetChainRest())
	return nil
}

func (app *CosmosApp) LoadConsensusEngine() error {
	// if there is already a consensus engine running we close the dbs
	// before loading a new one
	if app.ConsensusEngine != nil {
		if err := app.ConsensusEngine.CloseDBs(); err != nil {
			return fmt.Errorf("failed to close dbs in engine: %w", err)
		}
	}

	if app.isStoryProtocol {
		engine, err := cometbft_v38.NewEngine(app.homePath)
		if err != nil {
			return fmt.Errorf("failed to create engine: %w", err)
		}

		app.ConsensusEngine = engine
		return nil
	}

	out, err := app.runVersionLong(app.binaryPath)
	if err != nil {
		return err
	}

	engine, err := app.engineFromVersionLong(out, app.binaryPath, flags.Engine)
	if err != nil {
		return err
	}

	app.ConsensusEngine = engine
	logger.Logger.Info().Msgf("loaded consensus engine %q", app.ConsensusEngine.GetName())
	return nil
}

func (app *CosmosApp) runVersionLong(binaryPath string) ([]byte, error) {
	cmd := exec.Command(binaryPath)
	cmd.Env = append(os.Environ(), fmt.Sprintf("LD_LIBRARY_PATH=%s", app.getLDLibraryPathForBinary(binaryPath)))

	if strings.HasSuffix(binaryPath, "cosmovisor") {
		cmd.Args = append(cmd.Args, "run")
		cmd.Env = append(cmd.Env, "COSMOVISOR_DISABLE_LOGS=true")

		if flags.DaemonName != "" && flags.DaemonHome != "" {
			cmd.Env = append(cmd.Env, fmt.Sprintf("DAEMON_NAME=%s", flags.DaemonName), fmt.Sprintf("DAEMON_HOME=%s", flags.DaemonHome))
		}
	}

	cmd.Args = append(cmd.Args, "version", "--long")

	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("failed to get output of binary %q: %w", binaryPath, err)
	}

	return out, nil
}

func (app *CosmosApp) detectEngineFromBinary(binaryPath string) (string, error) {
	out, err := app.runVersionLong(binaryPath)
	if err != nil {
		return "", err
	}

	name, err := app.detectEngineNameFromVersionLong(out)
	if err == nil {
		return name, nil
	}

	return app.detectEngineNameFromTendermintVersion(binaryPath)
}

func (app *CosmosApp) detectEngineNameFromVersionLong(out []byte) (string, error) {
	// Prefer cometbft over tendermint: celestia-app v4 lists a legacy tendermint
	// replace for v0.34 even though the active consensus is cometbft v0.38.
	for _, engine := range []string{"github.com/cometbft/cometbft@v", "github.com/tendermint/tendermint@v"} {
		for _, line := range strings.Split(string(out), "\n") {
			if !strings.Contains(line, fmt.Sprintf("- %s", engine)) {
				continue
			}

			dependency := strings.Split(strings.ReplaceAll(strings.Split(line, " => ")[len(strings.Split(line, " => "))-1], "- ", ""), "@v")
			if len(dependency) < 2 {
				continue
			}

			version := dependency[1]
			isCelestia := strings.Contains(line, "celestia-core") || strings.Contains(line, "celestiaorg")

			switch {
			case strings.Contains(version, "0.34.") && strings.Contains(dependency[0], "celestia-core"):
				return utils.EngineCelestiaCoreV34, nil
			case strings.Contains(version, "0.34."):
				return utils.EngineTendermintV34, nil
			case strings.Contains(version, "0.37."):
				return utils.EngineCometBFTV37, nil
			case strings.Contains(version, "0.39.") && isCelestia:
				return utils.EngineCelestiaCoreV39, nil
			case strings.Contains(version, "0.38.") && isCelestia:
				return utils.EngineCelestiaCoreV38, nil
			case strings.Contains(version, "0.38."):
				return utils.EngineCometBFTV38, nil
			default:
				return "", fmt.Errorf("failed to find engine in binary dependencies")
			}
		}
	}

	return "", fmt.Errorf("failed to find engine in binary dependencies")
}

func (app *CosmosApp) detectEngineNameFromTendermintVersion(binaryPath string) (string, error) {
	cmd := exec.Command(binaryPath)
	cmd.Env = append(os.Environ(), fmt.Sprintf("LD_LIBRARY_PATH=%s", app.getLDLibraryPathForBinary(binaryPath)))

	if strings.HasSuffix(binaryPath, "cosmovisor") {
		cmd.Args = append(cmd.Args, "run")
		cmd.Env = append(cmd.Env, "COSMOVISOR_DISABLE_LOGS=true")
	}

	cmd.Args = append(cmd.Args, "tendermint", "version")

	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("failed to get output of binary %q: %w", binaryPath, err)
	}

	for _, engine := range []string{"tendermint", "Tendermint", "CometBFT"} {
		for _, line := range strings.Split(string(out), "\n") {
			if !strings.Contains(line, engine) {
				continue
			}

			version := strings.Split(line, ": ")[1]

			switch {
			case strings.Contains(version, "0.34."):
				return utils.EngineTendermintV34, nil
			case strings.Contains(version, "0.37."):
				return utils.EngineCometBFTV37, nil
			case strings.Contains(version, "0.38."):
				return utils.EngineCometBFTV38, nil
			default:
				return "", fmt.Errorf("failed to find engine in binary dependencies")
			}
		}
	}

	return "", fmt.Errorf("failed to find engine in binary dependencies")
}

func (app *CosmosApp) engineFromVersionLong(out []byte, binaryPath, explicitEngine string) (types.Engine, error) {
	if explicitEngine != "" {
		return app.newEngineByName(explicitEngine)
	}

	name, err := app.detectEngineNameFromVersionLong(out)
	if err == nil {
		return app.newEngineByName(name)
	}

	name, err = app.detectEngineNameFromTendermintVersion(binaryPath)
	if err != nil {
		return nil, err
	}

	return app.newEngineByName(name)
}

func (app *CosmosApp) newEngineByName(name string) (types.Engine, error) {
	switch strings.ToUpper(name) {
	case utils.EngineCelestiaCoreV34:
		return celestia_core_v34.NewEngine(app.homePath)
	case utils.EngineCelestiaCoreV38, "CELESTIA-CORE", "CELESTIA":
		return celestia_core_v38.NewEngine(app.homePath)
	case utils.EngineCelestiaCoreV39:
		return celestia_core_v39.NewEngine(app.homePath)
	case utils.EngineCometBFTV37, "COMETBFT37":
		return cometbft_v37.NewEngine(app.homePath)
	case utils.EngineCometBFTV38, "COMETBFT38", "COMETBFT":
		return cometbft_v38.NewEngine(app.homePath)
	case utils.EngineTendermintV34, "TENDERMINT":
		return tendermint_v34.NewEngine(app.homePath)
	default:
		return nil, fmt.Errorf("unknown engine %q", name)
	}
}

// loadConsensusEngineForUpgrade loads the post-upgrade engine by inspecting
// --upgrade-binary. When --upgrade-engine is set it must match the detected engine.
func (app *CosmosApp) loadConsensusEngineForUpgrade() error {
	if flags.UpgradeBinary == "" {
		return app.loadConsensusEngineWithOverride(flags.UpgradeEngine)
	}

	resolved, err := exec.LookPath(flags.UpgradeBinary)
	if err != nil {
		return fmt.Errorf("failed to resolve --upgrade-binary: %w", err)
	}

	detected, err := app.detectEngineFromBinary(resolved)
	if err != nil {
		return fmt.Errorf("failed to detect engine from --upgrade-binary %q: %w", resolved, err)
	}

	engineToUse := detected
	if flags.UpgradeEngine != "" {
		explicit := strings.ToUpper(flags.UpgradeEngine)
		if explicit != detected {
			return fmt.Errorf(
				"--upgrade-engine %q does not match engine %q detected from --upgrade-binary",
				explicit,
				detected,
			)
		}
		engineToUse = explicit
	} else {
		logger.Logger.Info().Msgf("auto-detected upgrade engine %q from --upgrade-binary", detected)
	}

	return app.loadConsensusEngineWithOverride(engineToUse)
}

// loadConsensusEngineWithOverride loads the engine for the current binary.
// When explicitEngine is empty, the engine is auto-detected from version --long.
func (app *CosmosApp) loadConsensusEngineWithOverride(explicitEngine string) error {
	previousEngine := flags.Engine
	if explicitEngine != "" {
		flags.Engine = explicitEngine
	} else {
		flags.Engine = ""
	}

	err := app.LoadConsensusEngine()
	flags.Engine = previousEngine
	return err
}

func (app *CosmosApp) getLDLibraryPathForBinary(binaryPath string) string {
	if strings.HasSuffix(binaryPath, "cosmovisor") {
		upgradeFolder, err := os.Readlink(fmt.Sprintf("%s/cosmovisor/current", app.homePath))
		if err != nil {
			return ""
		}

		return fmt.Sprintf("%s/bin", upgradeFolder)
	}

	path := strings.Split(binaryPath, "/")
	if len(path) == 0 {
		result, _ := os.Getwd()
		return result
	}

	return strings.Join(path[:len(path)-1], "/")
}

func (app *CosmosApp) getLDLibraryPath() string {
	return app.getLDLibraryPathForBinary(app.binaryPath)
}
