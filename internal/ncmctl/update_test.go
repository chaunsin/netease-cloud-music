// Copyright (c) 2024-2026 chaunsin
// SPDX-License-Identifier: MIT

package ncmctl

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testLatestPath   = "/https://github.com/chaunsin/netease-cloud-music/releases/latest"
	testTagPath      = "/https://github.com/chaunsin/netease-cloud-music/releases/tag/"
	testDownloadPath = "/https://github.com/chaunsin/netease-cloud-music/releases/download/"
)

func TestCompareSemver(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		left   string
		right  string
		want   int
		errMsg string
	}{
		{name: "equal with build metadata", left: "v1.2.3", right: "1.2.3+build.7", want: 0},
		{name: "major wins", left: "2.0.0", right: "1.99.99", want: 1},
		{name: "prerelease is lower", left: "1.2.3", right: "1.2.3-rc.1", want: 1},
		{name: "numeric prerelease compare", left: "1.2.3-alpha.2", right: "1.2.3-alpha.10", want: -1},
		{name: "numeric before alphanumeric", left: "1.2.3-1", right: "1.2.3-alpha", want: -1},
		{name: "shorter prerelease list is lower", left: "1.2.3-alpha", right: "1.2.3-alpha.1", want: -1},
		{name: "identical", left: "1.2.3", right: "1.2.3", want: 0},
		{name: "identical prerelease", left: "v1.2.3-rc.1", right: "1.2.3-rc.1", want: 0},
		{name: "build metadata ignored", left: "1.2.3-rc.1+build.5", right: "1.2.3-rc.1", want: 0},
		{name: "hyphens in build metadata", left: "1.2.3+build-7", right: "1.2.3", want: 0},
		{name: "Go pseudo-version", left: "v1.2.4-0.20261225042521-112051d33293+dirty", right: "v1.2.3", want: 1},
		{name: "huge numeric prerelease", left: "1.2.3-99999999999999999999", right: "1.2.3-100000000000000000000", want: -1},
		{name: "big numbers", left: "999999999999999999999.0.0", right: "1.0.0", want: 1},
		{name: "leading zeros invalid", left: "1.02.3", right: "1.2.3", errMsg: "invalid SemVer"},
		{name: "zero prerelease", left: "v1.2.3-0", right: "1.2.3-1", want: -1},
		{name: "alphanumeric prerelease", left: "1.2.3-rc.01a+001", right: "1.2.3-rc.01a", want: 0},
		{name: "leading zero in prerelease", left: "v1.2.3-01", errMsg: "invalid SemVer"},
		{name: "leading zero after dot", left: "1.2.3-rc.00+1", errMsg: "invalid SemVer"},
		{name: "missing minor", left: "1.2", right: "1.2.3", errMsg: "invalid SemVer"},
		{name: "not a version", left: "abc", right: "1.2.3", errMsg: "invalid SemVer"},
		{name: "empty", left: "", right: "1.2.3", errMsg: "invalid SemVer"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			left, err := parseSemver(tt.left)
			if tt.errMsg != "" {
				require.ErrorContains(t, err, tt.errMsg)
				return
			}

			require.NoError(t, err)

			right, err := parseSemver(tt.right)
			require.NoError(t, err)
			require.Equal(t, tt.want, left.Compare(right))
		})
	}
}

func TestAssetName(t *testing.T) {
	t.Parallel()

	osNames := map[string]string{
		"linux": "Linux", "darwin": "Darwin", "windows": "Windows",
		"freebsd": "Freebsd", "openbsd": "Openbsd", "netbsd": "Netbsd",
	}
	archNames := map[string]string{
		"amd64": "x86_64", "386": "i386", "arm64": "arm64", "s390x": "s390x",
		"ppc64": "ppc64", "ppc64le": "ppc64le", "riscv64": "riscv64",
		"mips": "mips", "mipsle": "mipsle", "mips64": "mips64", "mips64le": "mips64le",
		"loong64": "loong64",
	}

	for goos, osName := range osNames {
		for goarch, archName := range archNames {
			want := "ncmctl_" + osName + "_" + archName + ".tar.gz"
			if goos == "windows" {
				want = "ncmctl_" + osName + "_" + archName + ".zip"
			}

			got, err := assetName(goos, goarch, "")
			require.NoError(t, err)
			require.Equal(t, want, got)
		}
	}

	got, err := assetName("linux", "arm", "6")
	require.NoError(t, err)
	require.Equal(t, "ncmctl_Linux_armv6.tar.gz", got)

	_, err = assetName("linux", "arm", "7")
	require.ErrorContains(t, err, "unsupported GOARM: 7")
	_, err = assetName("plan9", "amd64", "")
	require.ErrorContains(t, err, "unsupported GOOS: plan9")
	_, err = assetName("linux", "wasm", "")
	require.ErrorContains(t, err, "unsupported GOARCH: wasm")
}

func TestValidateProxy(t *testing.T) {
	t.Parallel()

	invalid := []string{
		"http://insecure.example/",
		"https:///missing-host",
		"https://:",
		"https://@/",
		"https://example.com:0/",
		"https://example.com:65536/",
		"https://example.com:not-a-port/",
		"https://example.com:/",
		"https://example.com/path?token=hidden",
		"https://example.com/path?",
		"https://example.com/path#fragment",
		"https://example.com/path#",
	}
	for _, prefix := range invalid {
		_, err := validateProxy(prefix)
		require.Error(t, err, "prefix %q", prefix)
	}

	got, err := validateProxy("https://proxy.example/private-token/")
	require.NoError(t, err)
	require.Equal(t, "https://proxy.example/private-token/", got)

	got, err = validateProxy("https://proxy.example")
	require.NoError(t, err)
	require.Equal(t, "https://proxy.example/", got)

	got, err = validateProxy("HTTPS://proxy.example/a%2Fb///")
	require.NoError(t, err)
	require.Equal(t, "https://proxy.example/a%2Fb/", got)

	_, err = validateProxy("https://user:secret@proxy.example/")
	require.Error(t, err)
}

func TestRouteName(t *testing.T) {
	t.Parallel()

	got := routeName("https://user:secret@proxy.example:8443/private/token?access=hidden")
	require.Equal(t, "HTTPS proxy proxy.example:8443", got)
	require.Equal(t, "GitHub", routeName(""))
	require.Equal(t, "HTTPS proxy proxy.example", routeName("https://proxy.example/"))
	require.Equal(t, "configured HTTPS proxy", routeName("https://bad host/"))
}

func TestVersionFromReleaseURL(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		releaseURL string
		prefix     string
		want       string
		errMsg     string
	}{
		{name: "direct", releaseURL: githubRepoURL + "/releases/tag/v1.2.3", want: "v1.2.3"},
		{name: "proxy prefix", releaseURL: "https://proxy.example/" + githubRepoURL + "/releases/tag/v1.2.3-alpha.4", prefix: "https://proxy.example/", want: "v1.2.3-alpha.4"},
		{name: "bounce back to github", releaseURL: githubRepoURL + "/releases/tag/v1.2.3", prefix: "https://proxy.example/", want: "v1.2.3"},
		{name: "foreign repository", releaseURL: "https://github.com/other/releases/tag/v1.2.3", errMsg: "unexpected release URL"},
		{
			name:       "foreign repository via proxy",
			releaseURL: "https://proxy.example/" + "https://github.com/other/releases/tag/v1.2.3",
			prefix:     "https://proxy.example/",
			errMsg:     "unexpected release URL",
		},
		{name: "extra path", releaseURL: githubRepoURL + "/releases/tag/v1.2.3/notes", errMsg: "invalid release tag"},
		{name: "query", releaseURL: githubRepoURL + "/releases/tag/v1.2.3?x=1", errMsg: "invalid release tag"},
		{name: "tag without v", releaseURL: githubRepoURL + "/releases/tag/1.2.3", errMsg: "invalid release tag"},
		{name: "numeric prerelease leading zero", releaseURL: releaseTagPrefix + "v1.2.3-rc.01", errMsg: "invalid release tag"},
		{name: "alphanumeric prerelease and build", releaseURL: releaseTagPrefix + "v1.2.3-01a+001", want: "v1.2.3-01a+001"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := versionFromReleaseURL(tt.releaseURL, tt.prefix)
			if tt.errMsg != "" {
				require.ErrorContains(t, err, tt.errMsg)
				return
			}

			require.NoError(t, err)
			require.Equal(t, tt.want, got)
		})
	}
}

// Inject only the Windows file operations so the rollback paths run on every platform.
func TestReplaceExecutableWindows(t *testing.T) {
	t.Parallel()

	u, _, _ := newUpdateHarness(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "ncmctl")
	staged := filepath.Join(dir, ".staged")

	require.NoError(t, os.WriteFile(target, []byte("old"), 0o600))
	require.NoError(t, os.WriteFile(staged, []byte("new"), 0o600))

	require.NoError(t, u.replaceWindowsExecutable(target, staged, os.Rename, os.Remove))

	content, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, "new", string(content))

	_, err = os.Stat(target + ".old")
	require.True(t, os.IsNotExist(err))
}

func TestReplaceExecutableWindowsRollback(t *testing.T) {
	t.Parallel()

	u, _, _ := newUpdateHarness(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "ncmctl")
	require.NoError(t, os.WriteFile(target, []byte("old"), 0o600))
	staged := filepath.Join(t.TempDir(), "missing", "staged")

	err := u.replaceWindowsExecutable(target, staged, os.Rename, os.Remove)
	require.ErrorContains(t, err, "stage new binary")

	content, readErr := os.ReadFile(target)
	require.NoError(t, readErr)
	require.Equal(t, "old", string(content))

	_, statErr := os.Stat(target + ".old")
	require.True(t, os.IsNotExist(statErr))
}

func TestReplaceExecutableWindowsRollbackFailure(t *testing.T) {
	t.Parallel()

	u, _, _ := newUpdateHarness(t)
	target := filepath.Join(t.TempDir(), "ncmctl.exe")
	require.NoError(t, os.WriteFile(target, []byte("old"), 0o600))

	stageErr := errors.New("replacement failed")
	rollbackErr := errors.New("restore failed")
	rename := func(from, to string) error {
		switch from {
		case target:
			return os.Rename(from, to)
		case target + ".old":
			return rollbackErr
		default:
			return stageErr
		}
	}

	err := u.replaceWindowsExecutable(target, "staged", rename, os.Remove)
	require.ErrorIs(t, err, stageErr)
	require.ErrorIs(t, err, rollbackErr)
	require.ErrorContains(t, err, target+".old")
	content, readErr := os.ReadFile(target + ".old")
	require.NoError(t, readErr)
	require.Equal(t, "old", string(content))
}

func TestReplaceExecutableWindowsMissingTarget(t *testing.T) {
	t.Parallel()

	u, _, _ := newUpdateHarness(t)
	dir := t.TempDir()
	target := filepath.Join(dir, "missing")
	staged := filepath.Join(dir, ".staged")
	require.NoError(t, os.WriteFile(staged, []byte("new"), 0o600))
	require.NoError(t, os.WriteFile(target+".old", []byte("previous"), 0o600))

	require.NoError(t, u.replaceWindowsExecutable(target, staged, os.Rename, os.Remove))

	content, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, "new", string(content))

	_, err = os.Stat(target + ".old")
	require.True(t, os.IsNotExist(err))
}

func TestReplaceExecutableWindowsRecoveryFailurePreservesBackup(t *testing.T) {
	t.Parallel()

	u, _, _ := newUpdateHarness(t)
	target := filepath.Join(t.TempDir(), "ncmctl.exe")
	require.NoError(t, os.WriteFile(target+".old", []byte("previous"), 0o600))
	err := u.replaceWindowsExecutable(target, target+".missing", os.Rename, os.Remove)
	require.ErrorIs(t, err, fs.ErrNotExist)
	data, err := os.ReadFile(target + ".old")
	require.NoError(t, err)
	require.Equal(t, "previous", string(data))
}

// TestReplaceExecutableWindowsOldRemoveWarning covers a locked backup during
// both a regular upgrade and recovery after a previous interrupted upgrade.
func TestReplaceExecutableWindowsOldRemoveWarning(t *testing.T) {
	t.Parallel()

	for _, oldName := range []string{"ncmctl.exe", "ncmctl.exe.old"} {
		t.Run(oldName, func(t *testing.T) {
			t.Parallel()

			u, _, errOut := newUpdateHarness(t)
			dir := t.TempDir()
			target := filepath.Join(dir, "ncmctl.exe")
			staged := filepath.Join(dir, ".staged")
			require.NoError(t, os.WriteFile(filepath.Join(dir, oldName), []byte("old"), 0o600))
			require.NoError(t, os.WriteFile(staged, []byte("new"), 0o600))

			remove := func(string) error { return fs.ErrPermission }
			require.NoError(t, u.replaceWindowsExecutable(target, staged, os.Rename, remove))

			content, err := os.ReadFile(target)
			require.NoError(t, err)
			require.Equal(t, "new", string(content))
			require.FileExists(t, target+".old")
			require.Contains(t, errOut.String(), "The previous binary could not be removed ("+target+".old)")
		})
	}
}

func TestDownloadFileSizeLimit(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		response func(w http.ResponseWriter)
	}{
		{
			name: "content length exceeded",
			response: func(w http.ResponseWriter) {
				w.Header().Set("Content-Length", "999999")
				_, _ = w.Write([]byte("x"))
			},
		},
		{
			name: "streamed body exceeded",
			response: func(w http.ResponseWriter) {
				_, _ = io.WriteString(w, strings.Repeat("x", 4096))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				tt.response(w)
			}))
			t.Cleanup(server.Close)

			dest := filepath.Join(t.TempDir(), "out.part")
			_, err := downloadFile(t.Context(), server.Client(), server.URL, dest, time.Second, 1024)
			require.Error(t, err)
			require.ErrorContains(t, err, "size limit")

			_, statErr := os.Stat(dest)
			require.True(t, os.IsNotExist(statErr))
		})
	}
}

func TestExtractBinarySizeLimit(t *testing.T) {
	t.Parallel()

	entries := []archiveEntry{{name: "ncmctl", mode: 0o755, content: bytes.Repeat([]byte("x"), 2048)}}

	tests := []struct {
		name       string
		archiveExt string
	}{
		{name: "tar.gz", archiveExt: "tar.gz"},
		{name: "zip", archiveExt: "zip"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			archivePath := filepath.Join(dir, "release."+tt.archiveExt)

			var data []byte
			if tt.archiveExt == "zip" {
				data = makeZip(t, entries)
			} else {
				data = makeTarGz(t, entries)
			}

			require.NoError(t, os.WriteFile(archivePath, data, 0o600))

			_, err := extractBinaryFromArchive(archivePath, dir, "ncmctl", 1024)
			require.ErrorIs(t, err, errEntryTooLarge)

			leftovers, globErr := filepath.Glob(filepath.Join(dir, ".ncmctl.update-*"))
			require.NoError(t, globErr)
			require.Empty(t, leftovers)
		})
	}
}

func TestBuildRoutes(t *testing.T) {
	t.Parallel()

	got, err := buildRoutes("", false)
	require.NoError(t, err)
	require.Equal(t, append(append([]string{}, defaultGithubProxies...), ""), got)

	got, err = buildRoutes("", true)
	require.NoError(t, err)
	require.Equal(t, []string{""}, got)

	got, err = buildRoutes("https://a.example/ https://b.example/", true)
	require.NoError(t, err)
	require.Equal(t, []string{"https://a.example/", "https://b.example/", ""}, got)

	_, err = buildRoutes("https://a.example http://b.example", true)
	require.ErrorContains(t, err, "invalid HTTPS proxy at position 2: scheme must be https")
}

func TestNewUpdateHTTPClientRejectsNonHTTPSRedirect(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://example.com/", http.StatusFound)
	}))
	t.Cleanup(server.Close)

	_, err := newUpdateHTTPClient().Head(server.URL) //nolint:bodyclose // The client reports a redirect error before returning the response body.
	require.Error(t, err)
	require.ErrorContains(t, err, "redirect to a non-HTTPS URL")
}

func TestUpdateRedirectLimit(t *testing.T) {
	t.Parallel()

	client := newUpdateHTTPClient()
	transport, ok := client.Transport.(*http.Transport)
	require.True(t, ok)
	require.Nil(t, transport.Proxy)
	require.True(t, transport.ForceAttemptHTTP2)
	require.Positive(t, transport.IdleConnTimeout)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodHead, releaseLatestURL, http.NoBody)
	require.NoError(t, err)
	require.NoError(t, client.CheckRedirect(req, make([]*http.Request, 9)))
	require.ErrorContains(t, client.CheckRedirect(req, make([]*http.Request, 10)), "10 redirects")
}

func TestUpdateRedirectOmitsProxyPath(t *testing.T) {
	t.Parallel()

	for _, method := range []string{http.MethodHead, http.MethodGet} {
		t.Run(method, func(t *testing.T) {
			t.Parallel()

			client := newUpdateHTTPClient()

			var headers []string

			client.Transport = mediaRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
				resp := &http.Response{Request: req, StatusCode: http.StatusOK, Header: make(http.Header), Body: http.NoBody}
				if req.URL.Host == "mirror.example" {
					resp.StatusCode = http.StatusFound
					resp.Header.Set("Location", releaseTagPrefix+"v1.2.3")
				} else {
					headers = append(headers, req.Referer())
				}
				return resp, nil
			})

			req, err := http.NewRequestWithContext(t.Context(), method, "https://mirror.example/private-path/"+releaseLatestURL, http.NoBody)
			require.NoError(t, err)
			resp, err := client.Do(req)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			require.Equal(t, []string{""}, headers)
		})
	}
}

func TestWriteStagedBinaryReadFailure(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	src := io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(io.ErrUnexpectedEOF))
	staged, err := writeStagedBinary(dir, src, 1024)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	require.Empty(t, staged)

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)
}

func TestExtractBinaryFromArchive(t *testing.T) {
	t.Parallel()

	valid := []byte("#!/bin/sh\necho v1.2.3\n")

	tests := []struct {
		name       string
		entries    []archiveEntry
		archiveExt string
		errMsg     string
	}{
		{name: "valid tar.gz", entries: []archiveEntry{{name: "ncmctl", mode: 0o755, content: valid}}, archiveExt: "tar.gz"},
		{name: "traversal entry skipped", entries: []archiveEntry{{name: "../evil", mode: 0o755, content: []byte("x")}, {name: "ncmctl", mode: 0o755, content: valid}}, archiveExt: "tar.gz"},
		{name: "only traversal entry", entries: []archiveEntry{{name: "../evil", mode: 0o755, content: []byte("x")}}, archiveExt: "tar.gz", errMsg: "does not contain"},
		{name: "symlink entry", entries: []archiveEntry{{name: "ncmctl", mode: 0o755, symlink: "/usr/bin/ncmctl"}}, archiveExt: "tar.gz", errMsg: "does not contain"},
		{name: "empty archive", entries: nil, archiveExt: "tar.gz", errMsg: "does not contain"},
		{name: "valid zip", entries: []archiveEntry{{name: "ncmctl", mode: 0o755, content: valid}}, archiveExt: "zip"},
		{name: "downloaded zip", entries: []archiveEntry{{name: "ncmctl.exe", mode: 0o755, content: valid}}, archiveExt: "zip.part"},
		{name: "downloaded tar.gz", entries: []archiveEntry{{name: "ncmctl", mode: 0o755, content: valid}}, archiveExt: "tar.gz.part"},
		{name: "directory entry zip", entries: []archiveEntry{{name: "ncmctl/", mode: 0o755, content: nil}}, archiveExt: "zip", errMsg: "does not contain"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			archivePath := filepath.Join(t.TempDir(), "release."+tt.archiveExt)

			binaryName := "ncmctl"
			if tt.archiveExt == "zip.part" {
				binaryName = "ncmctl.exe"
			}

			var data []byte
			if strings.HasPrefix(tt.archiveExt, "zip") {
				data = makeZip(t, tt.entries)
			} else {
				data = makeTarGz(t, tt.entries)
			}

			require.NoError(t, os.WriteFile(archivePath, data, 0o600))

			staged, err := extractBinaryFromArchive(archivePath, t.TempDir(), binaryName, archiveMaxSize)
			if tt.errMsg != "" {
				require.ErrorContains(t, err, tt.errMsg)
				return
			}

			require.NoError(t, err)

			defer func() { _ = os.Remove(staged) }()

			info, statErr := os.Stat(staged)
			require.NoError(t, statErr)
			require.True(t, info.Mode().IsRegular())

			if runtime.GOOS != "windows" {
				require.Equal(t, fs.FileMode(0o755), info.Mode().Perm())
			}

			content, readErr := os.ReadFile(staged)
			require.NoError(t, readErr)
			require.Equal(t, valid, content)
		})
	}
}

func TestBinaryVersion(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "ncmctl")
	writeVersionScript(t, path, "v1.2.3")

	got, err := binaryVersion(t.Context(), path)
	require.NoError(t, err)
	require.Equal(t, "v1.2.3", got)

	writeRawScript(t, path, "#!/bin/sh\necho ncmctl\n")
	_, err = binaryVersion(t.Context(), path)
	require.ErrorContains(t, err, "no Version line found")

	writeRawScript(t, path, "#!/bin/sh\necho 'Version: '\n")
	_, err = binaryVersion(t.Context(), path)
	require.ErrorContains(t, err, "no Version line found")
}

func TestExecBinaryOutputETXTBSY(t *testing.T) {
	t.Parallel()

	busy := &os.PathError{Op: "fork/exec", Path: "ncmctl", Err: syscall.ETXTBSY}

	synctest.Test(t, func(t *testing.T) {
		start := time.Now()

		var calls []time.Duration

		out, err := execBinaryOutput(t.Context(), func() ([]byte, error) {
			calls = append(calls, time.Since(start))
			if len(calls) < 3 {
				return nil, busy
			}
			return []byte("Version: v1.2.3\n"), nil
		})
		require.NoError(t, err)
		require.Equal(t, []byte("Version: v1.2.3\n"), out)
		require.Equal(t, []time.Duration{0, binaryVersionRetryDelay, 3 * binaryVersionRetryDelay}, calls)

		attempts := 0
		_, err = execBinaryOutput(t.Context(), func() ([]byte, error) {
			attempts++
			return nil, busy
		})
		require.ErrorIs(t, err, syscall.ETXTBSY)
		require.Equal(t, binaryVersionAttempts, attempts)

		attempts = 0
		_, err = execBinaryOutput(t.Context(), func() ([]byte, error) {
			attempts++
			return nil, &os.PathError{Op: "fork/exec", Path: "ncmctl", Err: syscall.ENOENT}
		})
		require.ErrorIs(t, err, syscall.ENOENT)
		require.Equal(t, 1, attempts)

		ctx, cancel := context.WithTimeout(t.Context(), binaryVersionRetryDelay/2)
		defer cancel()

		start = time.Now()
		_, err = execBinaryOutput(ctx, func() ([]byte, error) { return nil, busy })
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.Equal(t, binaryVersionRetryDelay/2, time.Since(start))
	})
}

func TestShouldInstall(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		installed string
		latest    string
		proceed   bool
		stdoutHas string
		stderrHas string
	}{
		{name: "up to date", installed: "v1.2.3", latest: "v1.2.3", stdoutHas: "ncmctl is up-to-date (version: v1.2.3)."},
		{name: "newer installed", installed: "v2.0.0", latest: "v1.2.3", stdoutHas: "Installed version v2.0.0 is newer than GitHub Release v1.2.3; skipping downgrade."},
		{name: "older installed", installed: "v1.0.0", latest: "v1.2.3", proceed: true, stdoutHas: "Installed version: v1.0.0. A newer version (v1.2.3) is available."},
		{name: "non semver", installed: "master", latest: "v1.2.3", proceed: true, stderrHas: "Installed version master is not valid SemVer; reinstalling v1.2.3."},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			u, out, errOut := newUpdateHarness(t)
			target := filepath.Join(t.TempDir(), "ncmctl")
			writeVersionScript(t, target, tt.installed)

			proceed, err := u.shouldInstall(t.Context(), &updateState{target: target, latest: tt.latest})
			require.NoError(t, err)

			require.Equal(t, tt.proceed, proceed)

			if tt.stdoutHas != "" {
				assert.Contains(t, out.String(), tt.stdoutHas)
			}

			if tt.stderrHas != "" {
				assert.Contains(t, errOut.String(), tt.stderrHas)
			}
		})
	}
}

func TestShouldInstallUnreadableBinary(t *testing.T) {
	t.Parallel()

	u, _, errOut := newUpdateHarness(t)
	target := filepath.Join(t.TempDir(), "missing")

	proceed, err := u.shouldInstall(t.Context(), &updateState{target: target, latest: "v1.2.3"})
	require.NoError(t, err)

	require.True(t, proceed)
	require.Contains(t, errOut.String(), "Unable to read the installed version; reinstalling.")
}

func TestShouldInstallRejectsInvalidRelease(t *testing.T) {
	t.Parallel()

	u, _, errOut := newUpdateHarness(t)
	proceed, err := u.shouldInstall(t.Context(), &updateState{latest: "master"})
	require.ErrorContains(t, err, "invalid GitHub release version")
	require.False(t, proceed)
	require.Empty(t, errOut.String())
}

func TestUpdateUpgrade(t *testing.T) {
	t.Parallel()

	s := newUpdateScenario(t, "v1.0.0")

	require.NoError(t, s.run(t))
	require.Equal(t, "v1.2.3", mustVersion(t, s.target))
	require.Contains(t, s.out.String(), "ncmctl installed successfully at "+s.resolvedTarget(t)+" (version: v1.2.3).")
	require.Contains(t, s.out.String(), "Restart ncmctl to use the new version.")

	head, checksum, archive := s.f.counts()
	require.Equal(t, 1, head)
	require.Equal(t, 1, checksum)
	require.Equal(t, 1, archive)

	_, err := os.Stat(filepath.Join(filepath.Dir(s.target), installLockName))
	require.True(t, os.IsNotExist(err))
}

func TestUpdateReportsReleaseLockFailureAfterReplacement(t *testing.T) {
	t.Parallel()

	s := newUpdateScenario(t, "v1.0.0")
	target := s.resolvedTarget(t)
	lock := filepath.Join(filepath.Dir(target), installLockName)
	s.u.probeVersion = func(_ context.Context, name string) (string, error) {
		if name != target {
			return "v1.2.3", nil
		}

		if _, err := os.Stat(lock); err == nil {
			// 模拟锁目录出现其他文件，替换成功但解锁失败。
			require.NoError(t, os.WriteFile(filepath.Join(lock, "marker"), nil, 0o600))
		}
		return "v1.0.0", nil
	}

	err := s.run(t)
	require.ErrorContains(t, err, "was installed at")
	require.ErrorContains(t, err, "cleanup failed")
	require.ErrorContains(t, err, "release installation lock")
	require.NotContains(t, s.out.String(), "installed successfully")
	require.NotContains(t, s.out.String(), "Restart ncmctl")
	require.FileExists(t, filepath.Join(lock, "marker"))

	content, err := os.ReadFile(target)
	require.NoError(t, err)
	require.Equal(t, versionScript("v1.2.3"), string(content))
}

func TestUpdateInstalledVersionTimeout(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name     string
		locked   bool
		probeErr error
	}{
		{"before download", false, context.DeadlineExceeded},
		{"locked recheck", true, context.DeadlineExceeded},
		{"open output pipe", true, exec.ErrWaitDelay},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := newUpdateScenario(t, "v1.0.0")
			target := s.resolvedTarget(t)
			lock := filepath.Join(filepath.Dir(target), installLockName)
			s.u.probeVersion = func(_ context.Context, name string) (string, error) {
				if name != target {
					return "v1.2.3", nil
				}

				if _, err := os.Stat(lock); tt.locked && os.IsNotExist(err) {
					return "v1.0.0", nil
				}
				return "", tt.probeErr
			}

			st := &updateState{routes: []string{s.f.server.URL + "/"}, target: target}
			err := s.u.run(t.Context(), st)
			require.ErrorIs(t, err, tt.probeErr)
			require.NotContains(t, s.out.String(), "installed successfully")
			require.NoDirExists(t, lock)

			_, _, archives := s.f.counts()
			if tt.locked {
				require.Equal(t, 1, archives)
				require.NotEmpty(t, st.staged)
				require.NoFileExists(t, st.staged)
				require.NoDirExists(t, st.tempDir)
			} else {
				require.Zero(t, archives)
				require.Empty(t, st.tempDir)
			}

			content, err := os.ReadFile(target)
			require.NoError(t, err)
			require.Equal(t, versionScript("v1.0.0"), string(content))
		})
	}
}

func TestUpdateUpToDate(t *testing.T) {
	t.Parallel()

	s := newUpdateScenario(t, "v1.2.3")

	st := &updateState{routes: []string{s.f.server.URL + "/"}, target: s.target}
	require.NoError(t, s.u.run(t.Context(), st))
	require.Empty(t, st.tempDir)
	require.Contains(t, s.out.String(), "ncmctl is up-to-date (version: v1.2.3).")

	head, checksum, archive := s.f.counts()
	require.Equal(t, 1, head)
	require.Zero(t, checksum)
	require.Zero(t, archive)
}

func TestUpdateDowngradeSkipped(t *testing.T) {
	t.Parallel()

	s := newUpdateScenario(t, "v2.0.0")

	require.NoError(t, s.run(t))
	require.Contains(t, s.out.String(), "Installed version v2.0.0 is newer than GitHub Release v1.2.3; skipping downgrade.")
	require.Equal(t, "v2.0.0", mustVersion(t, s.target))

	_, checksum, archive := s.f.counts()
	require.Zero(t, checksum)
	require.Zero(t, archive)
}

func TestUpdateNonSemverLocal(t *testing.T) {
	t.Parallel()

	s := newUpdateScenario(t, "master")

	require.NoError(t, s.run(t))
	require.Contains(t, s.errOut.String(), "Installed version master is not valid SemVer; reinstalling v1.2.3.")
	require.Equal(t, "v1.2.3", mustVersion(t, s.target))
}

func TestUpdateProxyFallback(t *testing.T) {
	t.Parallel()

	asset, err := assetName(runtime.GOOS, runtime.GOARCH, buildGOARM())
	require.NoError(t, err)
	archive, checksum := makeReleaseArchive(t, "v1.2.3", binaryNameForHost())
	first := newFakeRelease(t, asset, archive, checksum)
	first.failHead = true
	second := newFakeRelease(t, asset, archive, checksum)

	u, out, errOut := newUpdateHarness(t)
	u.httpClient = first.server.Client()
	target := filepath.Join(t.TempDir(), "ncmctl")
	writeVersionScript(t, target, "v1.0.0")

	routes := []string{first.server.URL + "/", second.server.URL + "/"}

	err = u.run(context.Background(), &updateState{routes: routes, target: target})
	require.NoError(t, err)
	require.Equal(t, "v1.2.3", mustVersion(t, target))
	require.Contains(t, errOut.String(), "Failed to resolve the latest release tag via "+routeName(routes[0])+".")

	resolved, err := filepath.EvalSymlinks(target)
	require.NoError(t, err)
	require.Contains(t, out.String(), "ncmctl installed successfully at "+resolved+" (version: v1.2.3).")

	head, checksumReqs, archiveReqs := first.counts()
	require.Equal(t, 1, head)
	require.Equal(t, 1, checksumReqs)
	require.Equal(t, 1, archiveReqs)
	head, checksumReqs, archiveReqs = second.counts()
	require.Equal(t, 1, head)
	require.Zero(t, checksumReqs)
	require.Zero(t, archiveReqs)
}

func TestUpdateChecksumMismatchFallback(t *testing.T) {
	t.Parallel()

	asset, err := assetName(runtime.GOOS, runtime.GOARCH, buildGOARM())
	require.NoError(t, err)
	archive, checksum := makeReleaseArchive(t, "v1.2.3", binaryNameForHost())
	first := newFakeRelease(t, asset, archive, checksum)
	first.checksums = strings.Repeat("0", 64) + "  " + asset + "\n"
	second := newFakeRelease(t, asset, archive, checksum)

	u, _, errOut := newUpdateHarness(t)
	u.httpClient = first.server.Client()
	target := filepath.Join(t.TempDir(), "ncmctl")
	writeVersionScript(t, target, "v1.0.0")

	routes := []string{first.server.URL + "/", second.server.URL + "/"}

	err = u.run(context.Background(), &updateState{routes: routes, target: target})
	require.NoError(t, err)
	require.Equal(t, "v1.2.3", mustVersion(t, target))
	require.Contains(t, errOut.String(), "SHA-256 verification failed via "+routeName(routes[0])+".")

	_, _, archiveReqs := first.counts()
	require.Equal(t, 1, archiveReqs)
}

func TestUpdateChecksumMismatchAllFail(t *testing.T) {
	t.Parallel()

	s := newUpdateScenario(t, "v1.0.0")
	s.f.checksums = strings.Repeat("0", 64) + "  " + s.f.asset + "\n"

	err := s.run(t)
	require.Error(t, err)
	require.Contains(t, err.Error(), "Unable to download a valid "+s.f.asset+" from any configured route")
	require.Contains(t, s.errOut.String(), "SHA-256 verification failed via "+routeName(s.f.server.URL+"/")+".")
	require.Equal(t, "v1.0.0", mustVersion(t, s.target))

	leftovers, globErr := filepath.Glob(filepath.Join(filepath.Dir(s.target), ".ncmctl.update-*"))
	require.NoError(t, globErr)
	require.Empty(t, leftovers)

	_, statErr := os.Stat(filepath.Join(filepath.Dir(s.target), installLockName))
	require.True(t, os.IsNotExist(statErr))
}

func TestUpdateBinaryVersionMismatchFallback(t *testing.T) {
	t.Parallel()

	asset, err := assetName(runtime.GOOS, runtime.GOARCH, buildGOARM())
	require.NoError(t, err)
	staleArchive, staleChecksum := makeReleaseArchive(t, "v0.0.0", binaryNameForHost())
	archive, checksum := makeReleaseArchive(t, "v1.2.3", binaryNameForHost())
	first := newFakeRelease(t, asset, staleArchive, staleChecksum)
	second := newFakeRelease(t, asset, archive, checksum)

	u, _, errOut := newUpdateHarness(t)
	u.httpClient = first.server.Client()
	target := filepath.Join(t.TempDir(), "ncmctl")
	writeVersionScript(t, target, "v1.0.0")

	routes := []string{first.server.URL + "/", second.server.URL + "/"}

	err = u.run(context.Background(), &updateState{routes: routes, target: target})
	require.NoError(t, err)
	require.Equal(t, "v1.2.3", mustVersion(t, target))
	require.Contains(t, errOut.String(), "Downloaded binary version v0.0.0 does not match release v1.2.3 via "+routeName(routes[0])+".")
}

func TestUpdateRejectedCandidateFallback(t *testing.T) {
	t.Parallel()

	for _, reason := range []string{"missing candidate", "version timeout", "pipe timeout"} {
		t.Run(reason, func(t *testing.T) {
			t.Parallel()

			s := newUpdateScenario(t, "v1.0.0")
			target := s.resolvedTarget(t)
			route := s.f.server.URL + "/"

			var rejected string

			s.u.probeVersion = func(_ context.Context, name string) (string, error) {
				if name == target {
					return "v1.0.0", nil
				}

				if rejected != "" {
					require.NoFileExists(t, rejected)
					return "v1.2.3", nil
				}

				rejected = name

				switch reason {
				case "version timeout":
					return "", context.DeadlineExceeded
				case "pipe timeout":
					return "", exec.ErrWaitDelay
				default:
					require.NoError(t, os.Remove(name))
					return "v0.0.0", nil
				}
			}

			err := s.u.run(t.Context(), &updateState{routes: []string{route, route}, target: target})
			require.NoError(t, err)
			require.NotEmpty(t, rejected)
			require.Contains(t, s.out.String(), "installed successfully")

			_, checksums, archives := s.f.counts()
			require.Equal(t, 2, checksums)
			require.Equal(t, 2, archives)
		})
	}
}

func TestChecksumFromManifest(t *testing.T) {
	t.Parallel()

	const asset = "ncmctl_test.zip"

	digest := strings.Repeat("ab", 32)

	for _, tt := range []struct {
		name     string
		manifest string
		want     string
	}{
		{"long line before matching CRLF entry", strings.Repeat("x", 70<<10) + "\r\n\r\n" + digest + "  " + asset + "\r\n", digest},
		{"uppercase normalized", strings.ToUpper(digest) + "  " + asset + "\n", digest},
		{"short hash", digest[:63] + "  " + asset, ""},
		{"non hex hash", strings.Repeat("g", 64) + "  " + asset, ""},
		{"missing entry", digest + "  other_" + asset, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			filename := filepath.Join(t.TempDir(), "checksums.txt")
			require.NoError(t, os.WriteFile(filename, []byte(tt.manifest), 0o600))

			got, err := checksumFromManifest(filename, asset)
			if tt.want == "" {
				require.ErrorContains(t, err, "no matching SHA-256 checksum")
			} else {
				require.NoError(t, err)
			}

			require.Equal(t, tt.want, got)
		})
	}
}

func TestUpdateMissingChecksumSkipsArchive(t *testing.T) {
	t.Parallel()

	s := newUpdateScenario(t, "v1.0.0")
	s.f.checksums = s.f.checksum + "  other_" + s.f.asset + "\n"
	require.ErrorContains(t, s.run(t), "Unable to download a valid")

	_, checksums, archives := s.f.counts()
	require.Equal(t, 1, checksums)
	require.Zero(t, archives)
	require.Equal(t, "v1.0.0", mustVersion(t, s.target))
}

func TestUpdateLockContention(t *testing.T) {
	t.Parallel()

	s := newUpdateScenario(t, "v1.0.0")
	lockDir := filepath.Join(filepath.Dir(s.resolvedTarget(t)), installLockName)
	require.NoError(t, os.Mkdir(lockDir, 0o750))

	err := s.run(t)
	require.Error(t, err)
	require.Contains(t, err.Error(), "Unable to acquire installation lock "+lockDir)
	require.DirExists(t, lockDir)
	require.Equal(t, "v1.0.0", mustVersion(t, s.target))
}

func TestUpdateReadOnlyTargetDir(t *testing.T) {
	t.Parallel()

	s := newUpdateScenario(t, "v1.0.0")
	targetDir := filepath.Dir(s.resolvedTarget(t))
	require.NoError(t, os.Chmod(targetDir, 0o500)) //nolint:gosec // The test deliberately weakens directory permissions.
	t.Cleanup(func() {
		_ = os.Chmod(targetDir, 0o700) //nolint:gosec // The test deliberately weakens directory permissions.
	})

	if err := os.WriteFile(filepath.Join(targetDir, "probe"), []byte("x"), 0o600); err == nil {
		t.Skip("running as root; directory remains writable")
	}

	err := s.run(t)
	require.ErrorIs(t, err, errCreateStaging)
	require.ErrorContains(t, err, "unable to stage "+binaryNameForHost()+" in "+targetDir)
	require.ErrorContains(t, err, "Manual upgrade: "+releasesURL)
	require.Equal(t, "v1.0.0", mustVersion(t, s.target))
}

func TestUpdateStagingErrorStopsFallback(t *testing.T) {
	t.Parallel()

	s := newUpdateScenario(t, "v1.0.0")
	route := s.f.server.URL + "/"
	st := &updateState{
		routes:    []string{route, route},
		latest:    "v1.2.3",
		asset:     s.f.asset,
		binary:    binaryNameForHost(),
		tempDir:   t.TempDir(),
		targetDir: filepath.Join(t.TempDir(), "missing"),
	}

	_, err := s.u.downloadAndVerify(t.Context(), s.u.httpClient, st)
	require.ErrorIs(t, err, errCreateStaging)
	require.ErrorIs(t, err, fs.ErrNotExist)
	require.ErrorContains(t, err, "Manual upgrade: "+releasesURL)

	_, checksum, archive := s.f.counts()
	require.Equal(t, 1, checksum)
	require.Equal(t, 1, archive)
}

func TestUpdateTempFileFailureStopsFallback(t *testing.T) {
	t.Parallel()

	for _, file := range []string{"checksums", "archive"} {
		t.Run(file, func(t *testing.T) {
			t.Parallel()

			s := newUpdateScenario(t, "v1.0.0")
			route := s.f.server.URL + "/"
			st := &updateState{
				routes:  []string{route, route},
				latest:  "v1.2.3",
				asset:   s.f.asset,
				tempDir: t.TempDir(),
			}

			name := "ncmctl_1.2.3_checksums.txt"
			wantArchive := 0

			if file == "archive" {
				name = st.asset
				wantArchive = 1
			}

			// A directory at the output path makes Create fail even when tests run as root.
			dest := filepath.Join(st.tempDir, name+".part")
			require.NoError(t, os.Mkdir(dest, 0o700))

			_, err := s.u.downloadAndVerify(t.Context(), s.u.httpClient, st)
			require.ErrorContains(t, err, dest)

			_, checksum, archive := s.f.counts()
			require.Equal(t, 1, checksum)
			require.Equal(t, wantArchive, archive)
		})
	}
}

type removedArchiveBody struct {
	io.ReadCloser

	filename string
}

func (r removedArchiveBody) Close() error {
	return errors.Join(r.ReadCloser.Close(), os.Remove(r.filename))
}

func TestUpdateArchiveReadFailureStopsFallback(t *testing.T) {
	t.Parallel()

	s := newUpdateScenario(t, "v1.0.0")
	route := s.f.server.URL + "/"
	st := &updateState{routes: []string{route, route}, target: s.target}
	transport := s.u.httpClient.Transport
	s.u.httpClient = &http.Client{Transport: mediaRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
		resp, err := transport.RoundTrip(req)
		if err == nil && strings.HasSuffix(req.URL.Path, st.asset) {
			// 下载写入并关闭后移走归档，保证错误发生在本地解包读取阶段。
			resp.Body = removedArchiveBody{ReadCloser: resp.Body, filename: filepath.Join(st.tempDir, st.asset+".part")}
		}
		return resp, err
	})}

	err := s.u.run(t.Context(), st)
	require.ErrorIs(t, err, fs.ErrNotExist)
	require.ErrorContains(t, err, "local release file")
	require.NoDirExists(t, st.tempDir)

	_, checksums, archives := s.f.counts()
	require.Equal(t, 1, checksums)
	require.Equal(t, 1, archives)
}

func TestUpdateConcurrentInstall(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct {
		name   string
		cancel bool
		want   string
	}{
		{name: "install", want: "new"},
		{name: "cancel before replacement", cancel: true, want: "old"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			first, _, _ := newUpdateHarness(t)
			second, _, _ := newUpdateHarness(t)
			dir := t.TempDir()
			st := updateState{target: filepath.Join(dir, "ncmctl"), targetDir: dir, latest: "v1.2.3", staged: filepath.Join(dir, "first")}
			other := st
			other.staged = filepath.Join(dir, "second")

			require.NoError(t, os.WriteFile(st.target, []byte("old"), 0o600))
			require.NoError(t, os.WriteFile(st.staged, []byte("new"), 0o600))
			require.NoError(t, os.WriteFile(other.staged, []byte("other"), 0o600))

			// 在持锁复查版本时暂停，不依赖外部解释器、日志内容或调度时序。
			locked := make(chan struct{})
			resume := make(chan struct{})
			first.probeVersion = func(ctx context.Context, _ string) (string, error) {
				close(locked)

				select {
				case <-ctx.Done():
					return "", ctx.Err()
				case <-resume:
					return "1.0.0", nil
				}
			}

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			done := make(chan error, 1)

			go func() {
				_, err := first.install(ctx, &st)
				done <- err
			}()

			select {
			case <-locked:
			case err := <-done:
				t.Fatalf("first installer stopped before version check: %v", err)
			}

			replaced, err := second.install(t.Context(), &other)
			require.ErrorContains(t, err, "Unable to acquire installation lock")
			require.False(t, replaced)
			require.DirExists(t, filepath.Join(dir, installLockName))
			require.FileExists(t, other.staged)

			if tt.cancel {
				cancel()
				require.ErrorIs(t, <-done, context.Canceled)
			} else {
				close(resume)
				require.NoError(t, <-done)
			}

			content, err := os.ReadFile(st.target)
			require.NoError(t, err)
			require.Equal(t, tt.want, string(content))
			require.NoDirExists(t, filepath.Join(dir, installLockName))
		})
	}
}

func TestUpdateConcurrentUpgradeRefused(t *testing.T) {
	t.Parallel()

	s := newUpdateScenario(t, "v1.0.0")
	st := &updateState{
		routes:    []string{s.f.server.URL + "/"},
		target:    s.target,
		targetDir: filepath.Dir(s.target),
		binary:    binaryNameForHost(),
		tempDir:   t.TempDir(),
		latest:    "v1.2.3",
	}
	asset, err := assetName(runtime.GOOS, runtime.GOARCH, buildGOARM())
	require.NoError(t, err)

	st.asset = asset

	staged, err := s.u.downloadAndVerify(context.Background(), s.u.httpClient, st)
	require.NoError(t, err)

	st.staged = staged

	writeVersionScript(t, s.target, "v2.0.0")
	replaced, err := s.u.install(t.Context(), st)
	require.NoError(t, err)
	require.False(t, replaced)
	require.Equal(t, "v2.0.0", mustVersion(t, s.target))

	_, statErr := os.Stat(staged)
	require.NoError(t, statErr)
	require.Contains(t, s.out.String(), "Installed version v2.0.0 is newer than GitHub Release v1.2.3; skipping downgrade.")
}

func TestUpdateCancellation(t *testing.T) {
	t.Parallel()

	s := newUpdateScenario(t, "v1.0.0")
	st := &updateState{routes: []string{s.f.server.URL + "/"}, target: s.target}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := s.u.run(ctx, st)
	require.ErrorIs(t, err, context.Canceled)
	require.Empty(t, st.tempDir)
	require.Empty(t, s.errOut.String())
	head, checksum, archive := s.f.counts()
	require.Zero(t, head+checksum+archive)

	leftovers, globErr := filepath.Glob(filepath.Join(filepath.Dir(s.target), ".ncmctl.update-*"))
	require.NoError(t, globErr)
	require.Empty(t, leftovers)

	_, statErr := os.Stat(filepath.Join(filepath.Dir(s.target), installLockName))
	require.True(t, os.IsNotExist(statErr))
}

func TestUpdateCancellationStopsFallback(t *testing.T) {
	t.Parallel()

	for _, stage := range []string{"latest", "checksums", "archive"} {
		t.Run(stage, func(t *testing.T) {
			t.Parallel()

			s := newUpdateScenario(t, "v1.0.0")

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			route := s.f.server.URL + "/"
			st := &updateState{routes: []string{route, route}, target: s.target}
			transport := s.u.httpClient.Transport
			s.u.httpClient = &http.Client{Transport: mediaRoundTripperFunc(func(req *http.Request) (*http.Response, error) {
				if stage == "latest" && req.URL.Path == testLatestPath ||
					stage == "checksums" && strings.HasSuffix(req.URL.Path, "_checksums.txt") ||
					stage == "archive" && strings.HasSuffix(req.URL.Path, st.asset) {
					cancel()
					return nil, ctx.Err()
				}
				return transport.RoundTrip(req)
			})}

			err := s.u.run(ctx, st)
			require.ErrorIs(t, err, context.Canceled)
			require.Empty(t, s.errOut.String())
			require.Equal(t, 1, strings.Count(s.out.String(), "Trying "))
			require.Equal(t, "v1.0.0", mustVersion(t, s.target))

			if stage == "latest" {
				require.Empty(t, st.tempDir)
			} else {
				require.Equal(t, 1, strings.Count(s.out.String(), "Downloading release checksums"))
				require.NotEmpty(t, st.tempDir)
				require.NoDirExists(t, st.tempDir)
			}
		})
	}
}

func TestUpdateSymlinkExecutable(t *testing.T) {
	t.Parallel()

	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks requires privileges on Windows")
	}

	s := newUpdateScenario(t, "v1.0.0")
	link := filepath.Join(t.TempDir(), "ncmctl")
	require.NoError(t, os.Symlink(s.target, link))

	err := s.u.run(context.Background(), &updateState{routes: []string{s.f.server.URL + "/"}, target: link})
	require.NoError(t, err)
	require.Equal(t, "v1.2.3", mustVersion(t, s.target))
	require.Equal(t, "v1.2.3", mustVersion(t, link))
	readlink, readErr := os.Readlink(link)
	require.NoError(t, readErr)
	require.Equal(t, s.target, readlink)
}

func TestUpdateDirectOnly(t *testing.T) {
	t.Parallel()

	u, _, _ := newUpdateHarness(t)
	require.NoError(t, u.cmd.Flags().Set("proxy", ""))

	rt := &recordingRoundTripper{}
	u.httpClient = &http.Client{Transport: rt}

	err := u.run(context.Background(), &updateState{})
	require.Error(t, err)
	require.Contains(t, err.Error(), "Unable to resolve the latest GitHub release from any configured route")

	rt.mu.Lock()
	urls := append([]string(nil), rt.urls...)
	rt.mu.Unlock()
	require.Equal(t, []string{releaseLatestURL}, urls)
}

func TestUpdateInvalidProxy(t *testing.T) {
	t.Parallel()

	for _, tt := range []struct{ proxy, reason string }{
		{"http://user:secret@host", "scheme must be https"},
		{"https://proxy.example/path?access=secret", "query and fragment are not allowed"},
		{"https://proxy.example/path#secret", "query and fragment are not allowed"},
		{"https://proxy.example:/secret", "invalid port"},
	} {
		u, out, errOut := newUpdateHarness(t)
		rt := &recordingRoundTripper{}
		u.httpClient = &http.Client{Transport: rt}
		u.cmd.SetArgs([]string{"--proxy", tt.proxy})

		err := u.cmd.ExecuteContext(t.Context())
		require.ErrorContains(t, err, "invalid HTTPS proxy at position 1: "+tt.reason)
		require.NotContains(t, err.Error()+out.String()+errOut.String(), "secret")
		require.Empty(t, rt.urls)
	}
}

type updateScenario struct {
	u      *Update
	out    *bytes.Buffer
	errOut *bytes.Buffer
	f      *fakeRelease
	target string
}

func newUpdateScenario(t *testing.T, installedVersion string) *updateScenario {
	t.Helper()

	u, out, errOut := newUpdateHarness(t)
	asset, err := assetName(runtime.GOOS, runtime.GOARCH, buildGOARM())
	require.NoError(t, err)
	archive, checksum := makeReleaseArchive(t, "v1.2.3", binaryNameForHost())
	f := newFakeRelease(t, asset, archive, checksum)
	u.httpClient = f.server.Client()
	target := filepath.Join(t.TempDir(), "ncmctl")
	writeVersionScript(t, target, installedVersion)

	return &updateScenario{u: u, out: out, errOut: errOut, f: f, target: target}
}

func (s *updateScenario) run(t *testing.T) error {
	t.Helper()

	return s.u.run(context.Background(), &updateState{routes: []string{s.f.server.URL + "/"}, target: s.target})
}

// resolvedTarget mirrors the EvalSymlinks run() applies to the target, which
// resolves /var to /private/var on macOS.
func (s *updateScenario) resolvedTarget(t *testing.T) string {
	t.Helper()

	resolved, err := filepath.EvalSymlinks(s.target)
	require.NoError(t, err)
	return resolved
}

func newUpdateHarness(t *testing.T) (*Update, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()

	u := NewUpdate(&Root{})

	var out, errOut bytes.Buffer
	u.cmd.SetOut(&out)
	u.cmd.SetErr(&errOut)
	t.Cleanup(func() {
		if t.Failed() {
			if s := strings.TrimSpace(out.String()); s != "" {
				t.Logf("update stdout:\n%s", s)
			}

			if s := strings.TrimSpace(errOut.String()); s != "" {
				t.Logf("update stderr:\n%s", s)
			}
		}
	})
	return u, &out, &errOut
}

func binaryNameForHost() string {
	if runtime.GOOS == "windows" {
		return "ncmctl.exe"
	}
	return "ncmctl"
}

func mustVersion(t *testing.T, path string) string {
	t.Helper()

	version, err := binaryVersion(t.Context(), path)
	require.NoError(t, err)
	return version
}

func versionScript(version string) string {
	return "#!/bin/sh\n" +
		"echo \"ncmctl\"\n" +
		"echo \" Version: \t" + version + "\"\n" +
		"echo \" Go version: \tgo1.25.0\"\n" +
		"echo \" Git commit: \ttest\"\n" +
		"echo \" OS/Arch: \ttest\"\n" +
		"echo \" Build time: \ttest\"\n"
}

func writeVersionScript(t *testing.T, path, version string) {
	t.Helper()

	writeRawScript(t, path, versionScript(version))
}

func writeRawScript(t *testing.T, path, body string) {
	t.Helper()

	require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
	require.NoError(t, os.Chmod(path, 0o755)) // #nosec G302 -- test fixture needs the executable bit
}

type archiveEntry struct {
	name    string
	content []byte
	mode    int64
	symlink string
}

func makeTarGz(t *testing.T, entries []archiveEntry) []byte {
	t.Helper()

	var buf bytes.Buffer

	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)

	for _, e := range entries {
		if e.symlink != "" {
			hdr := &tar.Header{Name: e.name, Typeflag: tar.TypeSymlink, Linkname: e.symlink}
			require.NoError(t, tw.WriteHeader(hdr))
			continue
		}

		hdr := &tar.Header{Name: e.name, Mode: e.mode, Size: int64(len(e.content))}
		require.NoError(t, tw.WriteHeader(hdr))
		_, err := tw.Write(e.content)
		require.NoError(t, err)
	}

	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())
	return buf.Bytes()
}

func makeZip(t *testing.T, entries []archiveEntry) []byte {
	t.Helper()

	var buf bytes.Buffer

	zw := zip.NewWriter(&buf)

	for _, e := range entries {
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		hdr.SetMode(fs.FileMode(e.mode))
		w, err := zw.CreateHeader(hdr)
		require.NoError(t, err)
		_, err = w.Write(e.content)
		require.NoError(t, err)
	}

	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func makeReleaseArchive(t *testing.T, version, binaryName string) ([]byte, string) {
	t.Helper()

	entries := []archiveEntry{{name: binaryName, mode: 0o755, content: []byte(versionScript(version))}}

	var archive []byte
	if runtime.GOOS == "windows" {
		archive = makeZip(t, entries)
	} else {
		archive = makeTarGz(t, entries)
	}

	sum := sha256.Sum256(archive)
	return archive, hex.EncodeToString(sum[:])
}

type fakeRelease struct {
	mu           sync.Mutex
	version      string
	asset        string
	archive      []byte
	checksum     string
	checksums    string
	failHead     bool
	headReqs     int
	checksumReqs int
	archiveReqs  int
	server       *httptest.Server
}

func (f *fakeRelease) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	checksumsName := "ncmctl_" + f.version + "_checksums.txt"
	switch r.URL.Path {
	case testLatestPath:
		f.headReqs++
		if f.failHead {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}

		http.Redirect(w, r, f.server.URL+testTagPath+"v"+f.version, http.StatusFound)
	case testTagPath + "v" + f.version:
		http.Error(w, "ok", http.StatusOK)
	case testDownloadPath + "v" + f.version + "/" + checksumsName:
		f.checksumReqs++
		if f.checksums != "" {
			_, _ = w.Write([]byte(f.checksums))
			return
		}

		_, _ = w.Write([]byte(f.checksum + "  " + f.asset + "\n"))
	case testDownloadPath + "v" + f.version + "/" + f.asset:
		f.archiveReqs++
		_, _ = w.Write(f.archive)
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeRelease) counts() (int, int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.headReqs, f.checksumReqs, f.archiveReqs
}

func newFakeRelease(t *testing.T, asset string, archive []byte, checksum string) *fakeRelease {
	t.Helper()

	f := &fakeRelease{version: "1.2.3", asset: asset, archive: archive, checksum: checksum}
	f.server = httptest.NewTLSServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.server.Close)
	return f
}

type recordingRoundTripper struct {
	mu   sync.Mutex
	urls []string
}

func (r *recordingRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	r.mu.Lock()
	r.urls = append(r.urls, req.URL.String())
	r.mu.Unlock()
	return nil, errors.New("blocked by recording round tripper")
}
