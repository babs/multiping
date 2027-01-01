package main

import (
	"bufio"
	"context"
	"crypto"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/minio/selfupdate"
	"github.com/ulikunitz/xz"
	"golang.org/x/mod/semver"
)

const (
	defaultLatestReleaseURL = "https://api.github.com/repos/babs/multiping/releases/latest"
	defaultDownloadBaseURL  = "https://github.com/babs/multiping/releases/download"
	maxMetadataBytes        = 1 << 20  // 1 MiB cap for release JSON and checksum manifests
	defaultMaxBinaryBytes   = 64 << 20 // 64 MiB cap on compressed and decompressed release binary
	metadataHTTPTimeout     = 60 * time.Second
	downloadHTTPTimeout     = 10 * time.Minute
)

var errBinaryTooLarge = errors.New("downloaded binary exceeds maximum allowed size")

type githubRelease struct {
	TagName string `json:"tag_name"`
	Name    string `json:"name"`
}

type updateConfig struct {
	latestReleaseURL string
	downloadBaseURL  string
	client           *http.Client
	goos             string
	goarch           string
	currentVersion   string
	stdin            io.Reader
	targetPath       string
	maxBinaryBytes   int64
}

func newUpdateHTTPClient() *http.Client {
	return &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			if len(via) > 0 && via[0].URL.Scheme == "https" && req.URL.Scheme != "https" {
				return fmt.Errorf("refusing redirect downgrade from https to %s", req.URL.Scheme)
			}
			return nil
		},
	}
}

type maxBytesReader struct {
	r         io.Reader
	remaining int64
}

func (m *maxBytesReader) Read(p []byte) (int, error) {
	if m.remaining <= 0 {
		var extra [1]byte
		n, err := m.r.Read(extra[:])
		if n > 0 {
			return 0, errBinaryTooLarge
		}
		if err != nil {
			return 0, err
		}
		return 0, io.EOF
	}
	if int64(len(p)) > m.remaining {
		p = p[:m.remaining]
	}
	n, err := m.r.Read(p)
	m.remaining -= int64(n)
	return n, err
}

func selfUpdate(ctx context.Context) error {
	return runSelfUpdate(ctx, updateConfig{
		latestReleaseURL: defaultLatestReleaseURL,
		downloadBaseURL:  defaultDownloadBaseURL,
		client:           newUpdateHTTPClient(),
		goos:             runtime.GOOS,
		goarch:           runtime.GOARCH,
		currentVersion:   Version,
		stdin:            os.Stdin,
		maxBinaryBytes:   defaultMaxBinaryBytes,
	})
}

func runSelfUpdate(ctx context.Context, cfg updateConfig) error {
	if cfg.maxBinaryBytes <= 0 {
		cfg.maxBinaryBytes = defaultMaxBinaryBytes
	}

	metaCtx, metaCancel := context.WithTimeout(ctx, metadataHTTPTimeout)
	defer metaCancel()

	latestRelease, err := fetchLatestRelease(metaCtx, cfg.client, cfg.latestReleaseURL, cfg.currentVersion)
	if err != nil {
		return err
	}

	log.Printf("current version: %s, latest release: %s", cfg.currentVersion, latestRelease)

	switch semver.Compare(latestRelease, cfg.currentVersion) {
	case -1:
		log.Println("you have a newer version, wut ?!?")
		return nil
	case 0:
		log.Println("already latest version")
		return nil
	case 1:
		log.Println("new version detected, upgrading")
		if cfg.currentVersion == "v0.0.0" {
			log.Println("development release detected, press enter to proceed")
			if _, err := bufio.NewReader(cfg.stdin).ReadBytes('\n'); err != nil {
				return fmt.Errorf("read confirmation: %w", err)
			}
		}
	}

	binaryName := fmt.Sprintf("multiping-%s-%s", cfg.goos, cfg.goarch)
	if cfg.goos == "windows" {
		binaryName += ".exe"
	}
	assetName := binaryName + ".xz"
	baseURL := strings.TrimRight(cfg.downloadBaseURL, "/")
	downloadLink := fmt.Sprintf("%s/%s/%s", baseURL, latestRelease, assetName)
	checksumLink := fmt.Sprintf("%s/%s/multiping.sha256sum", baseURL, latestRelease)

	opts := selfupdate.Options{
		TargetPath: cfg.targetPath,
		Hash:       crypto.SHA256,
	}
	if err := opts.CheckPermissions(); err != nil {
		log.Printf("won't perform self update: %s\n\nIf you want to update manually, you can get the latest version for your platform at:\n -> %s\n", err, downloadLink)
		return nil
	}

	checksumCtx, checksumCancel := context.WithTimeout(ctx, metadataHTTPTimeout)
	defer checksumCancel()

	checksum, err := fetchChecksum(checksumCtx, cfg.client, checksumLink, binaryName, cfg.currentVersion)
	if err != nil {
		return err
	}
	opts.Checksum = checksum

	dlCtx, dlCancel := context.WithTimeout(ctx, downloadHTTPTimeout)
	defer dlCancel()

	log.Printf("downloading %s", downloadLink)
	req, err := http.NewRequestWithContext(dlCtx, http.MethodGet, downloadLink, nil)
	if err != nil {
		return fmt.Errorf("build download request: %w", err)
	}
	req.Header.Set("User-Agent", "multiping/"+cfg.currentVersion)

	resp, err := cfg.client.Do(req)
	if err != nil {
		return fmt.Errorf("download release: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download release %s: unexpected HTTP status %s", downloadLink, resp.Status)
	}

	boundedBody := &maxBytesReader{r: resp.Body, remaining: cfg.maxBinaryBytes}
	xzReader, err := xz.NewReader(boundedBody)
	if err != nil {
		return fmt.Errorf("init xz reader: %w", err)
	}
	boundedBinary := &maxBytesReader{r: xzReader, remaining: cfg.maxBinaryBytes}

	if err := selfupdate.Apply(boundedBinary, opts); err != nil {
		return fmt.Errorf("unable to upgrade: %w", err)
	}

	log.Println("upgrade complete, happy multiping-ing :-)")
	return nil
}

func fetchLatestRelease(ctx context.Context, client *http.Client, apiURL, currentVersion string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiURL, nil)
	if err != nil {
		return "", fmt.Errorf("build latest release request: %w", err)
	}
	req.Header.Set("User-Agent", "multiping/"+currentVersion)
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("fetch latest release: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("fetch latest release: unexpected HTTP status %s", resp.Status)
	}

	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxMetadataBytes)).Decode(&rel); err != nil {
		return "", fmt.Errorf("decode latest release: %w", err)
	}

	version := rel.TagName
	if version == "" {
		version = rel.Name
	}
	if !semver.IsValid(version) {
		return "", fmt.Errorf("invalid release version %q", version)
	}
	return version, nil
}

func fetchChecksum(ctx context.Context, client *http.Client, checksumURL, binaryName, currentVersion string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, checksumURL, nil)
	if err != nil {
		return nil, fmt.Errorf("build checksum request: %w", err)
	}
	req.Header.Set("User-Agent", "multiping/"+currentVersion)

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch checksums: %w", err)
	}
	defer func() {
		_ = resp.Body.Close()
	}()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch checksums %s: unexpected HTTP status %s", checksumURL, resp.Status)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxMetadataBytes))
	if err != nil {
		return nil, fmt.Errorf("read checksums: %w", err)
	}

	return parseChecksumFile(string(data), binaryName)
}

func parseChecksumFile(content, targetName string) ([]byte, error) {
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		name = strings.TrimPrefix(name, "./")
		if name != targetName {
			continue
		}
		sum, err := hex.DecodeString(fields[0])
		if err != nil || len(sum) != crypto.SHA256.Size() {
			return nil, fmt.Errorf("invalid sha256 digest for %s", targetName)
		}
		return sum, nil
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("scan checksums: %w", err)
	}
	return nil, fmt.Errorf("checksum for %s not found in manifest", targetName)
}
