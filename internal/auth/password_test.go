package auth_test

import (
	"strings"
	"testing"

	"github.com/zoranstankovic/gohunt/internal/auth"
)

func TestHashAndVerifyPassword_MatchesOriginalPassword(t *testing.T) {
	hash, err := auth.HashPassword("correct-horse-battery-staple")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}
	if !strings.HasPrefix(hash, "$argon2id$") {
		t.Fatalf("expected PHC argon2id hash prefix, got %q", hash)
	}

	ok, err := auth.VerifyPassword("correct-horse-battery-staple", hash)
	if err != nil {
		t.Fatalf("VerifyPassword failed: %v", err)
	}
	if !ok {
		t.Fatalf("expected password to match hash")
	}
}

func TestHashPassword_ProducesUniqueHashesPerCall(t *testing.T) {
	h1, err := auth.HashPassword("same-password-123")
	if err != nil {
		t.Fatalf("first HashPassword failed: %v", err)
	}
	h2, err := auth.HashPassword("same-password-123")
	if err != nil {
		t.Fatalf("second HashPassword failed: %v", err)
	}
	if h1 == h2 {
		t.Fatalf("expected unique salts to produce distinct hashes")
	}
}

func TestVerifyPassword_RejectsWrongPassword(t *testing.T) {
	hash, err := auth.HashPassword("correct-password")
	if err != nil {
		t.Fatalf("HashPassword failed: %v", err)
	}

	ok, err := auth.VerifyPassword("wrong-password", hash)
	if err != nil {
		t.Fatalf("VerifyPassword returned unexpected error: %v", err)
	}
	if ok {
		t.Fatalf("expected wrong password to fail verification")
	}
}

func TestVerifyPassword_RejectsMalformedHash(t *testing.T) {
	cases := []string{
		"",
		"not-a-hash",
		"$bcrypt$v=19$m=65536,t=3,p=2$abc$def",
		"$argon2id$v=19$m=bad,t=3,p=2$abc$def",
		"$argon2id$v=19$m=65536,t=3,p=2$!!!$def",
	}
	for _, encoded := range cases {
		ok, err := auth.VerifyPassword("anything", encoded)
		if err == nil {
			t.Errorf("expected error for malformed hash %q, got ok=%v", encoded, ok)
		}
		if ok {
			t.Errorf("expected ok=false for malformed hash %q", encoded)
		}
	}
}
