# Celestia upgrades with KSYNC

Guide for syncing Celestia on KYVE (`kyve-1`) across on-chain app upgrades (e.g. v3 → v4, v4 → v5) using KSYNC with standalone binaries.

## Requirements

- **Pre-upgrade binary** → `--binary` (e.g. celestia-app v3.10.4)
- **Post-upgrade binary** → `--upgrade-binary` (e.g. celestia-app v4 standalone)
- **`data/upgrade-info.json`** in the node home (see below)
- **Standalone binaries** — do not use the Celestia multiplexer with KSYNC (`--with-tendermint=false` is always passed by KSYNC)

Consensus engine for the post-upgrade binary is **auto-detected** from `version --long` (Celestia forks resolve to `CELESTIA-CORE-V38`). Override only if needed with `--upgrade-engine`.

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
| `height` | Block height at which the upgrade executes |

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

1. Install v4 as `--binary`, v5 as `--upgrade-binary`.
2. Set `upgrade-info.json` to the **v5** height only:
   ```json
   {"name":"v5","time":"0001-01-01T00:00:00Z","height":H}
   ```
3. Run `serve-snapshots` with the same pattern as above (one-shot or multi-step).
4. After v5 is live, update or drop `upgrade-info.json` for the following upgrade.

## Troubleshooting

| Symptom | Likely cause |
|---------|----------------|
| `cannot import into non-IAVL store "icahost"` during state-sync | Wrong app binary for snapshot era, or `InitChain` ran before snapshot restore (use patched KSYNC; do not handshake before state-sync) |
| v4 `InitChain` / gov panic on empty chain | `--upgrade-binary` used for pre-upgrade state-sync — use `--binary` for pre-upgrade snapshots |
| No swap at upgrade height | Missing or wrong `upgrade-info.json` |
| Stuck after restart with v3 flags | Node past upgrade but old KSYNC — rebuild; ensure `upgrade-info.json` exists |
| `wrong Header.DataHash` after upgrade | Generic `COMETBFT-V38` instead of Celestia fork — use auto-detect or `CELESTIA-CORE-V38` |

## Backup tip

Keep a copy of `data/` at a known height before risky operations:

```bash
cp -r ~/.celestia-app/data ~/.celestia-app/data-bak
```

Restore without re-downloading:

```bash
rm -rf ~/.celestia-app/data && cp -r ~/.celestia-app/data-bak ~/.celestia-app/data
echo '{"name":"v4","time":"0001-01-01T00:00:00Z","height":6680340}' > ~/.celestia-app/data/upgrade-info.json
```
