package auth

import (
	"strings"
	"testing"

	"github.com/great-magician-01/bard/internal/entity"
)

func TestPasswordHashAndVerify(t *testing.T) {
	hash, err := HashPassword("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hash, "$argon2id$v=19$") {
		t.Fatalf("unexpected PHC string: %s", hash)
	}
	if !VerifyPassword(hash, "correct horse battery") {
		t.Fatal("valid password rejected")
	}
	if VerifyPassword(hash, "wrong password!!") {
		t.Fatal("wrong password accepted")
	}
	if VerifyPassword("garbage", "x") {
		t.Fatal("garbage hash accepted")
	}
	other, _ := HashPassword("correct horse battery")
	if hash == other {
		t.Fatal("hashes must use random salts")
	}
}

func TestGeneratePasswordAndRules(t *testing.T) {
	pw, err := entity.GeneratePassword(24)
	if err != nil || len(pw) != 24 {
		t.Fatalf("pw=%q err=%v", pw, err)
	}
	if strings.ContainsAny(pw, "0O1lI") {
		t.Fatalf("password contains confusing chars: %q", pw)
	}
	if !entity.ValidUsername("linwan_01") || entity.ValidUsername("ab") || entity.ValidUsername("bad name") {
		t.Fatal("username validation mismatch")
	}
	if !entity.ValidPassword("1234567890") || entity.ValidPassword("short") {
		t.Fatal("password validation mismatch")
	}
	if entity.NormalizeUsername(" LinWan ") != "linwan" {
		t.Fatal("username normalization mismatch")
	}
}
