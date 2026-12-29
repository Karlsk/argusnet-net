package service

import (
	"fmt"
	"unicode/utf8"

	"gitlab.com/pml/network-digital-twin/pkg/crypto"
)

// syncedCredNameMaxRunes 是自动同步凭据名的字符数上限，与 ssh_credentials.cred_name 的 VARCHAR(64) 一致。
const syncedCredNameMaxRunes = 64

// syncedCredNameHexLen 是凭据名末尾指纹的十六进制字符数。
const syncedCredNameHexLen = 12

// syncedCredNameSeparators 是凭据名中的分隔符数量：连接器名、用户名与指纹之间共两个冒号。
const syncedCredNameSeparators = 2

// truncateRunes 按字符（而非字节）截断到至多 max 个字符，且不切在多字节字符中间。
func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

// syncedCredentialName 生成自动同步 SSH 凭据的名称：sync:<conn>:<user>:<12 位十六进制指纹>。
//
// 指纹是基于 AES 密钥的 HMAC：无密钥哈希会让能读到 cred_name 的人离线验证对密码的猜测。
// 连接器名与用户名按字符截断以适配 64 字符上限；指纹覆盖未截断的原值，因此不同原值
// 即使截断后同名也不会冲突。指纹由原值的各部分按长度前缀分帧计算。
func syncedCredentialName(aesKey []byte, connName, username, authType string, port int, privLevel, plainSecret string) (string, error) {
	fp, err := crypto.HMACFingerprint(aesKey, crypto.FingerprintKeyDomainSyncedCredential,
		connName, username, authType, fmt.Sprintf("%d", port), privLevel, plainSecret)
	if err != nil {
		return "", fmt.Errorf("fingerprint synced credential: %w", err)
	}
	// "sync:"(5) + 两个 ":"(2) + 12 位指纹 = 19 个字符的固定开销
	const fixed = len("sync:") + syncedCredNameSeparators + syncedCredNameHexLen
	budget := syncedCredNameMaxRunes - fixed
	connPart := truncateRunes(connName, budget/2)
	userPart := truncateRunes(username, budget-utf8.RuneCountInString(connPart))
	return "sync:" + connPart + ":" + userPart + ":" + fp, nil
}
