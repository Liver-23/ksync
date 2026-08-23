# Local celestia-core v0.39 fork

Vendored from `github.com/celestiaorg/celestia-core@v0.39.30` with the Go module
path rewritten to `github.com/KYVENetwork/cometbft/v39` so it can live alongside
the existing `github.com/cometbft/cometbft` → celestia-core v0.38 replace used by
`engines/celestia-core-v38`.

Used by `engines/celestia-core-v39` for Celestia app v6+ (celestia-core 0.39).

Do not re-run a naive `sed` rewrite of `github.com/cometbft/cometbft` — that also
mangles `github.com/cometbft/cometbft-db`.

Protobuf paths are rewritten from `proto/tendermint` to `proto/cometbft/v39` with
registration names `cometbft.v39.*` so they do not collide with celestia-core v38
(`tendermint.*`) in the same ksync binary.
