package crypto

import (
	"encoding/base64"
	"errors"
	"testing"
)

func TestEncryptDecryptAESGCM_RoundTripAndRandomNonce(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef") // 32 bytes (AES-256)
	plaintext := "SuperSecret#SSH@2026!"

	c1, err := EncryptAESGCM(key, plaintext)
	if err != nil {
		t.Fatalf("EncryptAESGCM() #1 error = %v", err)
	}
	c2, err := EncryptAESGCM(key, plaintext)
	if err != nil {
		t.Fatalf("EncryptAESGCM() #2 error = %v", err)
	}
	if c1 == c2 {
		t.Fatalf("expected random nonce to produce distinct ciphertexts, both = %q", c1)
	}

	got1, err := DecryptAESGCM(key, c1)
	if err != nil {
		t.Fatalf("DecryptAESGCM(#1) error = %v", err)
	}
	if got1 != plaintext {
		t.Errorf("DecryptAESGCM(#1) = %q, want %q", got1, plaintext)
	}

	got2, err := DecryptAESGCM(key, c2)
	if err != nil {
		t.Fatalf("DecryptAESGCM(#2) error = %v", err)
	}
	if got2 != plaintext {
		t.Errorf("DecryptAESGCM(#2) = %q, want %q", got2, plaintext)
	}
}

func TestEncryptDecryptAESGCM_EmptyPlaintext(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	cipherB64, err := EncryptAESGCM(key, "")
	if err != nil {
		t.Fatalf("EncryptAESGCM(empty) error = %v", err)
	}
	got, err := DecryptAESGCM(key, cipherB64)
	if err != nil {
		t.Fatalf("DecryptAESGCM(empty) error = %v", err)
	}
	if got != "" {
		t.Errorf("DecryptAESGCM(empty) = %q, want empty", got)
	}
}

func TestEncryptDecryptAESGCM_InvalidKeyLength(t *testing.T) {
	invalidKeys := [][]byte{
		nil,
		[]byte(""),
		[]byte("short-16-bytes!!"),
		[]byte("0123456789abcdef0123456789abcde"),   // 31 bytes
		[]byte("0123456789abcdef0123456789abcdefX"), // 33 bytes
	}
	for _, k := range invalidKeys {
		if _, err := EncryptAESGCM(k, "secret"); !errors.Is(err, ErrInvalidAESKeyLength) {
			t.Errorf("EncryptAESGCM(len=%d) error = %v, want ErrInvalidAESKeyLength", len(k), err)
		}
		if _, err := DecryptAESGCM(k, "AAAA"); !errors.Is(err, ErrInvalidAESKeyLength) {
			t.Errorf("DecryptAESGCM(len=%d) error = %v, want ErrInvalidAESKeyLength", len(k), err)
		}
	}
}

func TestDecryptAESGCM_TamperedOrCorrupted(t *testing.T) {
	key := []byte("0123456789abcdef0123456789abcdef")
	wrongKey := []byte("fedcba9876543210fedcba9876543210")

	cipherB64, err := EncryptAESGCM(key, "top-secret-key-material")
	if err != nil {
		t.Fatalf("EncryptAESGCM() error = %v", err)
	}

	// 1. 篡改任意字节均应解密失败
	raw, err := base64.StdEncoding.DecodeString(cipherB64)
	if err != nil {
		t.Fatalf("base64 decode error = %v", err)
	}
	for i := 0; i < len(raw); i++ {
		tampered := make([]byte, len(raw))
		copy(tampered, raw)
		tampered[i] ^= 0x01
		tamperedB64 := base64.StdEncoding.EncodeToString(tampered)
		if _, err := DecryptAESGCM(key, tamperedB64); !errors.Is(err, ErrInvalidCiphertext) {
			t.Fatalf("DecryptAESGCM(tampered byte %d) error = %v, want ErrInvalidCiphertext", i, err)
		}
	}

	// 2. 错误密钥
	if _, err := DecryptAESGCM(wrongKey, cipherB64); !errors.Is(err, ErrInvalidCiphertext) {
		t.Errorf("DecryptAESGCM(wrongKey) error = %v, want ErrInvalidCiphertext", err)
	}

	// 3. 非法 base64
	if _, err := DecryptAESGCM(key, "!!!not-base64!!!"); !errors.Is(err, ErrInvalidCiphertext) {
		t.Errorf("DecryptAESGCM(bad base64) error = %v, want ErrInvalidCiphertext", err)
	}

	// 4. 密文长度小于 Nonce (12 bytes)
	shortB64 := base64.StdEncoding.EncodeToString([]byte("short"))
	if _, err := DecryptAESGCM(key, shortB64); !errors.Is(err, ErrInvalidCiphertext) {
		t.Errorf("DecryptAESGCM(short) error = %v, want ErrInvalidCiphertext", err)
	}
}
