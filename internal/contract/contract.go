// Package contract Arena / Token(ERC20) / Vesting 的只读查询与写入。
//
// 对标 Android 的 ArenaContractApi / TokenContractApi / VestingContractApi：
// 只读走 eth_call，容错版失败按 0（预检“宁可少打不可错打”），严格版失败抛异常；
// 写入复用 wallet.SendAndWait，gasLimit 全固定。选择器一律 keccak 现算。
package contract

import (
	"math/big"
	"time"

	"dtclient/internal/abi"
	"dtclient/internal/config"
	"dtclient/internal/rpc"
	"dtclient/internal/wallet"
)

// 函数签名（选择器由 keccak 现算）。
const (
	sigJoinGame         = "joinGame()"
	sigJoinGameRewards  = "joinGameWithRewards(uint256)"
	sigGetStamina       = "getStamina(address)"
	sigEntryFee         = "entryFee()"
	sigInQueue          = "inQueue(address)"
	sigHasJoined        = "hasJoined(address)"
	sigPaused           = "paused()"
	sigStartTime        = "startTime()"
	sigArenaClaimable   = "arenaClaimableOf(address)"
	sigClaimArenaReward = "claimArenaRewards()"
	sigBalanceOf        = "balanceOf(address)"
	sigAllowance        = "allowance(address,address)"
	sigApprove          = "approve(address,uint256)"
	sigClaim            = "claim()"
	sigGetClaimable     = "getClaimable(address)"
)

// ---------- 只读 ----------

func readUintStrict(r *rpc.Rpc, to, sig, addr string) (*big.Int, error) {
	args := ""
	if addr != "" {
		args = abi.AddrWord(addr)
	}
	hexv, err := r.CallContract(to, abi.Calldata(sig, args))
	if err != nil {
		return nil, err
	}
	return abi.DecodeUint(hexv, 0)
}

func readUintSafe(r *rpc.Rpc, to, sig, addr string) *big.Int {
	v, err := readUintStrict(r, to, sig, addr)
	if err != nil {
		return big.NewInt(0)
	}
	return v
}

func readBool(r *rpc.Rpc, to, sig, addr string) bool {
	return readUintSafe(r, to, sig, addr).Sign() != 0
}

// CallPaused 合约是否暂停。
func CallPaused(r *rpc.Rpc) bool { return readBool(r, config.ArenaAddr, sigPaused, "") }

// CallVestingStartTime Vesting.startTime()：0=未开放，>now=未到开赛。
func CallVestingStartTime(r *rpc.Rpc) *big.Int {
	return readUintSafe(r, config.VestingAddr, sigStartTime, "")
}

// CallEntryFee 入场费（wei），查失败回退常量。
func CallEntryFee(r *rpc.Rpc) *big.Int {
	v := readUintSafe(r, config.ArenaAddr, sigEntryFee, "")
	if v.Sign() == 0 {
		return new(big.Int).Set(config.ArenaEntryFee)
	}
	return v
}

// CallStamina 当前可用体力。
func CallStamina(r *rpc.Rpc, addr string) *big.Int {
	return readUintSafe(r, config.ArenaAddr, sigGetStamina, addr)
}

// CallInQueue 是否在等待队列。
func CallInQueue(r *rpc.Rpc, addr string) bool {
	return readBool(r, config.ArenaAddr, sigInQueue, addr)
}

// CallHasJoined 是否已参与当前场。
func CallHasJoined(r *rpc.Rpc, addr string) bool {
	return readBool(r, config.ArenaAddr, sigHasJoined, addr)
}

// CallArenaClaimable RewardLedger 可领竞技场奖励（容错）。
func CallArenaClaimable(r *rpc.Rpc, addr string) *big.Int {
	return readUintSafe(r, config.RewardLedgerAddr, sigArenaClaimable, addr)
}

// CallArenaClaimableStrict 严格版：查询失败抛异常。
func CallArenaClaimableStrict(r *rpc.Rpc, addr string) (*big.Int, error) {
	return readUintStrict(r, config.RewardLedgerAddr, sigArenaClaimable, addr)
}

// CallBalance 任意 ERC20 balanceOf。
func CallBalance(r *rpc.Rpc, token, owner string) *big.Int {
	return readUintSafe(r, token, sigBalanceOf, owner)
}

// CallAllowance 任意 ERC20 allowance(owner,spender)。
func CallAllowance(r *rpc.Rpc, token, owner, spender string) (*big.Int, error) {
	data := abi.Calldata(sigAllowance, abi.AddrWord(owner)+abi.AddrWord(spender))
	hexv, err := r.CallContract(token, data)
	if err != nil {
		return nil, err
	}
	return abi.DecodeUint(hexv, 0)
}

// CallClaimableStrict Vesting.getClaimable 严格版。
func CallClaimableStrict(r *rpc.Rpc, addr string) (*big.Int, error) {
	return readUintStrict(r, config.VestingAddr, sigGetClaimable, addr)
}

// ---------- 预检 ----------

// JoinPreview 单地址入场预检快照。
type JoinPreview struct {
	EntryFee         *big.Int
	Stamina          *big.Int
	InQueue          bool
	HasJoined        bool
	Paused           bool
	VestingStartTime *big.Int
	FTBalance        *big.Int
	FTAllowance      *big.Int
	ArenaClaimable   *big.Int
}

// FetchPreview 拉齐只读快照（暂停/开赛由任务级透传）。
func FetchPreview(r *rpc.Rpc, addr string, pausedTask bool, vestingStartTask *big.Int) *JoinPreview {
	allow, _ := CallAllowance(r, config.FTAddr, addr, config.ArenaAddr)
	return &JoinPreview{
		EntryFee:         CallEntryFee(r),
		Stamina:          CallStamina(r, addr),
		InQueue:          CallInQueue(r, addr),
		HasJoined:        CallHasJoined(r, addr),
		Paused:           pausedTask,
		VestingStartTime: vestingStartTask,
		FTBalance:        CallBalance(r, config.FTAddr, addr),
		FTAllowance:      allow,
		ArenaClaimable:   CallArenaClaimable(r, addr),
	}
}

// CreditOf 奖励可抵扣入场费部分 = min(arenaClaimable, entryFee)。
func CreditOf(p *JoinPreview) *big.Int {
	if p.ArenaClaimable.Cmp(p.EntryFee) < 0 {
		return new(big.Int).Set(p.ArenaClaimable)
	}
	return new(big.Int).Set(p.EntryFee)
}

// PreviewJoin 基于快照判定能否入场，返回 "" 表示可入，否则中文原因。
func PreviewJoin(p *JoinPreview) string {
	if p == nil {
		return "预检失败"
	}
	if p.Paused {
		return "游戏已暂停"
	}
	if p.VestingStartTime.Sign() == 0 {
		return "游戏未开放"
	}
	if p.VestingStartTime.Int64() > time.Now().Unix() {
		return "未到开赛时间"
	}
	if p.InQueue {
		return "已在等待队列"
	}
	if p.HasJoined {
		return "已参与当前对局"
	}
	if p.Stamina.Sign() == 0 {
		return "今日体力已用完"
	}
	credit := CreditOf(p)
	cashNeeded := new(big.Int).Sub(p.EntryFee, credit)
	if p.FTBalance.Cmp(cashNeeded) < 0 {
		extra := ""
		if credit.Sign() > 0 {
			extra = "（奖励可抵 " + abi.FmtToken(credit) + "）"
		}
		return "FT 余额不足 " + abi.FmtToken(cashNeeded) + extra
	}
	return ""
}

// ---------- 写入 ----------

// DoApproveArena 授权 Arena 花 FT（一次性 10000）。
func DoApproveArena(r *rpc.Rpc, priv string, nonce uint64, gasPrice *big.Int) (string, error) {
	data := abi.Calldata(sigApprove, abi.AddrWord(config.ArenaAddr)+abi.Word(config.ArenaApproveAmount))
	return wallet.SendAndWait(r, priv, nonce, gasPrice, config.GasLimitApprove, config.FTAddr, data)
}

// DoJoinGame 全额现金入场。
func DoJoinGame(r *rpc.Rpc, priv string, nonce uint64, gasPrice *big.Int) (string, error) {
	return wallet.SendAndWait(r, priv, nonce, gasPrice, config.GasLimitJoinGame, config.ArenaAddr, abi.Calldata(sigJoinGame, ""))
}

// DoJoinGameWithRewards 带奖励抵扣入场。
func DoJoinGameWithRewards(r *rpc.Rpc, priv string, arenaAmount *big.Int, nonce uint64, gasPrice *big.Int) (string, error) {
	data := abi.Calldata(sigJoinGameRewards, abi.Word(arenaAmount))
	return wallet.SendAndWait(r, priv, nonce, gasPrice, config.GasLimitJoinGame, config.ArenaAddr, data)
}

// DoClaimArenaRewards 领竞技场奖励（打 RewardLedger）。
func DoClaimArenaRewards(r *rpc.Rpc, priv string, nonce uint64, gasPrice *big.Int) (string, error) {
	return wallet.SendAndWait(r, priv, nonce, gasPrice, config.GasLimitClaimArena, config.RewardLedgerAddr, abi.Calldata(sigClaimArenaReward, ""))
}

// DoClaimVesting 领共建释放（打 Vesting）。
func DoClaimVesting(r *rpc.Rpc, priv string, nonce uint64, gasPrice *big.Int) (string, error) {
	return wallet.SendAndWait(r, priv, nonce, gasPrice, config.GasLimitClaimVesting, config.VestingAddr, abi.Calldata(sigClaim, ""))
}

// IsReverted 判断错误是否为已上链 revert。
func IsReverted(err error) (*wallet.RevertedTx, bool) {
	if rt, ok := err.(*wallet.RevertedTx); ok {
		return rt, true
	}
	return nil, false
}
