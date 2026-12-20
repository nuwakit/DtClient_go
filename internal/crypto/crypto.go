// Package crypto 私钥加解密：严格对标 Android KeyStoreManager 的存储口径。
//
// Android 侧（com.dt.manager.KeyStoreManager）参数：
//
//	密文布局  Base64.StdEncoding( salt[16] | iv[12] | AES-GCM 密文(含 16 字节认证 tag) )
//	派        PBKDF2-HMAC-SHA256(password, salt, 65536 次, 256 位) → AES-256 密钥
//	加/解密   AES-256-GCM，12 字节 IV、128 位标签，AAD 为空
//	明文      私钥 hex 字符串（UTF-8 编码后加密）
//
// ⚠ 关键坑（务必遵守）：Android libcore 的 PBKDF2 把 char[] 密码按 UTF-8 转字节，
// 与标准 Oracle JDK 的 UTF-16BE 不同。这里派生一律用 []byte(password)（Go 字符串即 UTF-8），
// 否则 app 用同一密码解不开我们生成的密文。
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"

	"golang.org/x/crypto/pbkdf2"
)

// 与 Android 常量逐一对齐。
const (
	SaltLen    = 16
	IVLen      = 12
	Iterations = 65536
	KeyLen     = 32 // 256 位
)

var errShortCipher = errors.New("密文长度不足，疑似非本工具密文")

// DeriveKey PBKDF2-HMAC-SHA256 派生 AES-256 密钥（密码按 UTF-8，见包注释）。
func DeriveKey(password string, salt []byte) []byte {
	return pbkdf2.Key([]byte(password), salt, Iterations, KeyLen, sha256.New)
}

// Encrypt 加密一段文本（实际用来加密私钥 hex）。每次新随机 salt/iv，同明文同密码结果也不同。
func Encrypt(plain, password string) (string, error) {
	salt := make([]byte, SaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	iv := make([]byte, IVLen)
	if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	gcm, err := newGCM(DeriveKey(password, salt))
	if err != nil {
		return "", err
	}
	// Seal 追加 16 字节 tag → 与 Android cipherBody(密文||tag) 布局一致
	body := gcm.Seal(nil, iv, []byte(plain), nil)
	full := make([]byte, 0, SaltLen+IVLen+len(body))
	full = append(full, salt...)
	full = append(full, iv...)
	full = append(full, body...)
	return base64.StdEncoding.EncodeToString(full), nil
}

// Decrypt 解密一条密文。密码错误或密文被篡改会返回错误（GCM tag 校验失败）。
func Decrypt(cipherB64, password string) (string, error) {
	full, err := base64.StdEncoding.DecodeString(cipherB64)
	if err != nil {
		return "", err
	}
	if len(full) < SaltLen+IVLen {
		return "", errShortCipher
	}
	salt := full[:SaltLen]
	iv := full[SaltLen : SaltLen+IVLen]
	body := full[SaltLen+IVLen:]
	gcm, err := newGCM(DeriveKey(password, salt))
	if err != nil {
		return "", err
	}
	plain, err := gcm.Open(nil, iv, body, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	// 默认 nonceSize=12、tagSize=16，正好吻合 Android GCM 参数
	return cipher.NewGCM(block)
}

// IsPrivKey 看起来像明文私钥（64 位十六进制，可带 0x 前缀）。
func IsPrivKey(token string) bool {
	h := strings.TrimPrefix(strings.TrimPrefix(token, "0x"), "0X")
	if len(h) != 64 {
		return false
	}
	_, err := hex.DecodeString(h)
	return err == nil
}

// IsCiphertext 非明文私钥，且能 base64 解出 >= (salt+iv) 长度，则当作密文行。
func IsCiphertext(token string) bool {
	if IsPrivKey(token) {
		return false
	}
	raw, err := base64.StdEncoding.DecodeString(token)
	if err != nil {
		return false
	}
	return len(raw) >= SaltLen+IVLen
}
