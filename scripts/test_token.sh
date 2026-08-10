#!/bin/bash
# 测试 Controller OAuth Token 接口
# 用法: bash scripts/test_token.sh

set -euo pipefail

BASE_URL="${1:-https://192.168.118.176:8711}"
TOKEN_PATH="/oauth/token"
USERNAME="zhangsan"
PASSWORD="tgb.258"
DEVICE_ID="a1b2c3d4-e5f6-7890-abcd-ef1234567890"
DES_KEY="9mng65v8jf4lxn93nabf981m"

# ── 3DES 加密密码 ──────────────────────────────────
# 生成临时 Go 文件，执行后清理
GO_FILE=$(mktemp /tmp/encrypt_pw_XXXXXX.go)
trap "rm -f $GO_FILE" EXIT

cat > "$GO_FILE" <<'GOSCRIPT'
package main

import (
	"crypto/cipher"
	"crypto/des"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"os"
)

func main() {
	key := os.Args[1]
	plain := os.Args[2]

	block, err := des.NewTripleDESCipher([]byte(key))
	if err != nil {
		panic(err)
	}

	hash := sha256.Sum256([]byte(key))
	iv := hash[:block.BlockSize()]

	padding := block.BlockSize() - len(plain)%block.BlockSize()
	padded := make([]byte, len(plain)+padding)
	copy(padded, plain)
	for i := len(plain); i < len(padded); i++ {
		padded[i] = byte(padding)
	}

	ciphertext := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ciphertext, padded)

	fmt.Print(base64.StdEncoding.EncodeToString(ciphertext))
}
GOSCRIPT

ENCRYPTED_PW=$(go run "$GO_FILE" "$DES_KEY" "$PASSWORD")

echo "=== Encrypted Password ==="
echo "$ENCRYPTED_PW"
echo ""

# ── 调用 Token 接口 ────────────────────────────────
echo "=== POST $BASE_URL$TOKEN_PATH ==="
curl -sk -X POST "$BASE_URL$TOKEN_PATH" \
  -H "Content-Type: application/json" \
  -d "$(cat <<JSON
{
  "username": "$USERNAME",
  "password": "$ENCRYPTED_PW",
  "device_id": "$DEVICE_ID"
}
JSON
)" | jq .
