package store

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
)

// Secrets are kept apart from data.json, in secrets.json (mode 0600).
// data.json only holds immutable references such as "key:key_<id>" or "gateway:agt_<id>".

func (s *Store) loadSecrets() (map[string]string, error) {
	m := map[string]string{}
	if err := readJSON(s.secretsPath(), &m); err != nil {
		return nil, err
	}
	return m, nil
}

func (s *Store) GetSecret(ref string) (string, error) {
	m, err := s.loadSecrets()
	if err != nil {
		return "", err
	}
	v, ok := m[ref]
	if !ok {
		return "", fmt.Errorf("secret %q not found", ref)
	}
	return v, nil
}

func (s *Store) SetSecret(ref, value string) error {
	m, err := s.loadSecrets()
	if err != nil {
		return err
	}
	m[ref] = value
	return writeJSON(s.secretsPath(), m, 0o600)
}

func (s *Store) DeleteSecret(ref string) error {
	m, err := s.loadSecrets()
	if err != nil {
		return err
	}
	delete(m, ref)
	return writeJSON(s.secretsPath(), m, 0o600)
}

// EnsureGatewayKey returns the gateway key stored under ref for a specific
// agent instance, creating and persisting a new one on first use.
func (s *Store) EnsureGatewayKey(ref string) (string, error) {
	if ref == "" {
		return "", fmt.Errorf("gateway key ref must not be empty")
	}
	if v, err := s.GetSecret(ref); err == nil {
		return v, nil
	}
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	key := "0key-" + hex.EncodeToString(b)
	if err := s.SetSecret(ref, key); err != nil {
		return "", err
	}
	return key, nil
}

// newID generates a prefixed random identifier such as "prv_a1b2c3d4e5f67890".
func newID(prefix string) (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(b), nil
}

// Mask shows a secret as sk-****abcd.
func Mask(secret string) string {
	if len(secret) <= 16 {
		return "****"
	}
	return secret[:3] + "****" + secret[len(secret)-4:]
}
