# Celestia upgrades with KSYNC

Guide for syncing Celestia on KYVE (`kyve-1`) across on-chain app upgrades (e.g. v3 → v4, v4 → v5) using KSYNC with standalone binaries.

## Requirements

- **Pre-upgrade binary** → `--binary` (e.g. celestia-app v3.10.4)
- **Post-upgrade binary** → `--upgrade-binary` (e.g. celestia-app v4 standalone)
- **`data/upgrade-info.json`** in the node home (see below)
- **Standalone binaries** — do not use the Celestia multiplexer with KSYNC (`--with-tendermint=false` is always passed by KSYNC)

Consensus engine for the post-upgrade binary is **auto-detected** from `version --long` (Celestia forks resolve to `CELESTIA-CORE-V38`). Override only if needed with `--upgrade-engine`.

## Celestia mainnet app versions and upgrade heights

Latest **standalone** release per major (from [celestia-app](https://github.com/celestiaorg/celestia-app) tags, Jun 2026):

| App major | Latest tag | On mainnet (`celestia`) |
|-----------|------------|-------------------------|
| v4 | **v4.1.0** | Active — use **≥ v4.1.0** before the v5 upgrade (see below) |
| v5 | v5.0.12 | Active |
| v6 | v6.4.10 | Active |
| v7 | — | **Skipped** on mainnet (bug in testnet) |
| v8 | v8.0.8 | Active (current head) |
| v9 | v9.0.4 | Released; **not yet activated** on mainnet |

Mainnet upgrade boundaries (verified via block headers). **`upgrade-info.json` height = signal height + 1** = first block whose header has the new `version.app`:

| Upgrade | Pre-upgrade `--binary` | Post-upgrade `--upgrade-binary` | `query signal upgrade` | **`upgrade-info.json`** | First block (new `app_ver`) |
|---------|------------------------|---------------------------------|------------------------|-------------------------|-----------------------------|
| v3 → v4 | v3.12.0 | v4.1.0 | 6680339 | **6680340** | 6680340 (`app_ver=4`) |
| v4 → v5 | **v4.1.0** (not v4.0.10) | v5.0.12 | 6748821 | **6748822** | 6748822 (`app_ver=5`) |
| v5 → v6 | v5.0.12 | v6.4.10 | 8662012 | **8662013** | 8662013 (`app_ver=6`) |
| v6 → v8 | v6.4.10 | v8.0.8 | 10960599 | **10960600** | 10960600 (`app_ver=8`) |
| v8 → v9 | v8.0.8 | v9.0.4 | TBD | TBD | not yet on mainnet |

**v4.1.0 is required for the v4 → v5 leg.** v4.0.10 uses `MainnetUpgradeHeightDelay = 100_800`; v4.1.0 ([PR #5342](https://github.com/celestiaorg/celestia-app/pull/5342)) sets it to **1 block** for the expedited v5 upgrade. At block **6748820** (`MsgTryUpgrade`), v4.0.10 writes the wrong signal upgrade height and produces a wrong app hash (`5AADE34E…` vs mainnet `2F93F70A…`).

## Build KSYNC

Celestia upgrade support is on branch `feat/celestia-v4-upgrade-support`. Build from source:

```bash
git clone https://github.com/Liver-23/ksync.git
cd ksync
git checkout feat/celestia-v4-upgrade-support

go mod download
make build
```

Install the binary:

```bash
cp build/ksync ~/go/bin/ksync
```

Or build directly with Go:

```bash
go build -o ~/go/bin/ksync ./cmd/ksync/
```

Verify:

```bash
~/go/bin/ksync version
```

## `upgrade-info.json` (required)

KSYNC reads `$HOME/data/upgrade-info.json` to know **when** to swap binaries.

```json
{"name":"v4","time":"0001-01-01T00:00:00Z","height":6680340}
```

| Field | Meaning |
|-------|---------|
| `name` | Upgrade name (matches cosmovisor folder `upgrades/<name>` if used) |
| `height` | **First block to apply with the post-upgrade binary** (not the signal query height) |

**Signal query vs `upgrade-info.json` height**

`celestia-appd query signal upgrade` reports the signal module `UpgradeHeight` (last block on the old app version). KSYNC must swap **one block later** — the first block whose header has the new `version.app` (see table above).

Formula: **`upgrade-info.json` height = signal height + 1`**

**Important:**

- Only **one** upcoming upgrade per file — not a list of future upgrades.
- **`--reset-all` deletes `data/`** — recreate this file after every reset.
- The Celestia app may overwrite the file when an on-chain upgrade runs; update it before the **next** migration.

Create after reset:

```bash
echo '{"name":"v4","time":"0001-01-01T00:00:00Z","height":6680340}' \
  > ~/.celestia-app/data/upgrade-info.json
```

## Flags

| Flag | Role |
|------|------|
| `--binary` | Pre-upgrade app (block-sync before upgrade height; state-sync for pre-upgrade snapshots) |
| `--upgrade-binary` | Post-upgrade app (swap at upgrade height; state-sync for post-upgrade snapshots) |
| `--upgrade-engine` | Optional override (default: auto-detect from `--upgrade-binary`) |

## What KSYNC does automatically

1. **State-sync** — uses `--binary` if snapshot height &lt; upgrade height; `--upgrade-binary` if snapshot height ≥ upgrade height.
2. **Block-sync** — uses `--binary` until the upgrade block; swaps to `--upgrade-binary` at `upgrade-info.json` height (in-process, no restart).
3. **Resume after restart** — if the node is already past the upgrade height, selects `--upgrade-binary` on startup (`PrepareForContinuation`).

## Recommended: one-shot sync

From a clean node through the upgrade to a target past the upgrade height:

```bash
~/go/bin/ksync serve-snapshots --opt-out \
  --binary="$HOME/.celestia-app/bin/v3.10.4/celestia-appd" \
  --upgrade-binary="$HOME/.celestia-app/cosmovisor/upgrades/v4/bin/celestia-appd-standalone" \
  --home="$HOME/.celestia-app" \
  --reset-all \
  --pruning=false \
  --keep-snapshots=false \
  --chain-id=kyve-1 \
  --storage-rest https://bundles.services.kyve.network \
  --snapshot-port=31878 \
  --skip-waiting \
  -l \
  -t 6680500
```

After `--reset-all`, create `upgrade-info.json` **before** or immediately after reset if KSYNC does not recreate it.

Expected logs:

- `using --binary for state-sync at height … (pre-upgrade snapshot)`
- `proactive upgrade swap for "v4" at height 6680340`
- `proactive upgrade swap completed, now using … with engine CELESTIA-CORE-V38`

## Multi-step workflow

| Step | Goal | Notes |
|------|------|--------|
| 1 | Sync to pre-upgrade height | `--reset-all`, `-t <height before upgrade>` |
| 2 | Cross upgrade and sync further | Same flags, **no** `--reset-all`, `-t <height after upgrade>` |
| 3 | Continue to head | Same flags — **no need to change `--binary`** |

On step 3 restart (same command as steps 1–2):

```
resuming past upgrade "v4" at height 6680340, using --upgrade-binary for block-sync from height …
```

## After the upgrade

**Option A — keep both flags** (useful if you may reset and sync from pre-upgrade snapshots again):

```bash
--binary=<pre-upgrade> --upgrade-binary=<post-upgrade>
```

**Option B — simplify** (post-upgrade only):

```bash
--binary=<post-upgrade-standalone>
```

`--upgrade-binary` is only needed when crossing an upgrade or restoring post-upgrade snapshots.

## Next migration (e.g. v4 → v5)

1. Install **v4.1.0** as `--binary`, **v5.0.12** as `--upgrade-binary` (see versions table).
2. Set `upgrade-info.json` to the **v5** swap height:
   ```json
   {"name":"v5","time":"0001-01-01T00:00:00Z","height":6748822}
   ```
3. Run `serve-snapshots` with the same pattern as above (one-shot or multi-step).
4. After v5 is live, update `upgrade-info.json` for the next row in the upgrade table (e.g. v5 → v6 at **8662013**).

## Process and port safety

Do **not** use broad `pkill` / `killall` on shared hosts — that can stop another user's node.

Before stopping a process, check ownership:

```bash
whoami
ps -o user=,pid=,args= -p <pid>
```

Only send signals to PIDs owned by your user. If a port (e.g. `31658`) is taken by another user, leave it alone and use a separate test home with a different `proxy_app` port:

```bash
mkdir -p /tmp/ksync-verify/config /tmp/ksync-verify/data
cp -a ~/.celestia-app/config/* /tmp/ksync-verify/config/
sed -i 's|31658|31659|g' /tmp/ksync-verify/config/config.toml
ln -sfn ~/.celestia-app/data /tmp/ksync-verify/data
CELESTIA_HOME=/tmp/ksync-verify …
```

## Troubleshooting

| Symptom | Likely cause |
|---------|----------------|
| `wrong Block.Header.AppHash` at ~6748821 (after block 6748820) | Pre-upgrade binary below **v4.1.0** (e.g. v4.0.10): wrong `MainnetUpgradeHeightDelay` at `MsgTryUpgrade` in block 6748820. Use **v4.1.0** for `--binary`. |
| `cannot import into non-IAVL store "icahost"` during state-sync | Wrong app binary for snapshot era, or `InitChain` ran before snapshot restore (use patched KSYNC; do not handshake before state-sync) |
| v4 `InitChain` / gov panic on empty chain | `--upgrade-binary` used for pre-upgrade state-sync — use `--binary` for pre-upgrade snapshots |
| No swap at upgrade height | Missing or wrong `upgrade-info.json` |
| Stuck after restart with v3 flags | Node past upgrade but old KSYNC — rebuild; ensure `upgrade-info.json` exists |
| `wrong Header.DataHash` after upgrade | Generic `COMETBFT-V38` instead of Celestia fork — use auto-detect or `CELESTIA-CORE-V38` |

## Backup tip

Keep a copy of `data/` at a known height before risky operations. DBs live under `~/.celestia-app/data/` (not the home root):

```bash
cp -a ~/.celestia-app/data ~/.celestia-app/data-pre-v5
```

Verify a backup before relying on it (height/app_hash should match mainnet at that height).

Restore without re-downloading:

```bash
rm -rf ~/.celestia-app/data
cp -a ~/.celestia-app/data-pre-v5 ~/.celestia-app/data
echo '{"name":"v5","time":"0001-01-01T00:00:00Z","height":6748822}' > ~/.celestia-app/data/upgrade-info.json
```

**Warning:** symlinking a backup's top-level `*.db` dirs into a test home mutates the backup in place. Use `cp -a` for isolated tests.
