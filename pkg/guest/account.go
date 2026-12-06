package guest

import (
	"crypto/rand"
	"fmt"

	"golang.org/x/crypto/bcrypt"
)

func Password() (string, string, error) {
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", "", err
	}
	for i, n := range b {
		b[i] = alphabet[n&63]
	}
	hash, err := bcrypt.GenerateFromPassword(b[:], bcrypt.DefaultCost)
	if err != nil {
		return "", "", fmt.Errorf("generate bcrypt hash: %w", err)
	}
	return string(b[:]), string(hash), nil
}
