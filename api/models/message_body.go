package models

import (
	"os"
	"strings"
	"sync"

	"callsign/services/encryption"

	"gorm.io/gorm"
)

// SMS and chat message text is stored in body_encrypted: encrypted with
// the server's key (ENCRYPTION_KEY, ENCRYPTION_SALT) and marked "enc:",
// or as plain text when the server has no key. Body is filled on read.
// The model hooks do this, so every path that saves or loads a message
// gets the same treatment.

const bodySealedPrefix = "enc:"

var bodyCipher struct {
	sync.Mutex
	key, salt string
	m         *encryption.Manager
}

// messageCipher is the server's encryption manager (nil without a key).
// Deriving it is slow, so it's kept while the key stays the same.
func messageCipher() *encryption.Manager {
	key, salt := os.Getenv("ENCRYPTION_KEY"), os.Getenv("ENCRYPTION_SALT")
	bodyCipher.Lock()
	defer bodyCipher.Unlock()
	if bodyCipher.m == nil || bodyCipher.key != key || bodyCipher.salt != salt {
		bodyCipher.key, bodyCipher.salt, bodyCipher.m = key, salt, nil
		if m, err := encryption.NewManagerFromEnv(); err == nil {
			bodyCipher.m = m
		}
	}
	return bodyCipher.m
}

// SealBody is how a message's text is stored, and its lookup hash.
func SealBody(body string) (stored, hash string) {
	if body == "" {
		return "", ""
	}
	if m := messageCipher(); m != nil {
		if c, err := m.Encrypt(body); err == nil {
			return bodySealedPrefix + c, m.HashForLookup(body)
		}
	}
	return body, ""
}

// OpenBody reverses SealBody. Text that can't be decrypted (the key was
// changed) reads as empty.
func OpenBody(stored string) string {
	if !strings.HasPrefix(stored, bodySealedPrefix) {
		// Older rows were encrypted without the mark; GCM authenticates,
		// so plain text never decrypts by accident.
		if m := messageCipher(); m != nil && len(stored) >= 40 {
			if p, err := m.Decrypt(stored); err == nil {
				return p
			}
		}
		return stored
	}
	if m := messageCipher(); m != nil {
		if p, err := m.Decrypt(strings.TrimPrefix(stored, bodySealedPrefix)); err == nil {
			return p
		}
	}
	return ""
}

// BeforeSave stores the text.
func (m *Message) BeforeSave(tx *gorm.DB) error {
	if m.Body != "" {
		m.BodyEncrypted, m.BodyHash = SealBody(m.Body)
	}
	return nil
}

// AfterFind reads the text.
func (m *Message) AfterFind(tx *gorm.DB) error {
	if m.Body == "" && m.BodyEncrypted != "" {
		m.Body = OpenBody(m.BodyEncrypted)
	}
	return nil
}

// BeforeSave stores the text.
func (m *ChatMessage) BeforeSave(tx *gorm.DB) error {
	if m.Body != "" {
		m.BodyEncrypted, m.BodyHash = SealBody(m.Body)
	}
	return nil
}

// AfterFind reads the text.
func (m *ChatMessage) AfterFind(tx *gorm.DB) error {
	if m.Body == "" && m.BodyEncrypted != "" {
		m.Body = OpenBody(m.BodyEncrypted)
	}
	return nil
}

// SealSecret encrypts a stored credential (a connector's API key) when
// the server has a key; OpenSecret reads it back. They share the
// message body's format.
func SealSecret(s string) string {
	stored, _ := SealBody(s)
	return stored
}

// OpenSecret reverses SealSecret. A credential sealed with a key the
// server no longer has reads as empty.
func OpenSecret(s string) string { return OpenBody(s) }
