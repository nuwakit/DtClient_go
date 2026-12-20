// Package wallet 私钥签名、广播、等回执（EIP-155 legacy 交易）。
//
// value 固定 0（本链写入都不带原生币，带上会被节点按“余额不足”拒）。
// revert（回执 status!=0x1）与超时分开：RevertedTx 供业务识别“已上链但失败、不可重试”。
package wallet

import (
	"bytes"
	"crypto/ecdsa"
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"

	"dtclient/internal/config"
	"dtclient/internal/rpc"
)

// RevertedTx 交易已上链但执行失败（status!=0x1）。
type RevertedTx struct {
	TxHash  string
	GasUsed *big.Int
}

func (e *RevertedTx) Error() string { return "tx reverted, hash=" + e.TxHash }

// FromHex 私钥 hex → ECDSA 私钥。
func FromHex(priv string) (*ecdsa.PrivateKey, error) {
	return crypto.HexToECDSA(strings.TrimPrefix(priv, "0x"))
}

// Address 由私钥派生 checksum 地址（带 0x）。
func Address(priv string) string {
	key, err := FromHex(priv)
	if err != nil {
		return ""
	}
	return crypto.PubkeyToAddress(key.PublicKey).Hex()
}

// Sign 签一笔 legacy 交易，返回 (rawTxHex, txHash)。
func Sign(priv string, nonce uint64, gasPrice *big.Int, gasLimit uint64, to string, data []byte) (string, string, error) {
	key, err := FromHex(priv)
	if err != nil {
		return "", "", fmt.Errorf("私钥非法: %w", err)
	}
	toAddr := common.HexToAddress(to)
	tx := types.NewTx(&types.LegacyTx{
		Nonce:    nonce,
		GasPrice: gasPrice,
		Gas:      gasLimit,
		To:       &toAddr,
		Value:    big.NewInt(0),
		Data:     data,
	})
	signer := types.LatestSignerForChainID(big.NewInt(config.ChainID))
	signed, err := types.SignTx(tx, signer, key)
	if err != nil {
		return "", "", err
	}
	var buf bytes.Buffer
	if err := signed.EncodeRLP(&buf); err != nil {
		return "", "", err
	}
	rawHex := "0x" + hex.EncodeToString(buf.Bytes())
	return rawHex, signed.Hash().Hex(), nil
}

func isAlreadyInFlight(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "already known") || strings.Contains(m, "already imported") ||
		strings.Contains(m, "known transaction") || strings.Contains(m, "same hash")
}

// Broadcast 广播；节点回 already known/imported 视为已在链上，返回 ""（上层用本地 hash 继续等）。
func Broadcast(r *rpc.Rpc, rawHex string) (string, error) {
	h, err := r.SendRawTransaction(rawHex)
	if err != nil {
		if isAlreadyInFlight(err.Error()) {
			return "", nil
		}
		return "", err
	}
	return h, nil
}

// WaitReceipt 轮询等回执：成功返回 hash；status!=0x1 抛 RevertedTx；超时抛错。
func WaitReceipt(r *rpc.Rpc, txHash string) (string, error) {
	maxCnt := config.TxTimeoutSec / config.TxWaitPollSec
	for i := 0; i < maxCnt; i++ {
		rc, err := r.GetTransactionReceipt(txHash)
		if err != nil {
			return "", err
		}
		if rc != nil {
			if !rc.OK() {
				var gas *big.Int
				if rc.GasUsed != "" {
					gas, _ = new(big.Int).SetString(strings.TrimPrefix(rc.GasUsed, "0x"), 16)
				}
				return txHash, &RevertedTx{TxHash: txHash, GasUsed: gas}
			}
			return txHash, nil
		}
		time.Sleep(time.Duration(config.TxWaitPollSec) * time.Second)
	}
	return txHash, fmt.Errorf("wait receipt timeout, hash=%s", txHash)
}

// SendAndWait 签名 → 广播 → 等回执一气完成，返回 txHash。
func SendAndWait(r *rpc.Rpc, priv string, nonce uint64, gasPrice *big.Int, gasLimit uint64, to, dataHex string) (string, error) {
	raw, txHash, err := Sign(priv, nonce, gasPrice, gasLimit, to, common.FromHex(dataHex))
	if err != nil {
		return "", err
	}
	rpcHash, err := Broadcast(r, raw)
	if err != nil {
		return "", err
	}
	if rpcHash != "" {
		txHash = rpcHash
	}
	return WaitReceipt(r, txHash)
}
