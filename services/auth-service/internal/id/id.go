// Package id 生成会话/令牌用的随机标识。
package id

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
)

// Hex 返回 n 字节随机数据的 hex 字符串（长度 2n）。
func Hex(n int) (string, error) {
	if n <= 0 {
		return "", fmt.Errorf("invalid random length")
	}
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// RawURL 返回 n 字节随机数据的 base64url（无 padding）字符串。
func RawURL(n int) (string, error) {
	if n <= 0 {
		return "", fmt.Errorf("invalid random length")
	}
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
