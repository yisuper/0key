package main

import (
	"archive/zip"
	"bytes"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const crx3SignedDataPrefix = "CRX3 SignedData\x00"

var semverTagRe = regexp.MustCompile(`^v?([0-9]+\.[0-9]+\.[0-9]+(?:\.[0-9]+)?)(?:-(.+))?$`)

func main() {
	var (
		srcDir      string
		keyPath     string
		keyEnv      string
		outCRX      string
		outZIP      string
		versionTag  string
		githubOut   string
	)
	flag.StringVar(&srcDir, "src", "extension", "source directory of the browser extension")
	flag.StringVar(&keyPath, "key", "", "path to PEM-encoded RSA private key")
	flag.StringVar(&keyEnv, "key-env", "EXTENSION_PRIVATE_KEY", "environment variable containing PEM-encoded RSA private key (used when -key is empty)")
	flag.StringVar(&outCRX, "out-crx", "", "output path for signed CRX3 file")
	flag.StringVar(&outZIP, "out-zip", "", "output path for unpacked extension ZIP file (optional)")
	flag.StringVar(&versionTag, "version", "", "optional release tag (e.g. v0.1.0 or v0.1.0-rc.1) to sync into manifest.json")
	flag.StringVar(&githubOut, "github-output", "", "optional path to GITHUB_OUTPUT to write extension_id and extension_version")
	flag.Parse()

	if outCRX == "" {
		fatalf("-out-crx is required")
	}

	var rawKey []byte
	var err error
	if keyPath != "" {
		rawKey, err = os.ReadFile(keyPath)
		if err != nil {
			fatalf("read key file: %v", err)
		}
	} else {
		val := strings.TrimSpace(os.Getenv(keyEnv))
		if val == "" {
			fatalf("private key not provided: set -key or environment variable %s", keyEnv)
		}
		rawKey = []byte(val)
	}

	privKey, err := parseRSAPrivateKey(rawKey)
	if err != nil {
		fatalf("parse private key: %v", err)
	}

	pubKeyDER, err := x509.MarshalPKIXPublicKey(&privKey.PublicKey)
	if err != nil {
		fatalf("marshal public key: %v", err)
	}

	crxID := computeCRXID(pubKeyDER)
	extID := encodeExtensionID(crxID)

	manifestVersion, versionName, err := resolveManifestVersion(versionTag)
	if err != nil {
		fatalf("invalid -version %q: %v", versionTag, err)
	}

	// Build ZIP for CRX3 (without "key" field in manifest.json; Chrome derives ID from CRX3 header).
	crxZipBytes, actualVersion, err := buildExtensionZip(srcDir, manifestVersion, versionName, "")
	if err != nil {
		fatalf("build CRX zip payload: %v", err)
	}

	crxBytes, err := buildCRX3(privKey, pubKeyDER, crxID, crxZipBytes)
	if err != nil {
		fatalf("build CRX3: %v", err)
	}

	if err := verifyCRX3(crxBytes, extID); err != nil {
		fatalf("CRX3 self-verification failed: %v", err)
	}

	if err := os.MkdirAll(filepath.Dir(outCRX), 0o755); err != nil {
		fatalf("mkdir for CRX: %v", err)
	}
	if err := os.WriteFile(outCRX, crxBytes, 0o644); err != nil {
		fatalf("write CRX: %v", err)
	}

	if outZIP != "" {
		// Embed the public key in the unpacked ZIP's manifest.json so "Load unpacked"
		// produces the exact same Extension ID as the signed .crx package.
		pubKeyB64 := base64.StdEncoding.EncodeToString(pubKeyDER)
		unpackedZipBytes, _, err := buildExtensionZip(srcDir, manifestVersion, versionName, pubKeyB64)
		if err != nil {
			fatalf("build unpacked ZIP: %v", err)
		}
		if err := os.MkdirAll(filepath.Dir(outZIP), 0o755); err != nil {
			fatalf("mkdir for ZIP: %v", err)
		}
		if err := os.WriteFile(outZIP, unpackedZipBytes, 0o644); err != nil {
			fatalf("write ZIP: %v", err)
		}
	}

	if githubOut != "" {
		f, err := os.OpenFile(githubOut, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			fatalf("open github output: %v", err)
		}
		defer f.Close()
		fmt.Fprintf(f, "extension_id=%s\n", extID)
		fmt.Fprintf(f, "extension_version=%s\n", actualVersion)
	}

	fmt.Printf("Packed extension v%s (id=%s)\n", actualVersion, extID)
	fmt.Printf("  CRX: %s (%d bytes)\n", outCRX, len(crxBytes))
	if outZIP != "" {
		fmt.Printf("  ZIP: %s\n", outZIP)
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "pack-extension: "+format+"\n", args...)
	os.Exit(1)
}

// parseRSAPrivateKey accepts PEM-encoded PKCS#1 or PKCS#8 RSA private keys,
// as well as base64-encoded PEM (common when stored in CI secrets).
func parseRSAPrivateKey(raw []byte) (*rsa.PrivateKey, error) {
	trimmed := bytes.TrimSpace(raw)
	if !bytes.Contains(trimmed, []byte("-----BEGIN")) {
		decoded, err := base64.StdEncoding.DecodeString(string(trimmed))
		if err == nil && bytes.Contains(decoded, []byte("-----BEGIN")) {
			trimmed = decoded
		}
	}
	block, _ := pem.Decode(trimmed)
	if block == nil {
		return nil, errors.New("no PEM block found")
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		rsaKey, ok := key.(*rsa.PrivateKey)
		if !ok {
			return nil, fmt.Errorf("PKCS#8 key is %T, expected *rsa.PrivateKey", key)
		}
		return rsaKey, nil
	}
	if rsaKey, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return rsaKey, nil
	}
	return nil, errors.New("unsupported private key format (expected PKCS#1 or PKCS#8 RSA PEM)")
}

func computeCRXID(pubKeyDER []byte) []byte {
	sum := sha256.Sum256(pubKeyDER)
	out := make([]byte, 16)
	copy(out, sum[:16])
	return out
}

func encodeExtensionID(crxID []byte) string {
	var b strings.Builder
	b.Grow(len(crxID) * 2)
	for _, v := range crxID {
		b.WriteByte('a' + (v >> 4))
		b.WriteByte('a' + (v & 0x0f))
	}
	return b.String()
}

func resolveManifestVersion(tag string) (version string, versionName string, err error) {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return "", "", nil
	}
	m := semverTagRe.FindStringSubmatch(tag)
	if m == nil {
		return "", "", fmt.Errorf("cannot derive Chrome manifest version from %q", tag)
	}
	version = m[1]
	if m[2] != "" {
		versionName = strings.TrimPrefix(tag, "v")
	}
	return version, versionName, nil
}

func shouldIncludeFile(relPath string) bool {
	parts := strings.Split(filepath.ToSlash(relPath), "/")
	for _, p := range parts {
		if strings.HasPrefix(p, ".") {
			return false
		}
	}
	lower := strings.ToLower(filepath.ToSlash(relPath))
	if lower == "readme.md" || strings.HasSuffix(lower, ".crx") || strings.HasSuffix(lower, ".pem") {
		return false
	}
	return true
}

func buildExtensionZip(srcDir, overrideVersion, versionName, manifestKeyB64 string) ([]byte, string, error) {
	var files []string
	err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != srcDir && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		if !shouldIncludeFile(rel) {
			return nil
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	sort.Strings(files)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	fixedTime := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	actualVersion := ""

	for _, rel := range files {
		fullPath := filepath.Join(srcDir, filepath.FromSlash(rel))
		data, err := os.ReadFile(fullPath)
		if err != nil {
			return nil, "", err
		}
		if rel == "manifest.json" {
			var manifest map[string]any
			if err := json.Unmarshal(data, &manifest); err != nil {
				return nil, "", fmt.Errorf("parse manifest.json: %w", err)
			}
			if overrideVersion != "" {
				manifest["version"] = overrideVersion
				if versionName != "" {
					manifest["version_name"] = versionName
				} else {
					delete(manifest, "version_name")
				}
			}
			if manifestKeyB64 != "" {
				manifest["key"] = manifestKeyB64
			}
			if v, ok := manifest["version"].(string); ok {
				actualVersion = v
			}
			encoded, err := json.MarshalIndent(manifest, "", "  ")
			if err != nil {
				return nil, "", fmt.Errorf("marshal manifest.json: %w", err)
			}
			data = append(encoded, '\n')
		}

		hdr := &zip.FileHeader{
			Name:     rel,
			Method:   zip.Deflate,
			Modified: fixedTime,
		}
		hdr.SetMode(0o644)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return nil, "", err
		}
		if _, err := w.Write(data); err != nil {
			return nil, "", err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, "", err
	}
	if actualVersion == "" {
		return nil, "", errors.New("manifest.json missing version")
	}
	return buf.Bytes(), actualVersion, nil
}

// buildCRX3 constructs a CRX3 archive per Chromium's crx_file specification.
func buildCRX3(privKey *rsa.PrivateKey, pubKeyDER, crxID, zipBytes []byte) ([]byte, error) {
	// SignedData { bytes crx_id = 1; }
	signedHeaderData := encodeProtoBytes(1, crxID)

	// Sign: "CRX3 SignedData\x00" || uint32_le(len(signedHeaderData)) || signedHeaderData || zipBytes
	h := sha256.New()
	h.Write([]byte(crx3SignedDataPrefix))
	var lenBuf [4]byte
	binary.LittleEndian.PutUint32(lenBuf[:], uint32(len(signedHeaderData)))
	h.Write(lenBuf[:])
	h.Write(signedHeaderData)
	h.Write(zipBytes)
	digest := h.Sum(nil)

	sig, err := rsa.SignPKCS1v15(rand.Reader, privKey, crypto.SHA256, digest)
	if err != nil {
		return nil, fmt.Errorf("rsa sign: %w", err)
	}

	// AsymmetricKeyProof { bytes public_key = 1; bytes signature = 2; }
	var proof bytes.Buffer
	proof.Write(encodeProtoBytes(1, pubKeyDER))
	proof.Write(encodeProtoBytes(2, sig))

	// CrxFileHeader { repeated AsymmetricKeyProof sha256_with_rsa = 2; bytes signed_header_data = 10000; }
	var header bytes.Buffer
	header.Write(encodeProtoBytes(2, proof.Bytes()))
	header.Write(encodeProtoBytes(10000, signedHeaderData))
	headerBytes := header.Bytes()

	var out bytes.Buffer
	out.Grow(12 + len(headerBytes) + len(zipBytes))
	out.WriteString("Cr24")
	binary.LittleEndian.PutUint32(lenBuf[:], 3)
	out.Write(lenBuf[:])
	binary.LittleEndian.PutUint32(lenBuf[:], uint32(len(headerBytes)))
	out.Write(lenBuf[:])
	out.Write(headerBytes)
	out.Write(zipBytes)
	return out.Bytes(), nil
}

func encodeProtoBytes(fieldNum uint64, val []byte) []byte {
	var buf bytes.Buffer
	var tmp [binary.MaxVarintLen64]byte
	n := binary.PutUvarint(tmp[:], (fieldNum<<3)|2)
	buf.Write(tmp[:n])
	n = binary.PutUvarint(tmp[:], uint64(len(val)))
	buf.Write(tmp[:n])
	buf.Write(val)
	return buf.Bytes()
}

func verifyCRX3(crx []byte, expectedExtID string) error {
	if len(crx) < 12 || string(crx[:4]) != "Cr24" {
		return errors.New("invalid CRX magic")
	}
	if ver := binary.LittleEndian.Uint32(crx[4:8]); ver != 3 {
		return fmt.Errorf("unexpected CRX version %d", ver)
	}
	hdrLen := binary.LittleEndian.Uint32(crx[8:12])
	if uint64(12)+uint64(hdrLen) > uint64(len(crx)) {
		return errors.New("truncated CRX header")
	}
	hdr := crx[12 : 12+hdrLen]
	zipBytes := crx[12+hdrLen:]

	fields, err := decodeProtoBytesFields(hdr)
	if err != nil {
		return fmt.Errorf("decode CrxFileHeader: %w", err)
	}
	proofBytes := fields[2]
	signedHeaderData := fields[10000]
	if len(proofBytes) == 0 || len(signedHeaderData) == 0 {
		return errors.New("missing sha256_with_rsa or signed_header_data")
	}

	proofFields, err := decodeProtoBytesFields(proofBytes)
	if err != nil {
		return fmt.Errorf("decode AsymmetricKeyProof: %w", err)
	}
	pubKeyDER := proofFields[1]
	sig := proofFields[2]

	signedFields, err := decodeProtoBytesFields(signedHeaderData)
	if err != nil {
		return fmt.Errorf("decode SignedData: %w", err)
	}
	crxID := signedFields[1]
	if !bytes.Equal(crxID, computeCRXID(pubKeyDER)) {
		return errors.New("crx_id does not match public key hash")
	}
	if expectedExtID != "" && encodeExtensionID(crxID) != expectedExtID {
		return fmt.Errorf("extension ID mismatch: got %s, want %s", encodeExtensionID(crxID), expectedExtID)
	}

	pubAny, err := x509.ParsePKIXPublicKey(pubKeyDER)
	if err != nil {
		return fmt.Errorf("parse public key: %w", err)
	}
	pubRSA, ok := pubAny.(*rsa.PublicKey)
	if !ok {
		return errors.New("public key is not RSA")
	}

	h := sha256.New()
	h.Write([]byte(crx3SignedDataPrefix))
	var lenBuf [4]byte
	binary.LittleEndian.PutUint32(lenBuf[:], uint32(len(signedHeaderData)))
	h.Write(lenBuf[:])
	h.Write(signedHeaderData)
	h.Write(zipBytes)
	digest := h.Sum(nil)

	if err := rsa.VerifyPKCS1v15(pubRSA, crypto.SHA256, digest, sig); err != nil {
		return fmt.Errorf("signature verification failed: %w", err)
	}
	return nil
}

func decodeProtoBytesFields(b []byte) (map[uint64][]byte, error) {
	out := make(map[uint64][]byte)
	for len(b) > 0 {
		tag, n := binary.Uvarint(b)
		if n <= 0 {
			return nil, errors.New("invalid varint tag")
		}
		b = b[n:]
		fieldNum := tag >> 3
		wireType := tag & 7
		if wireType != 2 {
			return nil, fmt.Errorf("unsupported wire type %d", wireType)
		}
		length, n := binary.Uvarint(b)
		if n <= 0 || length > uint64(len(b[n:])) {
			return nil, errors.New("invalid length-delimited field")
		}
		b = b[n:]
		out[fieldNum] = b[:length]
		b = b[length:]
	}
	return out, nil
}
