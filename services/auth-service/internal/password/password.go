// Package password 实现与现有 Python 实现兼容的 scrypt 口令哈希。
package password

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"golang.org/x/crypto/scrypt"
)

const (
	// DefaultN/R/P 与 services/user-service 的 Python scrypt 参数保持一致。
	DefaultN = 1 << 14
	DefaultR = 8
	DefaultP = 1
	keyLen   = 32
	saltLen  = 16
)

// ErrWeakPassword 表示不符合口令策略。
var ErrWeakPassword = errors.New("密码需为 8-128 个字符且不能全为空白")

// Validate 校验口令策略（8-128 个 Unicode 字符，UTF-8 不超过 512 字节）。
func Validate(pw string) error {
	if !utf8.ValidString(pw) {
		return ErrWeakPassword
	}
	n := utf8.RuneCountInString(pw)
	if n < 8 || n > 128 || len(pw) > 512 {
		return ErrWeakPassword
	}
	if strings.TrimSpace(pw) == "" {
		return ErrWeakPassword
	}
	return nil
}

// Hash 生成 scrypt$n$r$p$salt_b64$digest_b64 格式的哈希。
// salt 与 digest 使用 URL-safe base64 无 padding，与 Python 现有格式逐字节兼容。
func Hash(pw string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	digest, err := scrypt.Key([]byte(pw), salt, DefaultN, DefaultR, DefaultP, keyLen)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf(
		"scrypt$%d$%d$%d$%s$%s",
		DefaultN, DefaultR, DefaultP,
		base64.RawURLEncoding.EncodeToString(salt),
		base64.RawURLEncoding.EncodeToString(digest),
	), nil
}

// Verify 校验口令。needsRehash 表示哈希参数低于当前目标参数，调用方可在登录成功后重算。
func Verify(stored, pw string) (ok bool, needsRehash bool) {
	parts := strings.Split(stored, "$")
	if len(parts) != 6 || parts[0] != "scrypt" {
		return false, false
	}
	n, err1 := strconv.Atoi(parts[1])
	r, err2 := strconv.Atoi(parts[2])
	p, err3 := strconv.Atoi(parts[3])
	if err1 != nil || err2 != nil || err3 != nil {
		return false, false
	}
	if n < 1<<10 || n > 1<<17 || n&(n-1) != 0 || r < 1 || r > 16 || p < 1 || p > 8 {
		return false, false
	}
	if int64(128)*int64(r)*int64(n) > 128*1024*1024 {
		return false, false
	}
	salt, err := base64.RawURLEncoding.DecodeString(parts[4])
	if err != nil || len(salt) < 8 || len(salt) > 64 {
		return false, false
	}
	expected, err := base64.RawURLEncoding.DecodeString(parts[5])
	if err != nil || len(expected) < 16 || len(expected) > 64 {
		return false, false
	}
	got, err := scrypt.Key([]byte(pw), salt, n, r, p, len(expected))
	if err != nil {
		return false, false
	}
	ok = subtle.ConstantTimeCompare(got, expected) == 1
	needsRehash = n < DefaultN || r < DefaultR || p < DefaultP
	return ok, needsRehash
}

var (
	dummyOnce sync.Once
	dummyHash string
)

// DummyVerify 对不存在账号执行一次固定成本校验，降低计时侧信道。
func DummyVerify(pw string) {
	dummyOnce.Do(func() {
		buf := make([]byte, 32)
		if _, err := rand.Read(buf); err == nil {
			if h, err := Hash(base64.RawURLEncoding.EncodeToString(buf)); err == nil {
				dummyHash = h
			}
		}
	})
	if dummyHash != "" {
		Verify(dummyHash, pw)
	}
}
