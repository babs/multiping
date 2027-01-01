package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ulikunitz/xz"
)

func compressXZ(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := xz.NewWriter(&buf)
	if err != nil {
		t.Fatalf("xz.NewWriter: %v", err)
	}
	if _, err := w.Write(raw); err != nil {
		t.Fatalf("xz write: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("xz close: %v", err)
	}
	return buf.Bytes()
}

func TestParseChecksumFile(t *testing.T) {
	validHex := strings.Repeat("ab", 32)
	manifest := validHex + "  multiping-linux-amd64\n" +
		strings.Repeat("cd", 32) + "  multiping-linux-amd64.xz\n" +
		strings.Repeat("ef", 32) + " *./multiping-windows-amd64.exe\n"

	sum, err := parseChecksumFile(manifest, "multiping-linux-amd64")
	if err != nil {
		t.Fatalf("parseChecksumFile linux: %v", err)
	}
	if hex.EncodeToString(sum) != validHex {
		t.Fatalf("got %x, want %s", sum, validHex)
	}

	winSum, err := parseChecksumFile(manifest, "multiping-windows-amd64.exe")
	if err != nil {
		t.Fatalf("parseChecksumFile windows: %v", err)
	}
	if hex.EncodeToString(winSum) != strings.Repeat("ef", 32) {
		t.Fatalf("got %x, want ef...", winSum)
	}

	if _, err := parseChecksumFile(manifest, "multiping-darwin-arm64"); err == nil {
		t.Fatal("expected error for missing binary checksum")
	}

	if _, err := parseChecksumFile("not-a-hash  multiping-linux-amd64\n", "multiping-linux-amd64"); err == nil {
		t.Fatal("expected error for malformed hash")
	}
}

func TestRunSelfUpdate_VerifiesChecksumAndAppliesBinary(t *testing.T) {
	newBinary := []byte("new-multiping-binary-content")
	compressed := compressXZ(t, newBinary)
	digest := sha256.Sum256(newBinary)
	manifest := fmt.Sprintf("%x  multiping-linux-amd64\n", digest)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			_, _ = w.Write([]byte(`{"tag_name":"v2.0.0","name":"v2.0.0"}`))
		case "/download/v2.0.0/multiping.sha256sum":
			_, _ = w.Write([]byte(manifest))
		case "/download/v2.0.0/multiping-linux-amd64.xz":
			_, _ = w.Write(compressed)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	target := filepath.Join(t.TempDir(), "multiping")
	if err := os.WriteFile(target, []byte("old-binary"), 0o755); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	err := runSelfUpdate(context.Background(), updateConfig{
		latestReleaseURL: srv.URL + "/releases/latest",
		downloadBaseURL:  srv.URL + "/download",
		client:           srv.Client(),
		goos:             "linux",
		goarch:           "amd64",
		currentVersion:   "v1.5.3",
		stdin:            strings.NewReader("\n"),
		targetPath:       target,
	})
	if err != nil {
		t.Fatalf("runSelfUpdate: %v", err)
	}

	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !bytes.Equal(got, newBinary) {
		t.Fatalf("updated binary = %q, want %q", got, newBinary)
	}
}

func TestRunSelfUpdate_RejectsChecksumMismatch(t *testing.T) {
	newBinary := []byte("tampered-binary")
	compressed := compressXZ(t, newBinary)
	wrongDigest := sha256.Sum256([]byte("expected-binary"))
	manifest := fmt.Sprintf("%x  multiping-linux-amd64\n", wrongDigest)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/latest":
			_, _ = w.Write([]byte(`{"tag_name":"v2.0.0"}`))
		case "/download/v2.0.0/multiping.sha256sum":
			_, _ = w.Write([]byte(manifest))
		case "/download/v2.0.0/multiping-linux-amd64.xz":
			_, _ = w.Write(compressed)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	target := filepath.Join(t.TempDir(), "multiping")
	original := []byte("old-binary")
	if err := os.WriteFile(target, original, 0o755); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}

	err := runSelfUpdate(context.Background(), updateConfig{
		latestReleaseURL: srv.URL + "/releases/latest",
		downloadBaseURL:  srv.URL + "/download",
		client:           srv.Client(),
		goos:             "linux",
		goarch:           "amd64",
		currentVersion:   "v1.5.3",
		stdin:            strings.NewReader("\n"),
		targetPath:       target,
	})
	if err == nil {
		t.Fatal("expected checksum mismatch error")
	}

	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !bytes.Equal(got, original) {
		t.Fatalf("target was modified despite checksum mismatch: %q", got)
	}
}

func TestRunSelfUpdate_HandlesHTTPErrorAndUpToDate(t *testing.T) {
	rateLimited := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "rate limit", http.StatusForbidden)
	}))
	defer rateLimited.Close()

	err := runSelfUpdate(context.Background(), updateConfig{
		latestReleaseURL: rateLimited.URL,
		downloadBaseURL:  rateLimited.URL,
		client:           rateLimited.Client(),
		goos:             "linux",
		goarch:           "amd64",
		currentVersion:   "v1.5.3",
		stdin:            strings.NewReader(""),
	})
	if err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("expected HTTP 403 error, got %v", err)
	}

	sameVersion := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"tag_name":"v1.5.3"}`))
	}))
	defer sameVersion.Close()

	if err := runSelfUpdate(context.Background(), updateConfig{
		latestReleaseURL: sameVersion.URL,
		downloadBaseURL:  sameVersion.URL,
		client:           sameVersion.Client(),
		goos:             "linux",
		goarch:           "amd64",
		currentVersion:   "v1.5.3",
		stdin:            strings.NewReader(""),
	}); err != nil {
		t.Fatalf("expected nil on up-to-date version, got %v", err)
	}
}
