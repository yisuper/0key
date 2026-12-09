package main

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"
)

func TestParseRSAPrivateKeyFormats(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}

	pkcs1PEM := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	})
	pkcs8DER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal pkcs8: %v", err)
	}
	pkcs8PEM := pem.EncodeToMemory(&pem.Block{
		Type:  "PRIVATE KEY",
		Bytes: pkcs8DER,
	})
	b64PEM := []byte(base64.StdEncoding.EncodeToString(pkcs8PEM))

	for name, raw := range map[string][]byte{
		"pkcs1":      pkcs1PEM,
		"pkcs8":      pkcs8PEM,
		"base64-pem": b64PEM,
	} {
		t.Run(name, func(t *testing.T) {
			parsed, err := parseRSAPrivateKey(raw)
			if err != nil {
				t.Fatalf("parseRSAPrivateKey(%s): %v", name, err)
			}
			if parsed.N.Cmp(key.N) != 0 {
				t.Fatalf("parsed key modulus mismatch")
			}
		})
	}
}

func TestResolveManifestVersion(t *testing.T) {
	cases := []struct {
		tag     string
		wantVer string
		wantNam string
		wantErr bool
	}{
		{"", "", "", false},
		{"v0.1.0", "0.1.0", "", false},
		{"0.2.3", "0.2.3", "", false},
		{"v1.2.3-rc.1", "1.2.3", "1.2.3-rc.1", false},
		{"not-a-version", "", "", true},
	}
	for _, tc := range cases {
		ver, name, err := resolveManifestVersion(tc.tag)
		if (err != nil) != tc.wantErr {
			t.Fatalf("resolveManifestVersion(%q) err=%v wantErr=%v", tc.tag, err, tc.wantErr)
		}
		if ver != tc.wantVer || name != tc.wantNam {
			t.Fatalf("resolveManifestVersion(%q) = (%q, %q), want (%q, %q)", tc.tag, ver, name, tc.wantVer, tc.wantNam)
		}
	}
}

func TestBuildAndVerifyCRX3AndZIP(t *testing.T) {
	srcDir := filepath.Join("..", "..", "extension")
	if _, err := os.Stat(filepath.Join(srcDir, "manifest.json")); err != nil {
		t.Skipf("extension directory not found: %v", err)
	}

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatalf("marshal pubkey: %v", err)
	}
	crxID := computeCRXID(pubDER)
	extID := encodeExtensionID(crxID)
	if len(extID) != 32 {
		t.Fatalf("expected 32-char extension ID, got %q", extID)
	}

	crxZip, ver, err := buildExtensionZip(srcDir, "0.2.0", "0.2.0-beta.1", "")
	if err != nil {
		t.Fatalf("buildExtensionZip (crx): %v", err)
	}
	if ver != "0.2.0" {
		t.Fatalf("got version %q, want 0.2.0", ver)
	}

	crxBytes, err := buildCRX3(key, pubDER, crxID, crxZip)
	if err != nil {
		t.Fatalf("buildCRX3: %v", err)
	}
	if err := verifyCRX3(crxBytes, extID); err != nil {
		t.Fatalf("verifyCRX3: %v", err)
	}

	// Verify unpacked ZIP embeds "key" and excludes README.md / .DS_Store.
	pubB64 := base64.StdEncoding.EncodeToString(pubDER)
	unpackedZip, _, err := buildExtensionZip(srcDir, "0.2.0", "0.2.0-beta.1", pubB64)
	if err != nil {
		t.Fatalf("buildExtensionZip (unpacked): %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(unpackedZip), int64(len(unpackedZip)))
	if err != nil {
		t.Fatalf("open zip: %v", err)
	}
	foundManifest := false
	for _, f := range zr.File {
		if f.Name == "README.md" || filepath.Base(f.Name) == ".DS_Store" {
			t.Fatalf("excluded file present in zip: %s", f.Name)
		}
		if f.Name == "manifest.json" {
			foundManifest = true
			rc, err := f.Open()
			if err != nil {
				t.Fatalf("open manifest.json: %v", err)
			}
			var m map[string]any
			if err := json.NewDecoder(rc).Decode(&m); err != nil {
				rc.Close()
				t.Fatalf("decode manifest.json: %v", err)
			}
			rc.Close()
			if m["version"] != "0.2.0" {
				t.Fatalf("manifest version = %v, want 0.2.0", m["version"])
			}
			if m["version_name"] != "0.2.0-beta.1" {
				t.Fatalf("manifest version_name = %v, want 0.2.0-beta.1", m["version_name"])
			}
			if m["key"] != pubB64 {
				t.Fatalf("manifest key mismatch")
			}
		}
	}
	if !foundManifest {
		t.Fatalf("manifest.json missing from zip")
	}
}

func TestVerifyExistingCRX3IfPresent(t *testing.T) {
	crxPath := filepath.Join("..", "..", "extension.crx")
	data, err := os.ReadFile(crxPath)
	if err != nil {
		t.Skip("no local extension.crx to cross-check")
	}
	if err := verifyCRX3(data, ""); err != nil {
		t.Fatalf("verifyCRX3 on existing extension.crx failed: %v", err)
	}
}
