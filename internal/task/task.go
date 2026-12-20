// Package task 三个批量任务，逐一对应主界面三个按钮。
//
// 1. Enter         —— 批量入场：门禁 → 逐号 previewJoin 预检 →（按需）approve → joinGame(WithRewards)
// 2. ClaimArena    —— 批量领取竞技场奖励：claimable 预检 → claimArenaRewards
// 3. ClaimVesting  —— 统收释放（领共建 Vesting）：claimable 预检 → claim
//
// 断点语义与 Android 一致：逐号串行、单笔失败只记该号、已上链不回滚、revert 不重试；
// shouldStop() 在账号切换处检查，true 则打完当前号就收工。
package task

import (
	"fmt"
	"math/big"
	"time"

	"dtclient/internal/abi"
	"dtclient/internal/account"
	"dtclient/internal/config"
	"dtclient/internal/contract"
	"dtclient/internal/rpc"
	"dtclient/internal/wallet"
)

// Log 日志回调。
type Log func(keyNo, tag, msg string)

// Result 任务汇总。
type Result struct {
	OK   int
	Fail int
}

func pendingNonce(r *rpc.Rpc, addr string) (uint64, error) {
	return r.GetTransactionCount(addr, "pending")
}

// Enter 批量入场。
func Enter(r *rpc.Rpc, accs []*account.Account, gasPrice *big.Int, log Log, shouldStop func() bool) Result {
	var res Result
	log("", "ARENA", fmt.Sprintf("开始批量入场，共 %d 个号", len(accs)))

	if contract.CallPaused(r) {
		log("", "ARENA", "❌ 任务中止：游戏已暂停")
		return res
	}
	startTime := contract.CallVestingStartTime(r)
	if startTime.Sign() == 0 {
		log("", "ARENA", "❌ 任务中止：游戏未开放")
		return res
	}
	if startTime.Int64() > time.Now().Unix() {
		log("", "ARENA", "❌ 任务中止：未到开赛时间")
		return res
	}

	for _, a := range accs {
		if shouldStop != nil && shouldStop() {
			log("", "ARENA", "⏸ 已停止，剩余账号未入场（已上链的交易不回滚）")
			break
		}
		done := enterOne(r, a, gasPrice, true, startTime, log)
		if done {
			res.OK++
		} else {
			res.Fail++
		}
	}
	log("", "ARENA", fmt.Sprintf("批量入场结束：成功 %d 个，失败/跳过 %d 个", res.OK, res.Fail))
	return res
}

func enterOne(r *rpc.Rpc, a *account.Account, gasPrice *big.Int, pausedTask bool, startTask *big.Int, log Log) bool {
	p := contract.FetchPreview(r, a.Address, pausedTask, startTask)
	if reason := contract.PreviewJoin(p); reason != "" {
		log(a.Label, "ARENA", fmt.Sprintf("%s 跳过：%s", a.Label, reason))
		return false
	}
	nonce, err := pendingNonce(r, a.Address)
	if err != nil {
		log(a.Label, "ARENA", fmt.Sprintf("❌ %s 读取 nonce 失败：%v", a.Label, err))
		return false
	}
	credit := contract.CreditOf(p)
	cashNeeded := new(big.Int).Sub(p.EntryFee, credit)

	// ② 授权不足现金差额 → 一次性补 10000 FT，等回执后再入场
	if p.FTAllowance.Cmp(cashNeeded) < 0 {
		log(a.Label, "ARENA", fmt.Sprintf("%s 补授权 %s FT → 竞技场", a.Label, abi.FmtToken(config.ArenaApproveAmount)))
		if _, err := contract.DoApproveArena(r, a.Priv, nonce, gasPrice); err != nil {
			if rt, ok := contract.IsReverted(err); ok {
				log(a.Label, "ARENA", fmt.Sprintf("❌ %s approve 已上链但失败(revert)，tx=%s", a.Label, rt.TxHash))
			} else {
				log(a.Label, "ARENA", fmt.Sprintf("❌ %s approve 失败：%v", a.Label, err))
			}
			return false
		}
		nonce++
	} else {
		log(a.Label, "ARENA", fmt.Sprintf("%s 授权已足（%s FT）", a.Label, abi.FmtToken(p.FTAllowance)))
	}

	// ③ 入场
	var hash string
	if credit.Sign() > 0 {
		log(a.Label, "ARENA", fmt.Sprintf("%s 入场（奖励抵扣 %s FT，现金补 %s FT，体力剩余 %s）",
			a.Label, abi.FmtToken(credit), abi.FmtToken(cashNeeded), p.Stamina))
		hash, err = contract.DoJoinGameWithRewards(r, a.Priv, credit, nonce, gasPrice)
	} else {
		log(a.Label, "ARENA", fmt.Sprintf("%s 入场（%s FT，体力剩余 %s）", a.Label, abi.FmtToken(p.EntryFee), p.Stamina))
		hash, err = contract.DoJoinGame(r, a.Priv, nonce, gasPrice)
	}
	if err != nil {
		if rt, ok := contract.IsReverted(err); ok {
			log(a.Label, "ARENA", fmt.Sprintf("❌ %s joinGame 已上链但失败(revert)，tx=%s", a.Label, rt.TxHash))
		} else {
			log(a.Label, "ARENA", fmt.Sprintf("❌ %s joinGame 失败：%v", a.Label, err))
		}
		return false
	}
	log(a.Label, "ARENA", fmt.Sprintf("✅ 成功 tx=%s", hash))
	return true
}

// ClaimArena 批量领取竞技场奖励。
func ClaimArena(r *rpc.Rpc, accs []*account.Account, gasPrice *big.Int, log Log, shouldStop func() bool) Result {
	var res Result
	log("", "CLAIM", fmt.Sprintf("开始批量领取竞技场奖励，共 %d 个号", len(accs)))
	for _, a := range accs {
		if shouldStop != nil && shouldStop() {
			log("", "CLAIM", "⏸ 已停止，剩余账号未领取（已上链的交易不回滚）")
			break
		}
		claimable, err := contract.CallArenaClaimableStrict(r, a.Address)
		if err != nil {
			res.Fail++
			log(a.Label, "CLAIM", fmt.Sprintf("❌ %s claimable 查询失败：%v", a.Label, err))
			continue
		}
		if claimable.Sign() <= 0 {
			log(a.Label, "CLAIM", fmt.Sprintf("%s 无可领奖励，跳过", a.Label))
			continue
		}
		nonce, _ := pendingNonce(r, a.Address)
		log(a.Label, "CLAIM", fmt.Sprintf("%s 领取竞技场奖励 %s FT", a.Label, abi.FmtToken(claimable)))
		hash, err := contract.DoClaimArenaRewards(r, a.Priv, nonce, gasPrice)
		if err != nil {
			res.Fail++
			logRevert(a.Label, "CLAIM", "claimArenaRewards", err, log)
			continue
		}
		res.OK++
		log(a.Label, "CLAIM", fmt.Sprintf("✅ 领取 %s FT tx=%s", abi.FmtToken(claimable), hash))
	}
	log("", "CLAIM", fmt.Sprintf("批量领取结束：成功 %d 个，失败/跳过 %d 个", res.OK, res.Fail))
	return res
}

// ClaimVesting 统收释放（领共建 Vesting）。
func ClaimVesting(r *rpc.Rpc, accs []*account.Account, gasPrice *big.Int, log Log, shouldStop func() bool) Result {
	var res Result
	log("", "VESTING", fmt.Sprintf("开始批量领取共建释放，共 %d 个号", len(accs)))
	for _, a := range accs {
		if shouldStop != nil && shouldStop() {
			log("", "VESTING", "⏸ 已停止，剩余账号未领取（已上链的交易不回滚）")
			break
		}
		claimable, err := contract.CallClaimableStrict(r, a.Address)
		if err != nil {
			res.Fail++
			log(a.Label, "VESTING", fmt.Sprintf("❌ %s claimable 查询失败：%v", a.Label, err))
			continue
		}
		if claimable.Sign() <= 0 {
			log(a.Label, "VESTING", fmt.Sprintf("%s 无可领释放，跳过", a.Label))
			continue
		}
		nonce, _ := pendingNonce(r, a.Address)
		log(a.Label, "VESTING", fmt.Sprintf("%s 领取共建释放 %s FT", a.Label, abi.FmtToken(claimable)))
		hash, err := contract.DoClaimVesting(r, a.Priv, nonce, gasPrice)
		if err != nil {
			res.Fail++
			logRevert(a.Label, "VESTING", "claim", err, log)
			continue
		}
		res.OK++
		log(a.Label, "VESTING", fmt.Sprintf("✅ 领取 %s FT tx=%s", abi.FmtToken(claimable), hash))
	}
	log("", "VESTING", fmt.Sprintf("批量领取共建释放结束：成功 %d 个，失败/跳过 %d 个", res.OK, res.Fail))
	return res
}

func logRevert(label, tag, op string, err error, log Log) {
	if rt, ok := err.(*wallet.RevertedTx); ok {
		log(label, tag, fmt.Sprintf("❌ %s %s 已上链但失败(revert)，tx=%s", label, op, rt.TxHash))
		return
	}
	log(label, tag, fmt.Sprintf("❌ %s %s 失败：%v", label, op, err))
}
