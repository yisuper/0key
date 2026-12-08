package store

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
)

// Secrets are kept apart from data.json, in secrets.json (mode 0600).
// data.json only holds immutable references such as "key:key_<id>" or "gateway:agt_<id>".

func (s *Store) loadSecrets() (map[string]string, error) {
	env, legacy, err := s.readSecretsEnvelope()
	if err != nil {
		return nil, err
	}
	if env == nil {
		return legacy, nil
	}
	key, err := s.getVaultKeyCopy()
	if err != nil {
		return nil, err
	}
	defer zeroBytes(key)

	out := make(map[string]string, len(env.Entries))
	for ref, ct := range env.Entries {
		plain, err := aesGCMDecrypt(key, ct, []byte(vaultEntryAADPrefix+ref))
		if err != nil {
			return nil, fmt.Errorf("decrypt secret %q: %w", ref, err)
		}
		out[ref] = string(plain)
	}
	return out, nil
}

func (s *Store) saveSecrets(m map[string]string) error {
	if m == nil {
		m = map[string]string{}
	}
	env, _, err := s.readSecretsEnvelope()
	if err != nil {
		return err
	}
	if env == nil {
		return writeJSON(s.secretsPath(), m, 0o600)
	}
	key, err := s.getVaultKeyCopy()
	if err != nil {
		return err
	}
	defer zeroBytes(key)

	entries := make(map[string]string, len(m))
	for ref, plain := range m {
		ct, err := aesGCMEncrypt(key, []byte(plain), []byte(vaultEntryAADPrefix+ref))
		if err != nil {
			return fmt.Errorf("encrypt secret %q: %w", ref, err)
		}
		entries[ref] = ct
	}
	env.Entries = entries
	return writeJSON(s.secretsPath(), env, 0o600)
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
	return s.saveSecrets(m)
}

func (s *Store) DeleteSecret(ref string) error {
	m, err := s.loadSecrets()
	if err != nil {
		return err
	}
	delete(m, ref)
	return s.saveSecrets(m)
}

// ExportSecrets returns a copy of all stored secrets.
func (s *Store) ExportSecrets() (map[string]string, error) {
	m, err := s.loadSecrets()
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out, nil
}

// ReplaceSecrets overwrites secrets.json atomically with m.
func (s *Store) ReplaceSecrets(m map[string]string) error {
	return s.saveSecrets(m)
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
	return s.RotateGatewayKey(ref)
}

// RotateGatewayKey generates and persists a brand-new gateway key under ref.
func (s *Store) RotateGatewayKey(ref string) (string, error) {
	if ref == "" {
		return "", fmt.Errorf("gateway key ref must not be empty")
	}
	key, err := generateGatewayKey()
	if err != nil {
		return "", err
	}
	if err := s.SetSecret(ref, key); err != nil {
		return "", err
	}
	return key, nil
}

// SetGatewayKey persists a user-supplied gateway key under ref.
func (s *Store) SetGatewayKey(ref, value string) error {
	if ref == "" {
		return fmt.Errorf("gateway key ref must not be empty")
	}
	value = strings.TrimSpace(value)
	if value == "" {
		return fmt.Errorf("gateway key must not be empty")
	}
	return s.SetSecret(ref, value)
}

func generateGatewayKey() (string, error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return "0key-" + hex.EncodeToString(b), nil
}

// newID generates a prefixed random identifier such as "prv_a1b2c3d4e5f67890".
func newID(prefix string) (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(b), nil
}

// Mask shows a secret as sk-****abcd (or 0key-****abcd for gateway keys).
func Mask(secret string) string {
	if len(secret) <= 16 {
		return "****"
	}
	if strings.HasPrefix(secret, "0key-") {
		return "0key-****" + secret[len(secret)-4:]
	}
	return secret[:3] + "****" + secret[len(secret)-4:]
}
