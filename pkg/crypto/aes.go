// Package crypto 提供无内部依赖的加解密原语，供凭据落盘等场景安全复用。
package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
)

const aes256KeyLength = 32

var (
	// ErrInvalidAESKeyLength 表示传入的 AES-256 密钥长度不等于 32 字节。
	ErrInvalidAESKeyLength = errors.New("crypto: AES-256 key must be exactly 32 bytes")
	// ErrInvalidCiphertext 表示密文格式非法、长度不足或完整性校验失败。
	ErrInvalidCiphertext = errors.New("crypto: invalid or corrupted ciphertext")
)

// EncryptAESGCM 使用 32 字节 AES-256 密钥与随机 12 字节 Nonce 执行 AES-GCM 加密，
// 返回标准 Base64 编码的 nonce|ciphertext。
func EncryptAESGCM(aesKey []byte, plaintext string) (string, error) {
	if len(aesKey) != aes256KeyLength {
		return "", fmt.Errorf("%w: got %d bytes", ErrInvalidAESKeyLength, len(aesKey))
	}

	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return "", fmt.Errorf("create aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create gcm: %w", err)
	}

	nonce := make([]byte, gcm.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate gcm nonce: %w", err)
	}

	sealed := gcm.Seal(nonce, nonce, []byte(plaintext), nil)
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// DecryptAESGCM 使用 32 字节 AES-256 密钥解密由 EncryptAESGCM 产出的 Base64 密文。
// 任意字节篡改或错误密钥都会触发 GCM 认证失败并返回包裹 ErrInvalidCiphertext 的错误。
func DecryptAESGCM(aesKey []byte, cipherB64 string) (string, error) {
	if len(aesKey) != aes256KeyLength {
		return "", fmt.Errorf("%w: got %d bytes", ErrInvalidAESKeyLength, len(aesKey))
	}

	raw, err := base64.StdEncoding.DecodeString(cipherB64)
	if err != nil {
		return "", fmt.Errorf("%w: base64 decode: %w", ErrInvalidCiphertext, err)
	}

	block, err := aes.NewCipher(aesKey)
	if err != nil {
		return "", fmt.Errorf("create aes cipher: %w", err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("create gcm: %w", err)
	}

	nonceSize := gcm.NonceSize()
	if len(raw) < nonceSize {
		return "", fmt.Errorf("%w: ciphertext shorter than nonce", ErrInvalidCiphertext)
	}

	nonce, ciphertext := raw[:nonceSize], raw[nonceSize:]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", fmt.Errorf("%w: gcm open: %w", ErrInvalidCiphertext, err)
	}
	return string(plain), nil
}
