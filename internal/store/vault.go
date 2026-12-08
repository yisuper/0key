package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

const (
	vaultFormatVersion    = 2
	vaultKDFName          = "pbkdf2-sha256"
	vaultDefaultIters     = 600000
	vaultSaltLen          = 32
	vaultKeyLen           = 32
	vaultMinPasswordLen   = 6
	vaultStretchedKeyInfo = "0key-vault-stretched-key-v1"
	vaultProtectedKeyAAD  = "0key:protected-key:v1"
	vaultEntryAADPrefix   = "0key:secret:v1:"
)

var (
	// ErrVaultLocked is returned when attempting to access encrypted secrets before unlocking.
	ErrVaultLocked = errors.New("vault is locked; unlock with your master password first")
	// ErrInvalidMasterPassword is returned when the supplied master password cannot unwrap the vault key.
	ErrInvalidMasterPassword = errors.New("invalid master password")
	// ErrVaultAlreadyInitialized is returned when SetupVault is called on an already-encrypted vault.
	ErrVaultAlreadyInitialized = errors.New("vault is already initialized")
)

// VaultStatus describes the encryption and unlock state of secrets.json.
type VaultStatus struct {
	Initialized bool `json:"initialized"`
	Unlocked    bool `json:"unlocked"`
	NeedsSetup  bool `json:"needs_setup"`
	Iterations  int  `json:"iterations,omitempty"`
}

// encryptedSecretsFile is the on-disk v2 format of secrets.json modeled after
// Bitwarden's 2-tier key hierarchy:
//   - MasterPassword (never stored) + random salt -> PBKDF2-HMAC-SHA256 -> MasterKey
//   - MasterKey -> HKDF-SHA256 -> StretchedKey
//   - Random 256-bit Symmetric VaultKey encrypted with StretchedKey (AES-256-GCM) -> ProtectedKey
//   - Each secret entry encrypted with VaultKey (AES-256-GCM, fresh nonce, AAD bound to ref)
type encryptedSecretsFile struct {
	Version       int               `json:"version"`
	KDF           string            `json:"kdf"`
	KDFIterations int               `json:"kdf_iterations"`
	Salt          string            `json:"salt"`
	ProtectedKey  string            `json:"protected_key"`
	Entries       map[string]string `json:"entries"`
}

func zeroBytes(b []byte) {
	for i := range b {
		b[i] = 0
	}
}

func deriveStretchedMasterKey(password string, salt []byte, iterations int) ([]byte, error) {
	if iterations <= 0 {
		iterations = vaultDefaultIters
	}
	masterKey, err := pbkdf2.Key(sha256.New, password, salt, iterations, vaultKeyLen)
	if err != nil {
		return nil, err
	}
	defer zeroBytes(masterKey)
	return hkdf.Key(sha256.New, masterKey, salt, vaultStretchedKeyInfo, vaultKeyLen)
}

func aesGCMEncrypt(key, plaintext, aad []byte) (string, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ct := gcm.Seal(nonce, nonce, plaintext, aad)
	return base64.StdEncoding.EncodeToString(ct), nil
}

func aesGCMDecrypt(key []byte, encoded string, aad []byte) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(encoded))
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(raw) < gcm.NonceSize()+gcm.Overhead() {
		return nil, errors.New("ciphertext too short")
	}
	nonce, ct := raw[:gcm.NonceSize()], raw[gcm.NonceSize():]
	return gcm.Open(nil, nonce, ct, aad)
}

// readSecretsEnvelope inspects secrets.json and returns:
//   - env != nil when secrets.json is an encrypted v2 vault
//   - legacy != nil when secrets.json is a legacy plaintext map (or missing -> empty map)
func (s *Store) readSecretsEnvelope() (env *encryptedSecretsFile, legacy map[string]string, err error) {
	raw, readErr := os.ReadFile(s.secretsPath())
	if readErr != nil {
		if errors.Is(readErr, os.ErrNotExist) {
			return nil, map[string]string{}, nil
		}
		return nil, nil, readErr
	}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "{}" {
		return nil, map[string]string{}, nil
	}

	var probe struct {
		Version      int    `json:"version"`
		ProtectedKey string `json:"protected_key"`
	}
	if jsonErr := json.Unmarshal(raw, &probe); jsonErr == nil && probe.Version >= vaultFormatVersion && probe.ProtectedKey != "" {
		var parsed encryptedSecretsFile
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return nil, nil, fmt.Errorf("parse encrypted vault: %w", err)
		}
		if parsed.Entries == nil {
			parsed.Entries = map[string]string{}
		}
		return &parsed, nil, nil
	}

	legacy = map[string]string{}
	if err := json.Unmarshal(raw, &legacy); err != nil {
		return nil, nil, fmt.Errorf("parse secrets.json: %w", err)
	}
	return nil, legacy, nil
}

// VaultStatus returns whether secrets.json is encrypted and whether the vault key
// is currently unlocked in memory.
func (s *Store) VaultStatus() VaultStatus {
	env, _, err := s.readSecretsEnvelope()
	if err != nil || env == nil {
		return VaultStatus{
			Initialized: false,
			Unlocked:    true,
			NeedsSetup:  true,
		}
	}
	s.vaultMu.RLock()
	unlocked := len(s.vaultKey) == vaultKeyLen
	s.vaultMu.RUnlock()
	return VaultStatus{
		Initialized: true,
		Unlocked:    unlocked,
		NeedsSetup:  false,
		Iterations:  env.KDFIterations,
	}
}

// SetupVault initializes the encrypted vault with masterPassword (never stored).
// Any existing legacy plaintext secrets in secrets.json are migrated and encrypted.
func (s *Store) SetupVault(masterPassword string) error {
	return s.setupVaultWithIters(masterPassword, vaultDefaultIters)
}

func (s *Store) setupVaultWithIters(masterPassword string, iterations int) error {
	if len(masterPassword) < vaultMinPasswordLen {
		return fmt.Errorf("master password must be at least %d characters", vaultMinPasswordLen)
	}
	env, legacy, err := s.readSecretsEnvelope()
	if err != nil {
		return err
	}
	if env != nil {
		return ErrVaultAlreadyInitialized
	}

	salt := make([]byte, vaultSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	vaultKey := make([]byte, vaultKeyLen)
	if _, err := rand.Read(vaultKey); err != nil {
		return err
	}

	stretched, err := deriveStretchedMasterKey(masterPassword, salt, iterations)
	if err != nil {
		zeroBytes(vaultKey)
		return err
	}
	defer zeroBytes(stretched)

	protectedKey, err := aesGCMEncrypt(stretched, vaultKey, []byte(vaultProtectedKeyAAD))
	if err != nil {
		zeroBytes(vaultKey)
		return err
	}

	entries := make(map[string]string, len(legacy))
	for ref, plain := range legacy {
		ct, err := aesGCMEncrypt(vaultKey, []byte(plain), []byte(vaultEntryAADPrefix+ref))
		if err != nil {
			zeroBytes(vaultKey)
			return err
		}
		entries[ref] = ct
	}

	next := &encryptedSecretsFile{
		Version:       vaultFormatVersion,
		KDF:           vaultKDFName,
		KDFIterations: iterations,
		Salt:          base64.StdEncoding.EncodeToString(salt),
		ProtectedKey:  protectedKey,
		Entries:       entries,
	}
	if err := writeJSON(s.secretsPath(), next, 0o600); err != nil {
		zeroBytes(vaultKey)
		return err
	}

	s.setVaultKey(vaultKey)
	return nil
}

// UnlockVault derives the stretched master key from masterPassword, unwraps the
// symmetric vault key, and caches it in memory until LockVault is called.
func (s *Store) UnlockVault(masterPassword string) error {
	env, _, err := s.readSecretsEnvelope()
	if err != nil {
		return err
	}
	if env == nil {
		return nil
	}
	salt, err := base64.StdEncoding.DecodeString(env.Salt)
	if err != nil || len(salt) == 0 {
		return fmt.Errorf("corrupt vault salt")
	}
	stretched, err := deriveStretchedMasterKey(masterPassword, salt, env.KDFIterations)
	if err != nil {
		return err
	}
	defer zeroBytes(stretched)

	vaultKey, err := aesGCMDecrypt(stretched, env.ProtectedKey, []byte(vaultProtectedKeyAAD))
	if err != nil || len(vaultKey) != vaultKeyLen {
		return ErrInvalidMasterPassword
	}
	s.setVaultKey(vaultKey)
	return nil
}

// UnlockVaultFromEnv attempts to unlock the vault using ZEROKEY_MASTER_PASSWORD
// when set in the process environment.
func (s *Store) UnlockVaultFromEnv() error {
	pw := os.Getenv("ZEROKEY_MASTER_PASSWORD")
	if pw == "" {
		return nil
	}
	st := s.VaultStatus()
	if !st.Initialized || st.Unlocked {
		return nil
	}
	return s.UnlockVault(pw)
}

// LockVault clears and zeroes the in-memory symmetric vault key.
func (s *Store) LockVault() {
	s.vaultMu.Lock()
	if len(s.vaultKey) > 0 {
		zeroBytes(s.vaultKey)
		s.vaultKey = nil
	}
	s.vaultMu.Unlock()
}

// ChangeMasterPassword verifies currentPassword, generates a fresh salt, and
// re-encrypts the protected symmetric vault key with newPassword without needing
// to re-encrypt every secret entry.
func (s *Store) ChangeMasterPassword(currentPassword, newPassword string) error {
	if len(newPassword) < vaultMinPasswordLen {
		return fmt.Errorf("new master password must be at least %d characters", vaultMinPasswordLen)
	}
	env, _, err := s.readSecretsEnvelope()
	if err != nil {
		return err
	}
	if env == nil {
		return s.SetupVault(newPassword)
	}
	oldSalt, err := base64.StdEncoding.DecodeString(env.Salt)
	if err != nil || len(oldSalt) == 0 {
		return fmt.Errorf("corrupt vault salt")
	}
	oldStretched, err := deriveStretchedMasterKey(currentPassword, oldSalt, env.KDFIterations)
	if err != nil {
		return err
	}
	defer zeroBytes(oldStretched)

	vaultKey, err := aesGCMDecrypt(oldStretched, env.ProtectedKey, []byte(vaultProtectedKeyAAD))
	if err != nil || len(vaultKey) != vaultKeyLen {
		return ErrInvalidMasterPassword
	}

	newSalt := make([]byte, vaultSaltLen)
	if _, err := rand.Read(newSalt); err != nil {
		zeroBytes(vaultKey)
		return err
	}
	iters := env.KDFIterations
	if iters < vaultDefaultIters {
		iters = vaultDefaultIters
	}
	newStretched, err := deriveStretchedMasterKey(newPassword, newSalt, iters)
	if err != nil {
		zeroBytes(vaultKey)
		return err
	}
	defer zeroBytes(newStretched)

	newProtectedKey, err := aesGCMEncrypt(newStretched, vaultKey, []byte(vaultProtectedKeyAAD))
	if err != nil {
		zeroBytes(vaultKey)
		return err
	}

	env.KDFIterations = iters
	env.Salt = base64.StdEncoding.EncodeToString(newSalt)
	env.ProtectedKey = newProtectedKey
	if err := writeJSON(s.secretsPath(), env, 0o600); err != nil {
		zeroBytes(vaultKey)
		return err
	}
	s.setVaultKey(vaultKey)
	return nil
}

func (s *Store) setVaultKey(key []byte) {
	s.vaultMu.Lock()
	if len(s.vaultKey) > 0 {
		zeroBytes(s.vaultKey)
	}
	s.vaultKey = make([]byte, len(key))
	copy(s.vaultKey, key)
	zeroBytes(key)
	s.vaultMu.Unlock()
}

func (s *Store) getVaultKeyCopy() ([]byte, error) {
	s.vaultMu.RLock()
	defer s.vaultMu.RUnlock()
	if len(s.vaultKey) != vaultKeyLen {
		return nil, ErrVaultLocked
	}
	out := make([]byte, len(s.vaultKey))
	copy(out, s.vaultKey)
	return out, nil
}
