package identity

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

const (
	passwordMemory  = 64 * 1024 // KiB
	passwordPasses  = 3
	passwordThreads = 4
	passwordSalt    = 16
	passwordKey     = 32
)

var passwordEncoding = base64.RawStdEncoding.Strict()

func passwordParameters() string {
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$", argon2.Version, passwordMemory, passwordPasses, passwordThreads)
}

func hashPassword(password string) string {
	salt := make([]byte, passwordSalt)
	rand.Read(salt)
	key := argon2.IDKey([]byte(password), salt, passwordPasses, passwordMemory, passwordThreads, passwordKey)
	return passwordParameters() + passwordEncoding.EncodeToString(salt) + "$" + passwordEncoding.EncodeToString(key)
}

func verifyPassword(password, encoded string) bool {
	params := passwordParameters()
	if !strings.HasPrefix(encoded, params) {
		return false
	}
	saltText, keyText, ok := strings.Cut(encoded[len(params):], "$")
	if !ok || len(saltText) != passwordEncoding.EncodedLen(passwordSalt) ||
		len(keyText) != passwordEncoding.EncodedLen(passwordKey) {
		return false
	}
	salt, saltErr := passwordEncoding.DecodeString(saltText)
	want, keyErr := passwordEncoding.DecodeString(keyText)
	if saltErr != nil || keyErr != nil {
		return false
	}
	key := argon2.IDKey([]byte(password), salt, passwordPasses, passwordMemory, passwordThreads, passwordKey)
	return subtle.ConstantTimeCompare(key, want) == 1
}

func validPassword(password string) bool {
	return utf8.ValidString(password) && len(password) <= 1024 && utf8.RuneCountInString(password) <= 256
}

func validNewPassword(password string) bool {
	return validPassword(password) && utf8.RuneCountInString(password) >= 15 && strings.TrimSpace(password) != ""
}
