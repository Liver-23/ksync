package celestia_core_v38

import (
	abciTypes "github.com/cometbft/cometbft/abci/types"
	cometCfg "github.com/cometbft/cometbft/config"
	cometP2P "github.com/cometbft/cometbft/p2p"
	cometTypes "github.com/cometbft/cometbft/types"
)

type Block = cometTypes.Block
type Snapshot = abciTypes.Snapshot
type Config = cometCfg.Config
type GenesisDoc = cometTypes.GenesisDoc

type Transport struct {
	nodeInfo cometP2P.NodeInfo
}

func (t *Transport) Listeners() []string {
	return []string{}
}

func (t *Transport) IsListening() bool {
	return false
}

func (t *Transport) NodeInfo() cometP2P.NodeInfo {
	return t.nodeInfo
}
