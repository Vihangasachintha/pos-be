package identity

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/mail"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	ErrCredentials    = errors.New("invalid credentials")
	ErrSession        = errors.New("authentication required")
	ErrReauthenticate = errors.New("reauthentication required")
	ErrRate           = errors.New("too many attempts")
	ErrBootstrapped   = errors.New("initial administrator already created")
	ErrNeedsBootstrap = errors.New("bootstrap the first administrator before adding another")
	ErrLastActive     = errors.New("at least one administrator must stay active")
	ErrUnknownAccount = errors.New("administrator does not exist")
	ErrUsernameUsed   = errors.New("administrator username is already in use")
)

type FieldError string

func (e FieldError) Error() string { return "invalid identity field: " + string(e) }

type Profile struct {
	AdminID          string     `json:"admin_id"`
	FullName         string     `json:"full_name"`
	Username         string     `json:"username"`
	EmailAddress     *string    `json:"email_address"`
	PhoneNumber      *string    `json:"phone_number"`
	Language         string     `json:"preferred_language"`
	Status           string     `json:"account_status"`
	LastLogin        *time.Time `json:"last_login_at"`
	SessionExpiresAt time.Time  `json:"session_expires_at"`
}

type SignIn struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type ProfilePatch struct {
	FullName        *string `json:"full_name"`
	EmailAddress    *string `json:"email_address"`
	PhoneNumber     *string `json:"phone_number"`
	Language        *string `json:"preferred_language"`
	CurrentPassword *string `json:"current_password"`
	NewPassword     *string `json:"new_password"`
}

var usernamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)
var phonePattern = regexp.MustCompile(`^\+?[0-9][0-9 ()-]*$`)

func normalizeUsername(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}

func cleanText(value string, limit int) bool {
	return utf8.ValidString(value) && utf8.RuneCountInString(value) <= limit &&
		strings.IndexFunc(value, unicode.IsControl) == -1
}

func (p *ProfilePatch) normalize() error {
	if p.FullName != nil {
		name := strings.TrimSpace(*p.FullName)
		if name == "" || !cleanText(name, 120) {
			return FieldError("full_name")
		}
		p.FullName = &name
	}
	if p.EmailAddress != nil {
		email := strings.TrimSpace(*p.EmailAddress)
		if email != "" {
			parsed, err := mail.ParseAddress(email)
			if err != nil || parsed.Address != email || len(email) > 254 || !cleanText(email, 254) {
				return FieldError("email_address")
			}
		}
		p.EmailAddress = &email
	}
	if p.PhoneNumber != nil {
		phone := strings.TrimSpace(*p.PhoneNumber)
		if phone != "" && (len(phone) > 32 || !phonePattern.MatchString(phone)) {
			return FieldError("phone_number")
		}
		p.PhoneNumber = &phone
	}
	if p.Language != nil && *p.Language != "en" && *p.Language != "si" && *p.Language != "ta" {
		return FieldError("preferred_language")
	}
	if p.CurrentPassword != nil && !validPassword(*p.CurrentPassword) {
		return FieldError("current_password")
	}
	if p.NewPassword != nil && !validNewPassword(*p.NewPassword) {
		return FieldError("new_password")
	}
	return nil
}

func (p ProfilePatch) HasChanges() bool {
	return p.FullName != nil || p.EmailAddress != nil || p.PhoneNumber != nil || p.Language != nil || p.NewPassword != nil
}

func (p ProfilePatch) sensitive() bool {
	return p.EmailAddress != nil || p.PhoneNumber != nil || p.NewPassword != nil
}

func (p ProfilePatch) changedProfileFields() []string {
	var fields []string
	if p.FullName != nil {
		fields = append(fields, "full_name")
	}
	if p.EmailAddress != nil {
		fields = append(fields, "email_address")
	}
	if p.PhoneNumber != nil {
		fields = append(fields, "phone_number")
	}
	if p.Language != nil {
		fields = append(fields, "preferred_language")
	}
	return fields
}

// RequestID returns a random UUID used to correlate an HTTP response or maintenance command with its audit event.
func RequestID() string {
	var data [16]byte
	rand.Read(data[:])
	data[6] = (data[6] & 0x0f) | 0x40
	data[8] = (data[8] & 0x3f) | 0x80
	text := hex.EncodeToString(data[:])
	return fmt.Sprintf("%s-%s-%s-%s-%s", text[:8], text[8:12], text[12:16], text[16:20], text[20:])
}
