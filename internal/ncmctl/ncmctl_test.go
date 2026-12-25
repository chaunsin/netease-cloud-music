// Copyright (c) 2026 chaunsin
// SPDX-License-Identifier: MIT

package ncmctl

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/robfig/cron/v3"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/natefinch/lumberjack.v2"

	client "github.com/chaunsin/netease-cloud-music/api"
	cookiepkg "github.com/chaunsin/netease-cloud-music/pkg/cookie"
	projectlog "github.com/chaunsin/netease-cloud-music/pkg/log"
)

type fakeScheduledCommand struct {
	cmd *cobra.Command
}

func (f fakeScheduledCommand) Command() *cobra.Command {
	return f.cmd
}

func (fakeScheduledCommand) validate() error {
	return nil
}

func TestCommandHelpContract(t *testing.T) {
	t.Parallel()

	tests := []struct {
		path            []string
		use             string
		longContains    string
		exampleContains string
	}{
		{use: "ncmctl", longContains: "side effects", exampleContains: "ncmctl login qrcode"},
		{path: []string{"login"}, use: "login", longContains: "persists cookies", exampleContains: "ncmctl login phone"},
		{path: []string{"login", "phone"}, use: "phone <number>", longContains: "sends an SMS", exampleContains: "--password"},
		{path: []string{"login", "qrcode"}, use: "qrcode", longContains: "qrcode.png", exampleContains: "--dir"},
		{path: []string{"login", "cookie"}, use: "cookie [cookie]", longContains: "MUSIC_U", exampleContains: "--file"},
		{path: []string{"login", "cookiecloud"}, use: "cookiecloud", longContains: "--uuid and --password are required", exampleContains: "-s http"},
		{path: []string{"logout"}, use: "logout", longContains: "xeapi.yaml", exampleContains: "--clear-anonymous-token"},
		{path: []string{"task"}, use: "task", longContains: "fails fast", exampleContains: "--sign --scrobble"},
		{path: []string{"sign"}, use: "sign", longContains: "Login is required", exampleContains: "--automatic"},
		{path: []string{"yunbei"}, use: "yunbei [status]", longContains: "publish public notes", exampleContains: "yunbei status"},
		{path: []string{"partner"}, use: "partner", longContains: "changes account state", exampleContains: "--star"},
		{path: []string{"scrobble"}, use: "scrobble", longContains: "account-restriction risk", exampleContains: "--num"},
		{path: []string{"download"}, use: "download <id-or-url> [id-or-url...]", longContains: "MD5 verification", exampleContains: "--level hires"},
		{path: []string{"cloud"}, use: "cloud <file-or-directory>", longContains: "500 MB", exampleContains: "--minsize"},
		{path: []string{"ncm"}, use: "ncm <input> [input...]", longContains: "Every positional argument", exampleContains: "--output"},
		{path: []string{"crypto"}, use: "crypto", longContains: "XEAPI requests and responses", exampleContains: "crypto encrypt"},
		{path: []string{"crypto", "encrypt"}, use: "encrypt <json-or-file>", longContains: "EAPI also requires --url", exampleContains: "request.json"},
		{path: []string{"crypto", "decrypt"}, use: "decrypt <ciphertext-or-har>", longContains: "X25519 private key", exampleContains: "--kind xeapi"},
		{path: []string{"curl"}, use: "curl [method]", longContains: "not the system curl", exampleContains: "GetUserInfo"},
		{path: []string{"proxy"}, use: "proxy", longContains: "never modifies a trust store", exampleContains: "--ca-cert"},
		{path: []string{"update"}, use: "update", longContains: "SHA-256", exampleContains: "--proxy"},
	}

	for _, tt := range tests {
		name := strings.Join(tt.path, " ")

		if name == "" {
			name = "root"
		}

		t.Run(name, func(t *testing.T) {
			t.Parallel()

			command := commandByPath(t, tt.path)

			assert.Equal(t, tt.use, command.Use)
			assert.NotEmpty(t, command.Short)
			assert.Contains(t, command.Long, tt.longContains)
			assert.Contains(t, command.Example, tt.exampleContains)
		})
	}
}

func TestCommandPositionalArgumentContract(t *testing.T) {
	t.Parallel()

	tests := []struct {
		path    []string
		valid   [][]string
		invalid [][]string
	}{
		{path: []string{"login", "phone"}, valid: [][]string{{"18800008888"}}, invalid: [][]string{{}, {"one", "two"}}},
		{path: []string{"login", "cookie"}, valid: [][]string{{}, {"MUSIC_U=..."}}, invalid: [][]string{{"one", "two"}}},
		{path: []string{"login", "qrcode"}, valid: [][]string{{}}, invalid: [][]string{{"extra"}}},
		{path: []string{"login", "cookiecloud"}, valid: [][]string{{}}, invalid: [][]string{{"extra"}}},
		{path: []string{"logout"}, valid: [][]string{{}}, invalid: [][]string{{"extra"}}},
		{path: []string{"task"}, valid: [][]string{{}}, invalid: [][]string{{"sign"}}},
		{path: []string{"sign"}, valid: [][]string{{}}, invalid: [][]string{{"extra"}}},
		{path: []string{"yunbei"}, valid: [][]string{{}, {"status"}}, invalid: [][]string{{"extra"}, {"status", "extra"}}},
		{path: []string{"partner"}, valid: [][]string{{}}, invalid: [][]string{{"extra"}}},
		{path: []string{"scrobble"}, valid: [][]string{{}}, invalid: [][]string{{"extra"}}},
		{path: []string{"download"}, valid: [][]string{{"1"}, {"1", "2"}}, invalid: [][]string{{}}},
		{path: []string{"cloud"}, valid: [][]string{{"music.mp3"}}, invalid: [][]string{{}, {"one", "two"}}},
		{path: []string{"ncm"}, valid: [][]string{{"one.ncm"}, {"one.ncm", "two.ncm"}}, invalid: [][]string{{}}},
		{path: []string{"crypto", "encrypt"}, valid: [][]string{{`{"key":"value"}`}}, invalid: [][]string{{}, {"one", "two"}}},
		{path: []string{"crypto", "decrypt"}, valid: [][]string{{"ciphertext"}}, invalid: [][]string{{}, {"one", "two"}}},
		{path: []string{"curl"}, valid: [][]string{{}, {"GetUserInfo"}}, invalid: [][]string{{"one", "two"}}},
		{path: []string{"proxy"}, valid: [][]string{{}}, invalid: [][]string{{"extra"}}},
		{path: []string{"update"}, valid: [][]string{{}}, invalid: [][]string{{"extra"}}},
	}

	for _, tt := range tests {
		t.Run(strings.Join(tt.path, " "), func(t *testing.T) {
			t.Parallel()
			command := commandByPath(t, tt.path)

			for _, args := range tt.valid {
				require.NoError(t, command.Args(command, args), "valid args: %q", args)
			}

			for _, args := range tt.invalid {
				assert.Error(t, command.Args(command, args), "invalid args: %q", args)
			}
		})
	}
}

func TestCommandFlagDescriptionsExplainConstraints(t *testing.T) {
	t.Parallel()

	tests := []struct {
		path     []string
		flag     string
		contains string
	}{
		{flag: "debug", contains: "sensitive data"},
		{flag: "home", contains: "substituted for ${HOME}"},
		{flag: "config", contains: "not auto-discovered"},
		{path: []string{"login", "phone"}, flag: "password", contains: "process lists"},
		{path: []string{"login", "cookie"}, flag: "format", contains: "auto-detect"},
		{path: []string{"login", "cookiecloud"}, flag: "password", contains: "required"},
		{path: []string{"logout"}, flag: "clear-anonymous-token", contains: "preserved by default"},
		{path: []string{"task"}, flag: "runAll", contains: "daily song challenge"},
		{path: []string{"task"}, flag: "sign.automatic", contains: "account risk"},
		{path: []string{"task"}, flag: "yunbei.task", contains: "default: all"},
		{path: []string{"yunbei"}, flag: "task", contains: "default: all"},
		{path: []string{"yunbei"}, flag: "task", contains: "sign"},
		{path: []string{"partner"}, flag: "num", contains: "0 to 15"},
		{path: []string{"scrobble"}, flag: "num", contains: "1-300"},
		{path: []string{"download"}, flag: "parallel", contains: "1-20"},
		{path: []string{"download"}, flag: "tag", contains: "not implemented"},
		{path: []string{"cloud"}, flag: "parallel", contains: "1-10"},
		{path: []string{"ncm"}, flag: "tag", contains: "written by default"},
		{path: []string{"crypto"}, flag: "kind", contains: "support differs by subcommand"},
		{path: []string{"crypto", "encrypt"}, flag: "url", contains: "required"},
		{path: []string{"crypto", "decrypt"}, flag: "encode", contains: "string, hex, or base64"},
		{path: []string{"crypto", "decrypt"}, flag: "target", contains: "both is HAR-only"},
		{path: []string{"crypto", "decrypt"}, flag: "dynamic-key", contains: "sensitive"},
		{path: []string{"crypto", "decrypt"}, flag: "dynamic-key-encode", contains: "string, hex, or base64"},
		{path: []string{"curl"}, flag: "method", contains: "not an HTTP verb"},
		{path: []string{"proxy"}, flag: "max-body", contains: "forwarding is unaffected"},
		{path: []string{"update"}, flag: "proxy", contains: "space-separated"},
	}

	for _, tt := range tests {
		name := strings.Join(tt.path, " ")

		if name == "" {
			name = "root"
		}

		t.Run(name+" --"+tt.flag, func(t *testing.T) {
			t.Parallel()

			command := commandByPath(t, tt.path)
			flag := command.Flag(tt.flag)
			require.NotNil(t, flag)
			assert.Contains(t, flag.Usage, tt.contains)
		})
	}
}

func TestRootPreRunSetsNetworkRuntimeHome(t *testing.T) {
	root := New()
	previousLogger := projectlog.GetDefault()

	t.Cleanup(func() {
		require.NoError(t, root.l.Close())

		projectlog.SetDefault(previousLogger)
	})

	home := t.TempDir()
	root.Opts.Home = home
	root.Opts.Config = filepath.Join("..", "..", "config", "config.yaml")

	require.NoError(t, root.cmd.PersistentPreRunE(root.cmd, nil))
	assert.Equal(t, home, root.Cfg.Network.HomeDir)
	assert.Equal(t, filepath.Join(home, ".ncmctl", "cookie.json"), root.Cfg.Network.Cookie.Filepath)
}

func TestPartnerPropagatesCommandErrors(t *testing.T) {
	t.Parallel()

	command := NewPartner(&Root{}, nil).Command()
	assert.Nil(t, command.Run)
	require.NotNil(t, command.RunE)
}

func TestScheduledCommandClearsProcessArgumentsAndUsesInjectedLogger(t *testing.T) {
	logFile := filepath.Join(t.TempDir(), "test.log")
	logger := projectlog.New(&projectlog.Config{
		Level:  "info",
		Rotate: lumberjack.Logger{Filename: logFile},
	})

	t.Cleanup(func() {
		_ = logger.Close()
	})

	executed := false
	command := &cobra.Command{
		Use:  "scheduled",
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			executed = true
			return nil
		},
	}
	command.SetArgs([]string{"sensitive-placeholder"})

	job := cron.New()
	task := &Task{cmd: &cobra.Command{}, l: logger}

	err := task.registerScheduledCommand(
		context.Background(),
		job,
		"scheduled",
		"0 0 * * *",
		"schedule error",
		fakeScheduledCommand{cmd: command},
	)
	require.NoError(t, err)

	entries := job.Entries()
	require.Len(t, entries, 1)
	entries[0].Job.Run()

	assert.True(t, executed)

	output, err := os.ReadFile(logFile)
	require.NoError(t, err)
	assert.Contains(t, string(output), "[scheduled] task register")
	assert.Contains(t, string(output), "[scheduled] task start")
	assert.Contains(t, string(output), "[scheduled] execute success")
}

func TestCloudRejectsZeroParallelism(t *testing.T) {
	t.Parallel()

	command := &Cloud{
		cmd:  &cobra.Command{},
		opts: CloudOpts{Parallel: 0},
	}
	err := command.execute(context.Background(), nil)
	require.EqualError(t, err, "parallel must be between 1 and 10")
}

func TestDownloadTagFlagDocumentsCompatibilityState(t *testing.T) {
	t.Parallel()

	flag := NewDownload(&Root{}, nil).Command().Flag("tag")
	require.NotNil(t, flag)
	assert.Contains(t, flag.Usage, "not implemented")
}

func TestCookieHelpUsesAcceptedNetscapeSpelling(t *testing.T) {
	t.Parallel()

	command := cookie(&Login{}, nil)
	assert.Contains(t, command.Long, "Cookie-based login supports the following three content modes")
	assert.Contains(t, command.Long, "# Netscape HTTP Cookie File")
	assert.Contains(t, command.Long, "https://curl.se/rfc/cookie_spec.html")
	assert.Contains(t, command.Long, `"expirationDate"`)
	assert.Contains(t, command.Long, "not reusable credentials")
	assert.Contains(t, command.Long, "MUSIC_U\t<redacted>")
	assert.Contains(t, command.Long, `"name": "MUSIC_U"`)
	assert.Contains(t, command.Example, "--format netscape")
	assert.NotContains(t, command.Example, "netscaple")
}

func TestValidateCurlKind(t *testing.T) {
	t.Parallel()

	for _, kind := range []string{"api", "eapi", "linux", "weapi"} {
		require.NoError(t, validateCurlKind(kind), kind)
	}

	require.EqualError(t, validateCurlKind("typo"), `unsupported API kind "typo"`)
}

func TestCloseAndRemoveLogoutState(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                string
		clearAnonymousToken bool
		wantAnonymousToken  bool
	}{
		{name: "preserve anonymous token by default", wantAnonymousToken: true},
		{name: "clear anonymous token when requested", clearAnonymousToken: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			home := t.TempDir()
			stateDir := filepath.Join(home, ".ncmctl")
			cookiePath := filepath.Join(stateDir, "cookie.json")
			xeapiPath := filepath.Join(stateDir, "xeapi.yaml")
			anonymousPath := filepath.Join(stateDir, "anonymous_token")
			headerPath := filepath.Join(stateDir, "header.yaml")

			require.NoError(t, os.MkdirAll(stateDir, 0o700))

			cli, err := client.NewClient(&client.Config{
				HomeDir: home,
				Cookie:  cookiepkg.Config{Filepath: cookiePath},
			}, nil)
			require.NoError(t, err)

			musicURL, err := url.Parse("https://music.163.com")
			require.NoError(t, err)
			cli.SetCookies(musicURL, []*http.Cookie{{Name: "MUSIC_U", Value: "token"}})
			cli.GetAnonymous().Set("anonymous-token")
			require.NoError(t, os.WriteFile(xeapiPath, []byte("xeapi-state"), 0o600))
			require.NoError(t, os.WriteFile(headerPath, []byte("header-state"), 0o600))

			require.NoError(t, (&Logout{}).closeAndclear(
				context.Background(),
				cli,
				home,
				tt.clearAnonymousToken,
			))
			assert.NoFileExists(t, cookiePath)
			assert.NoFileExists(t, xeapiPath)
			assert.FileExists(t, headerPath)

			if tt.wantAnonymousToken {
				data, readErr := os.ReadFile(anonymousPath)
				require.NoError(t, readErr)
				assert.Equal(t, "anonymous-token", string(data))
			} else {
				assert.NoFileExists(t, anonymousPath)
			}
		})
	}
}

func TestResolveBuildInfo(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		version    string
		buildTime  string
		commitHash string
		info       *debug.BuildInfo
		wantVer    string
		wantTime   string
		wantCommit string
	}{
		{
			name:       "ldflags take precedence over build info",
			version:    "v0.8.1",
			buildTime:  "2026-12-25 12:00:00+0800",
			commitHash: "112051d",
			info: &debug.BuildInfo{
				Main: debug.Module{Version: "v0.9.0"},
				Settings: []debug.BuildSetting{
					{Key: "vcs.revision", Value: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
					{Key: "vcs.time", Value: "2026-12-25T04:25:21Z"},
					{Key: "vcs.modified", Value: "true"},
				},
			},
			wantVer:    "v0.8.1",
			wantTime:   "2026-12-25 12:00:00+0800",
			wantCommit: "112051d",
		},
		{
			name: "local vcs build populates version short commit and commit time",
			info: &debug.BuildInfo{
				Main: debug.Module{Version: "v0.8.2-0.20261225042521-112051d33293"},
				Settings: []debug.BuildSetting{
					{Key: "vcs.revision", Value: "112051d332936ccda82fe59f5cb4e8d0a8151901"},
					{Key: "vcs.time", Value: "2026-12-25T04:25:21Z"},
					{Key: "vcs.modified", Value: "false"},
				},
			},
			wantVer:    "v0.8.2-0.20261225042521-112051d33293",
			wantTime:   "2026-12-25T04:25:21Z",
			wantCommit: "112051d",
		},
		{
			name: "dirty local vcs build marks commit dirty",
			info: &debug.BuildInfo{
				Main: debug.Module{Version: "v0.8.2-0.20261225042521-112051d33293+dirty"},
				Settings: []debug.BuildSetting{
					{Key: "vcs.revision", Value: "112051d332936ccda82fe59f5cb4e8d0a8151901"},
					{Key: "vcs.time", Value: "2026-12-25T04:25:21Z"},
					{Key: "vcs.modified", Value: "true"},
				},
			},
			wantVer:    "v0.8.2-0.20261225042521-112051d33293+dirty",
			wantTime:   "2026-12-25T04:25:21Z",
			wantCommit: "112051d-dirty",
		},
		{
			name: "remote module install preserves tag version and falls back unknown commit and time",
			info: &debug.BuildInfo{
				Main: debug.Module{Version: "v0.8.1"},
			},
			wantVer:    "v0.8.1",
			wantTime:   unknownBuildValue,
			wantCommit: unknownBuildValue,
		},
		{
			name: "devel module without vcs falls back to dev and unknown",
			info: &debug.BuildInfo{
				Main: debug.Module{Version: "(devel)"},
			},
			wantVer:    defaultBuildVersion,
			wantTime:   unknownBuildValue,
			wantCommit: unknownBuildValue,
		},
		{
			name:       "partial injection keeps injected fields and fills missing ones",
			version:    "  ",
			buildTime:  "2026-12-25 12:00:00+0800",
			commitHash: "",
			info: &debug.BuildInfo{
				Main: debug.Module{Version: "v0.8.1"},
				Settings: []debug.BuildSetting{
					{Key: "vcs.revision", Value: "abc12"},
					{Key: "vcs.time", Value: "2026-12-25T04:25:21Z"},
				},
			},
			wantVer:    "v0.8.1",
			wantTime:   "2026-12-25 12:00:00+0800",
			wantCommit: "abc12",
		},
		{
			name: "vcs modified without revision does not produce bare dirty commit",
			info: &debug.BuildInfo{
				Main: debug.Module{Version: "(devel)"},
				Settings: []debug.BuildSetting{
					{Key: "vcs.modified", Value: "true"},
				},
			},
			wantVer:    defaultBuildVersion,
			wantTime:   unknownBuildValue,
			wantCommit: unknownBuildValue,
		},
		{
			name:       "nil build info uses defaults",
			wantVer:    defaultBuildVersion,
			wantTime:   unknownBuildValue,
			wantCommit: unknownBuildValue,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ver, buildTime, commit := resolveBuildInfo(tt.version, tt.buildTime, tt.commitHash, tt.info)

			assert.Equal(t, tt.wantVer, ver)
			assert.Equal(t, tt.wantTime, buildTime)
			assert.Equal(t, tt.wantCommit, commit)
		})
	}
}

func TestRootVersionOutput(t *testing.T) {
	t.Parallel()

	root := New()
	root.Version("v0.8.1", "2026-12-25 12:00:00+0800", "112051d")

	var out bytes.Buffer
	root.cmd.SetOut(&out)
	root.cmd.SetArgs([]string{"--version"})
	require.NoError(t, root.cmd.Execute())

	got := out.String()
	assert.Contains(t, got, " Version: \tv0.8.1\n")
	assert.Contains(t, got, " Go version: \t"+runtime.Version()+"\n")
	assert.Contains(t, got, " Git commit: \t112051d\n")
	assert.Contains(t, got, " OS/Arch: \t"+runtime.GOOS+"/"+runtime.GOARCH+"\n")
	assert.Contains(t, got, " Build time: \t2026-12-25 12:00:00+0800\n")
}

func commandByPath(t *testing.T, path []string) *cobra.Command {
	t.Helper()

	root := New().cmd

	if len(path) == 0 {
		return root
	}

	command, _, err := root.Find(path)
	require.NoError(t, err)
	require.Equal(t, "ncmctl "+strings.Join(path, " "), command.CommandPath())

	return command
}
