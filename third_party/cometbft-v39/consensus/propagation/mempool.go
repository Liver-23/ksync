package propagation

import "github.com/KYVENetwork/cometbft/v39/types"

type Mempool interface {
	GetTxByKey(key types.TxKey) (*types.CachedTx, bool)
}
