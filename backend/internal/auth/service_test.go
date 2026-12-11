package auth

import (
	"strings"
	"testing"
)

func TestNormalizeEmail(t *testing.T) {
	valid := map[string]string{
		" Alice@Example.COM ":    "alice@example.com",
		"bob+tag@sub.example.cn": "bob+tag@sub.example.cn",
	}
	for in, want := range valid {
		got, err := normalizeEmail(in)
		if err != nil || got != want {
			t.Errorf("normalizeEmail(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	invalid := []string{"", "no-at-sign", "a@b", "a@.com", "@example.com", "a b@example.com", "Name <a@example.com>"}
	for _, in := range invalid {
		if got, err := normalizeEmail(in); err == nil {
			t.Errorf("normalizeEmail(%q) = %q, want error", in, got)
		}
	}
}

func TestNormalizeDisplayNameFallsBackToEmail(t *testing.T) {
	if got := normalizeDisplayName("", "alice@example.com"); got != "alice" {
		t.Errorf("display name = %q, want alice", got)
	}
	long := strings.Repeat("名", maxDisplayNameRunes+10)
	if got := normalizeDisplayName(long, "a@b.com"); len([]rune(got)) != maxDisplayNameRunes {
		t.Errorf("display name runes = %d, want %d", len([]rune(got)), maxDisplayNameRunes)
	}
}

func TestNewTokenIsRandomAndHashed(t *testing.T) {
	token, hash, err := newToken()
	if err != nil {
		t.Fatalf("newToken: %v", err)
	}
	if len(token) != 43 {
		t.Errorf("token length = %d, want 43 (32 bytes base64url)", len(token))
	}
	if len(hash) != 32 {
		t.Errorf("hash length = %d, want 32 (sha256)", len(hash))
	}
	if string(hash) == token {
		t.Fatal("token hash equals the token itself")
	}
	other, otherHash, err := newToken()
	if err != nil {
		t.Fatalf("newToken: %v", err)
	}
	if token == other {
		t.Fatal("two tokens are identical")
	}
	if string(hash) == string(otherHash) {
		t.Fatal("two different tokens hash to the same value")
	}
	if string(hashToken(token)) != string(hash) {
		t.Fatal("hashToken does not match newToken's hash")
	}
}

func TestTruncateBytesKeepsValidUTF8(t *testing.T) {
	// 5 个汉字 = 15 字节；截到 4 字节会切坏第二个字，必须退回到 3 字节。
	got := truncateBytes("一二三四五", 4)
	if got != "一" {
		t.Fatalf("truncateBytes = %q, want 一", got)
	}
	if truncateBytes("abc", 10) != "abc" {
		t.Fatal("short string changed")
	}
}
