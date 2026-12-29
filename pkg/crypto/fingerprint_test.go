package crypto

import (
	"bytes"
	"errors"
	"strings"
	"testing"
)

func TestHMACFingerprint_KeyedAndDomainSeparated(t *testing.T) {
	key := bytes.Repeat([]byte{0x2a}, aes256KeyLength)
	otherKey := bytes.Repeat([]byte{0x2b}, aes256KeyLength)

	fp, err := HMACFingerprint(key, "sync-cred", "a", "b")
	if err != nil {
		t.Fatalf("HMACFingerprint() error = %v", err)
	}
	if len(fp) != fingerprintHexLen {
		t.Fatalf("fingerprint length = %d, want %d", len(fp), fingerprintHexLen)
	}
	if strings.ToLower(fp) != fp || strings.Trim(fp, "0123456789abcdef") != "" {
		t.Fatalf("fingerprint must be lowercase hex, got %q", fp)
	}

	mustFP := func(k []byte, domain string, parts ...string) string {
		t.Helper()
		v, err := HMACFingerprint(k, domain, parts...)
		if err != nil {
			t.Fatalf("HMACFingerprint() error = %v", err)
		}
		return v
	}
	if fp != mustFP(key, "sync-cred", "a", "b") {
		t.Error("fingerprint must be deterministic for the same key and parts")
	}
	if fp == mustFP(otherKey, "sync-cred", "a", "b") {
		t.Error("fingerprint must depend on the key (keyed HMAC)")
	}
	if fp == mustFP(key, "other-domain", "sync-cred-a", "b") {
		t.Error("fingerprint must depend on the domain (domain separation)")
	}
	if mustFP(key, "sync-cred", "a", "bc") == mustFP(key, "sync-cred", "ab", "c") {
		t.Error("part boundaries must be unambiguous (length-prefixed framing)")
	}
	if mustFP(key, "sync-cred", "a") == mustFP(key, "sync-cred", "a", "") {
		t.Error("an empty trailing part must change the fingerprint")
	}
}

func TestHMACFingerprint_InvalidKey(t *testing.T) {
	fp, err := HMACFingerprint([]byte("short"), "sync-cred", "a")
	if !errors.Is(err, ErrInvalidAESKeyLength) {
		t.Errorf("invalid key length must wrap ErrInvalidAESKeyLength, got (%q, %v)", fp, err)
	}
}
