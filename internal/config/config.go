// Package config 存放链上常量、RPC 节点、合约地址与交易参数。
//
// 对标 Android dtClient 的 com.dt.model.FuntangConfig（凌烟阁决 / funtang.gg，Anubis 链）。
// 链 ID=6714，Gas 币是一枚 ERC20（原生 value 转账会被节点拒绝，故所有写入 value=0）。
package config

import "math/big"

// RPC 节点：按序轮换，单节点网络失败自动切下一个。
var RPCURLs = []string{
	"https://rpc.anubispace.org",
	"https://rpc1.anubispace.org",
	"https://rpc2.anubispace.org",
}

const (
	// ChainID 签交易写进 EIP-155，防跨链重放。
	ChainID int64 = 6714
	// BrowserURL 区块浏览器（日志展示用）。
	BrowserURL = "https://browser.anubispace.org"
	// RPCTimeoutSec 单次 RPC 请求超时（秒）。
	RPCTimeoutSec = 15

	// 合约地址（官网前端 chunk，链上 eth_call 实测验证）。
	ForgeAddr        = "0xffd94a765ff1067813d8714f651bceb744cf1111"
	FTAddr           = "0xfff115a7a3c811108ec4e1a7d2272a5e862e1111" // 游戏通证 FT（ERC20,18 位）
	ArenaAddr        = "0xff39bf97df2c382c967adb80356d516247441111" // 竞技场
	VestingAddr      = "0xff16531051a0d5f0b708fd23734908d9c4f81111" // 共建释放
	RewardLedgerAddr = "0xff17aacc42ba090486e4dd015460f9e3554b1111" // 竞技场奖励账本
	FLGNSAddr        = "0xffffbe730e2cde54d8928d36f547e41deb66aaaa"
	GasTokenAddr     = "0x83fd06F0846d9D90B3016bF670Efe2E0B11cDe14" // 手续费币（ERC20）

	// 竞技场常量（真实值以链上 entryFee()/getStamina() 为准，这里仅兜底/展示）。
	Decimals          = 18
	ArenaDailyStamina = 12

	// Gas limit（全链路固定，不估算）。
	GasLimitApprove         = 100_000
	GasLimitJoinGame        = 2_400_000
	GasLimitClaimArena      = 200_000
	GasLimitClaimVesting    = 200_000

	// 等回执策略。
	TxWaitPollSec = 2
	TxTimeoutSec  = 120
)

// 一次性换算的整数常量（18 位精度）。
var (
	// ArenaEntryFee 90 FT。
	ArenaEntryFee = mulAU(90)
	// ArenaApproveAmount 一次性授权 10000 FT。
	ArenaApproveAmount = mulAU(10000)
	// DecimalsBase = 10**18。
	DecimalsBase = new(big.Int).Exp(big.NewInt(10), big.NewInt(Decimals), nil)
)

func mulAU(n int64) *big.Int {
	return new(big.Int).Mul(big.NewInt(n), new(big.Int).Exp(big.NewInt(10), big.NewInt(Decimals), nil))
}
