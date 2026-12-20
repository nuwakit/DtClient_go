// Package abi 手写 ABI 工具：选择器现算、calldata 拼装、返回按字解码、代币格式化。
//
// 选择器唯一权威依据是 keccak256(函数签名)[:4]，不抄录 Java/JS 常量
// （本项目 Android 源码 SEL_JOIN_GAME 曾被截断为 7 位 hex，直接抄会踩坑）。
package abi

import (
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum/crypto"
)

// Selector 返回函数签名列前 4 字节。
func Selector(sig string) []byte {
	return crypto.Keccak256([]byte(sig))[:4]
}

// Word uint256 → 32 字节 hex（不含 0x），负数按补码取低 256 位。
func Word(v *big.Int) string {
	if v == nil {
		v = big.NewInt(0)
	}
	x := new(big.Int).Set(v)
	if x.Sign() < 0 {
		mod := new(big.Int).Lsh(big.NewInt(1), 256)
		x.Add(x, mod)
	}
	return fmt.Sprintf("%064x", x)
}

// AddrWord 地址 → 32 字节左补零字（去掉 0x）。
func AddrWord(addr string) string {
	a := strings.ToLower(strings.TrimPrefix(addr, "0x"))
	if len(a) != 40 {
		panic("非法地址长度: " + addr)
	}
	return strings.Repeat("0", 24) + a
}

// Calldata 拼 selector + 已编码参数，返回带 0x 的完整 data。
func Calldata(sig, argsHex string) string {
	return "0x" + hex.EncodeToString(Selector(sig)) + argsHex
}

// DecodeUint 从 eth_call 返回 hex 中取第 index 个 uint256 字。
func DecodeUint(dataHex string, index int) (*big.Int, error) {
	h := strings.TrimPrefix(strings.TrimPrefix(dataHex, "0x"), "0X")
	start := index * 64
	if start+64 > len(h) {
		return nil, fmt.Errorf("返回 hex 长度不足，取不到第 %d 个字", index)
	}
	v, ok := new(big.Int).SetString(h[start:start+64], 16)
	if !ok {
		return nil, fmt.Errorf("hex 解析失败: %q", h[start:start+64])
	}
	return v, nil
}

// FmtToken 18 位小数代币量转可读字符串（截断 6 位、去尾零）。
func FmtToken(wei *big.Int) string {
	if wei == nil {
		return "0"
	}
	base := new(big.Int).Exp(big.NewInt(10), big.NewInt(18), nil)
	neg := wei.Sign() < 0
	abs := new(big.Int).Abs(wei)
	whole := new(big.Int).Quo(abs, base)
	rem := new(big.Int).Mod(abs, base)
	frac6 := new(big.Int).Quo(rem, new(big.Int).Exp(big.NewInt(10), big.NewInt(12), nil))
	text := fmt.Sprintf("%d.%06d", whole, frac6)
	text = strings.TrimRight(text, "0")
	text = strings.TrimRight(text, ".")
	if neg && text != "0" {
		text = "-" + text
	}
	return text
}
