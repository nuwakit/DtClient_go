// DtClient 命令行批量工具：复刻主界面三个按钮（批量入场 / 批量领取 / 统收释放）。
//
// 用法：
//   go run . [accounts.txt]      // 或 go build 后运行 dtclient.exe [accounts.txt]
// 先在 accounts.txt 放明文私钥（见 accounts.example.txt）。运行中按 Ctrl+C 会在
// 当前账号处理完后停止后续账号（已上链交易不回滚）。
package main

import (
	"bufio"
	"fmt"
	"math/big"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/term"

	"dtclient/internal/account"
	"dtclient/internal/rpc"
	"dtclient/internal/task"
)

func logStd(keyNo, tag, msg string) {
	fmt.Printf("[%s] %s\n", tag, msg)
}

func confirm(reader *bufio.Reader, prompt string) bool {
	fmt.Print(prompt + " (y/N): ")
	line, _ := reader.ReadString('\n')
	return strings.TrimSpace(strings.ToLower(line)) == "y"
}

// readPasswordLine 从终端隐藏读取一行密码（回车结束）。
func readPasswordLine(prompt string) (string, error) {
	fmt.Print(prompt)
	b, err := term.ReadPassword(int(syscall.Stdin))
	fmt.Println()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(b)), nil
}

func runOne(reader *bufio.Reader, name string, fn func(*rpc.Rpc, []*account.Account, *big.Int, task.Log, func() bool) task.Result, r *rpc.Rpc, accs []*account.Account, gasPrice *big.Int, stop *bool) {
	fmt.Printf("\n>>> %s：账号 %d 个\n", name, len(accs))
	if !confirm(reader, "确认执行？") {
		fmt.Println("已取消。")
		return
	}
	*stop = false
	fn(r, accs, gasPrice, logStd, func() bool { return *stop })
}

// encOne 把当前明文账号文件逐行加密写出到 <name>.enc.txt（对标 Android 私钥密文格式）。
func encOne(path string) {
	pw1, err := readPasswordLine("设置加解密密码: ")
	if err != nil || pw1 == "" {
		fmt.Println("密码为空，已取消。")
		return
	}
	pw2, _ := readPasswordLine("再次输入确认: ")
	if pw1 != pw2 {
		fmt.Println("两次密码不一致，已取消。")
		return
	}
	dst := strings.TrimSuffix(path, ".txt") + ".enc.txt"
	n, err := account.EncryptFile(path, dst, pw1)
	if err != nil {
		fmt.Printf("加密失败：%v\n", err)
		return
	}
	fmt.Printf("已加密 %d 个号 → %s（把该文件作为账号文件运行即可，会提示输入密码）\n", n, dst)
}

func main() {
	path := "accounts.txt"
	if len(os.Args) > 1 {
		path = os.Args[1]
	} else {
		exe, _ := os.Executable()
		path = filepath.Join(filepath.Dir(exe), "accounts.txt")
	}
	// 若当前目录有 accounts.txt 优先用它
	if _, err := os.Stat("accounts.txt"); err == nil {
		path = "accounts.txt"
	}

	r := rpc.New()
	url, err := r.Dial()
	if err != nil {
		fmt.Printf("节点连接失败：%v\n", err)
		return
	}
	cid, _ := r.ChainID()
	fmt.Printf("已连接节点：%s (chainId=%d)\n", url, cid)

	// Ctrl+C 置停止标记（当前号跑完后收工），避免直接杀进程留下半截。
	stop := false
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	go func() {
		for range sigCh {
			stop = true
			fmt.Println("\n已收到停止请求（当前账号处理完后中止）……")
		}
	}()

	reader := bufio.NewReader(os.Stdin)
	running := true
	for running {
		fmt.Println("\n===== DtClient 批量工具 =====")
		getPass := func() (string, error) { return readPasswordLine("请输入加解密密码（仅用于密文行）: ") }
		accs, err := account.LoadWithPassword(path, getPass)
		if err != nil {
			fmt.Printf("加载账号失败：%v\n", err)
		} else {
			fmt.Printf("账号文件：%s（%d 个号）\n", path, len(accs))
		}
		fmt.Println("  1) 批量入场（竞技场）")
		fmt.Println("  2) 批量领取（竞技场奖励）")
		fmt.Println("  3) 统收释放（共建 Vesting）")
		fmt.Println("  4) 把当前明文账号文件加密（对标 Android 私钥密文格式）")
		fmt.Println("  0) 退出")
		fmt.Print("请选择: ")
		choiceLine, _ := reader.ReadString('\n')
		choice := strings.TrimSpace(choiceLine)
		if choice == "0" {
			running = false
			continue
		}
		if choice == "4" {
			encOne(path)
			continue
		}
		if choice != "1" && choice != "2" && choice != "3" {
			continue
		}
		if len(accs) == 0 {
			fmt.Printf("没有可处理的账号，请先编辑 %s\n", path)
			continue
		}
		gasPrice, err := r.GasPrice()
		if err != nil {
			fmt.Printf("读取 gasPrice 失败：%v\n", err)
			continue
		}
		switch choice {
		case "1":
			runOne(reader, "批量入场", task.Enter, r, accs, gasPrice, &stop)
		case "2":
			runOne(reader, "批量领取竞技场奖励", task.ClaimArena, r, accs, gasPrice, &stop)
		case "3":
			runOne(reader, "统收释放（共建）", task.ClaimVesting, r, accs, gasPrice, &stop)
		}
	}
}
