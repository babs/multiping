package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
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

func TestRunSelfUpdate_RejectsOversizedXZPayload(t *testing.T) {
	oversized := bytes.Repeat([]byte("A"), 4096)
	compressed := compressXZ(t, oversized)
	digest := sha256.Sum256(oversized)
	manifest := fmt.Sprintf("%x  multiping-linux-amd64\n", digest)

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
		maxBinaryBytes:   1024,
	})
	if !errors.Is(err, errBinaryTooLarge) {
		t.Fatalf("expected errBinaryTooLarge, got %v", err)
	}

	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if !bytes.Equal(got, original) {
		t.Fatalf("target modified despite oversized payload: %q", got)
	}
}

func TestNewUpdateHTTPClient_RejectsHTTPSDowngrade(t *testing.T) {
	var httpHit atomic.Bool
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		httpHit.Store(true)
		_, _ = w.Write([]byte("downgraded"))
	}))
	defer httpSrv.Close()

	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, httpSrv.URL, http.StatusFound)
	}))
	defer tlsSrv.Close()

	client := newUpdateHTTPClient()
	client.Transport = tlsSrv.Client().Transport

	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, tlsSrv.URL, nil)
	if err != nil {
		t.Fatalf("NewRequestWithContext: %v", err)
	}
	resp, err := client.Do(req)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "refusing redirect downgrade") {
		t.Fatalf("expected redirect downgrade error, got %v", err)
	}
	if httpHit.Load() {
		t.Fatal("downgraded HTTP endpoint must not be reached")
	}
}

func TestRunSelfUpdate_DevVersionConfirmation(t *testing.T) {
	newBinary := []byte("dev-confirmed-binary")
	compressed := compressXZ(t, newBinary)
	digest := sha256.Sum256(newBinary)
	manifest := fmt.Sprintf("%x  multiping-linux-amd64\n", digest)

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

	tests := []struct {
		name        string
		stdin       string
		wantErr     bool
		wantUpdated bool
	}{
		{name: "empty EOF aborts", stdin: "", wantErr: true, wantUpdated: false},
		{name: "partial input without newline aborts", stdin: "yes", wantErr: true, wantUpdated: false},
		{name: "newline confirms", stdin: "\n", wantErr: false, wantUpdated: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			target := filepath.Join(t.TempDir(), "multiping")
			original := []byte("old-dev-binary")
			if err := os.WriteFile(target, original, 0o755); err != nil {
				t.Fatalf("WriteFile: %v", err)
			}

			err := runSelfUpdate(context.Background(), updateConfig{
				latestReleaseURL: srv.URL + "/releases/latest",
				downloadBaseURL:  srv.URL + "/download",
				client:           srv.Client(),
				goos:             "linux",
				goarch:           "amd64",
				currentVersion:   "v0.0.0",
				stdin:            strings.NewReader(tc.stdin),
				targetPath:       target,
			})
			if tc.wantErr && err == nil {
				t.Fatal("expected confirmation error, got nil")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			got, err := os.ReadFile(target)
			if err != nil {
				t.Fatalf("ReadFile: %v", err)
			}
			want := original
			if tc.wantUpdated {
				want = newBinary
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("target content = %q, want %q", got, want)
			}
		})
	}
}
