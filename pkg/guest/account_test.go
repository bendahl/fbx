package guest

import (
	"testing"

	"golang.org/x/crypto/bcrypt"
)

func TestGeneratedPasswordHash(t *testing.T) {
	password, hash, err := Password()
	if err != nil {
		t.Fatal(err)
	}
	if len(password) != 16 {
		t.Fatalf("generated password length = %d, want 16", len(password))
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)); err != nil {
		t.Fatal(err)
	}
	if cost, err := bcrypt.Cost([]byte(hash)); err != nil || cost != 10 {
		t.Fatalf("bcrypt cost = %d, error = %v, want 10", cost, err)
	}
}
