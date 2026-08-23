package test

import (
	"github.com/KYVENetwork/cometbft/v39/libs/rand"
	"github.com/KYVENetwork/cometbft/v39/types"
)

func MakeNTxs(height, n int64) types.Txs {
	txs := make([]types.Tx, n)
	for i := range txs {
		txs[i] = types.Tx([]byte{byte(height), byte(i / 256), byte(i % 256)})
	}
	return txs
}

func MakeNTxsWithSize(height, n int, size int) types.Txs {
	txs := make([]types.Tx, n)
	for i := range txs {
		txs[i] = rand.Bytes(size)
	}
	return txs
}
