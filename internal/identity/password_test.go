package identity

import (
	"crypto/rand"
	"strings"
	"testing"
)

func TestPasswordStorageAndVerification(t *testing.T) {
	password := rand.Text()
	first := hashPassword(password)
	second := hashPassword(password)
	if first == second || !strings.HasPrefix(first, "$argon2id$") || strings.Contains(first, password) {
		t.Fatal("encoded passwords must carry independently salted Argon2id hashes")
	}
	if !verifyPassword(password, first) || !verifyPassword(password, second) ||
		verifyPassword("synthetic incorrect password", first) || verifyPassword(password, "invalid format") {
		t.Fatal("password verification did not respect the supplied credential and hash")
	}
}
