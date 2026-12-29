package crypto

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
)

// fingerprintHexLen 是指纹的十六进制字符数（6 字节 = 12 个字符）。
const fingerprintHexLen = 12

// HMACFingerprint 使用由 aesKey 派生的密钥计算 HMAC-SHA256，返回前 12 个十六进制字符。
//
// 与无密钥哈希相比，密钥化指纹不会被能读到凭据名的离线攻击者用来验证对密码的猜测；
// domain 是域分离标签，不同用途的指纹互不相关；各部分按长度前缀分帧，边界不存在歧义。
// 仅用于生成不敏感的标识符，严禁把它当作口令存储或认证依据。
// aesKey 长度不是 32 字节时返回包裹 ErrInvalidAESKeyLength 的错误。
func HMACFingerprint(aesKey []byte, domain string, parts ...string) (string, error) {
	if len(aesKey) != aes256KeyLength {
		return "", fmt.Errorf("%w: got %d bytes", ErrInvalidAESKeyLength, len(aesKey))
	}
	// HKDF 风格的 extract：以域标签为 salt、AES 密钥为输入密钥材料派生指纹密钥，
	// 派生结果不与加解密所用的原始 AES 密钥混用。
	extract := hmac.New(sha256.New, []byte(domain))
	if _, err := extract.Write(aesKey); err != nil {
		return "", fmt.Errorf("derive fingerprint key: %w", err)
	}

	mac := hmac.New(sha256.New, extract.Sum(nil))
	writePart := func(part string) error {
		if _, err := fmt.Fprintf(mac, "%d:", len(part)); err != nil {
			return fmt.Errorf("frame fingerprint part: %w", err)
		}
		if _, err := mac.Write([]byte(part)); err != nil {
			return fmt.Errorf("hash fingerprint part: %w", err)
		}
		return nil
	}
	for _, part := range parts {
		if err := writePart(part); err != nil {
			return "", err
		}
	}

	return hex.EncodeToString(mac.Sum(nil)[:fingerprintHexLen/2]), nil
}

// FingerprintKeyDomainSyncedCredential 是自动同步 SSH 凭据命名所用的指纹域标签。
const FingerprintKeyDomainSyncedCredential = "synced-ssh-credential-v1"
