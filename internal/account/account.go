// Package account 从配置文件加载待处理账号：明文私钥与 Android 同口径密文都支持。
//
// 明文行格式（每行一个号，# 起注释；行内 # 之后当标签，可省略）：
//   0x私钥
//   0x私钥  # 主号A
// 私钥可带或不带 0x；地址由私钥现算，无需手填。
//
// 密文行：行首段是 Base64(salt16|iv12|GCM密文)（见 internal/crypto），加载时通过
// getPass 回调取加解密密码后解密。同一文件可明文行、密文行混排。
package account

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"dtclient/internal/crypto"
	"dtclient/internal/wallet"
)

// Account 一条账号（明文私钥 + 派生地址 + 展示标签）。
type Account struct {
	Priv    string
	Address string
	Label   string
}

// PassFunc 惰性提供加解密密码（首次遇到密文行时调用一次并缓存）。
type PassFunc func() (string, error)

// Load 仅加载明文私钥文件；遇到密文行会报错（请用 LoadWithPassword）。
func Load(path string) ([]*Account, error) {
	return LoadWithPassword(path, nil)
}

// LoadWithPassword 读取账号文件；遇密文行时用 getPass() 取密码解密（getPass 为 nil 则报错）。
func LoadWithPassword(path string, getPass PassFunc) ([]*Account, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("打开账号文件失败: %w（可复制 accounts.example.txt 为 accounts.txt 后填入私钥）", err)
	}
	defer f.Close()

	var out []*Account
	idx := 0
	cachedPw := ""
	pwReady := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		label := ""
		if i := strings.Index(line, "#"); i >= 0 {
			label = strings.TrimSpace(line[i+1:])
			line = strings.TrimSpace(line[:i])
		}
		if line == "" {
			continue
		}
		token := strings.Fields(line)[0]
		idx++
		if label == "" {
			label = fmt.Sprintf("%03d", idx)
		}
		priv, err := resolvePriv(token, getPass, &cachedPw, &pwReady)
		if err != nil {
			return nil, err
		}
		addr := wallet.Address(priv)
		if addr == "" {
			return nil, fmt.Errorf("第 %d 行私钥无法解析地址: %s", idx, priv)
		}
		out = append(out, &Account{Priv: priv, Address: addr, Label: label})
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// resolvePriv 把行首 token 解析成明文私钥 hex：明文直接用；密文用密码解。
func resolvePriv(token string, getPass PassFunc, cachedPw *string, pwReady *bool) (string, error) {
	if crypto.IsPrivKey(token) {
		return token, nil
	}
	if !crypto.IsCiphertext(token) {
		return "", fmt.Errorf("无法识别的私钥/密文：%s", shortToken(token))
	}
	if getPass == nil {
		return "", fmt.Errorf("账号文件含密文行，需通过 LoadWithPassword 提供加解密密码")
	}
	if !*pwReady {
		pw, err := getPass()
		if err != nil {
			return "", err
		}
		*cachedPw = pw
		*pwReady = true
	}
	priv, err := crypto.Decrypt(token, *cachedPw)
	if err != nil {
		return "", fmt.Errorf("密文解密失败（密码错误或密文损坏）：%v", err)
	}
	return priv, nil
}

// EncryptFile 把明文账号文件转成密文文件（对标 Android 存储口径），逐行加密并保留标签。
func EncryptFile(src, dst, password string) (int, error) {
	accs, err := Load(src)
	if err != nil {
		return 0, err
	}
	var b strings.Builder
	b.WriteString("# 本文件由 DtClient 加密生成，私钥以 Android 同口径密文存放（见 internal/crypto）。\n")
	b.WriteString("# 运行主程序选择对应任务时会提示输入加解密密码。\n\n")
	for _, a := range accs {
		ct, err := crypto.Encrypt(a.Priv, password)
		if err != nil {
			return 0, fmt.Errorf("加密 %s 失败：%v", a.Label, err)
		}
		fmt.Fprintf(&b, "%s  # %s\n", ct, a.Label)
	}
	if err := os.WriteFile(dst, []byte(b.String()), 0600); err != nil {
		return 0, err
	}
	return len(accs), nil
}

func shortToken(s string) string {
	if len(s) > 24 {
		return s[:24]
	}
	return s
}
