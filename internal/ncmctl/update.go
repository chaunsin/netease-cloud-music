// Copyright (c) 2026 chaunsin
// SPDX-License-Identifier: MIT

package ncmctl

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"cmp"
	"compress/gzip"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/chaunsin/netease-cloud-music/pkg/utils"
)

const (
	githubRepoURL         = "https://github.com/chaunsin/netease-cloud-music"
	releaseLatestURL      = githubRepoURL + "/releases/latest"
	releaseTagPrefix      = githubRepoURL + "/releases/tag/"
	releaseDownloadPrefix = githubRepoURL + "/releases/download/"
	releasesURL           = githubRepoURL + "/releases"
	installLockName       = ".ncmctl.install.lock"

	connectTimeout  = 10 * time.Second
	metadataTimeout = 30 * time.Second
	archiveTimeout  = 300 * time.Second

	checksumsMaxSize = 1 << 20   // 1 MiB
	archiveMaxSize   = 256 << 20 // 256 MiB

	binaryVersionTimeout    = 10 * time.Second
	binaryVersionAttempts   = 11
	binaryVersionRetryDelay = time.Millisecond

	// prereleaseID 与青龙脚本同步，只有含字母或连字符的预发布标识符允许前导零。
	prereleaseID = "(0|[1-9][0-9]*|[0-9]*[A-Za-z-][0-9A-Za-z-]*)"
)

var (
	defaultGithubProxies = []string{"https://ghproxy.net/", "https://ghfast.top/", "https://gh-proxy.com/"}
	semverPattern        = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-` + prereleaseID + `(\.` + prereleaseID + `)*)?(\+[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?$`)

	errNoBinaryEntry = errors.New("archive does not contain the binary entry")
	errCreateStaging = errors.New("cannot prepare the staging file")
	errEntryTooLarge = errors.New("archive entry exceeds the size limit")
)

type UpdateOpts struct {
	Proxy string
}

type Update struct {
	root         *Root
	cmd          *cobra.Command
	opts         UpdateOpts
	httpClient   *http.Client
	probeVersion func(context.Context, string) (string, error)
}

func NewUpdate(root *Root) *Update {
	c := &Update{
		root:         root,
		probeVersion: binaryVersion,
		cmd: &cobra.Command{
			Use:   "update",
			Short: "Update ncmctl to the latest GitHub release",
			Long: "Download the latest ncmctl release from GitHub Releases, verify its SHA-256 checksum, " +
				"and replace the currently running executable in place. " +
				"Release assets are fetched through the built-in proxy chain " +
				"(" + strings.Join(defaultGithubProxies, ", ") + ") with direct GitHub access as the final fallback. " +
				"--proxy overrides the chain, and an empty value forces direct access. " +
				"SHA-256 verification is mandatory. Equal or newer semantic versions are skipped. " +
				"An unrecognized local version permits reinstallation. A timeout reading the installed version stops the update.",
			Example: "  ncmctl update\n" +
				"  ncmctl update --proxy \"https://proxy.example/ https://mirror.example/\"\n" +
				"  ncmctl update --proxy \"\"",
			Args: cobra.NoArgs,
		},
	}
	c.addFlags()
	c.cmd.RunE = func(cmd *cobra.Command, _ []string) error {
		return c.execute(cmd.Context())
	}

	return c
}

func (c *Update) Add(command ...*cobra.Command) {
	c.cmd.AddCommand(command...)
}

func (c *Update) Command() *cobra.Command {
	return c.cmd
}

func (c *Update) addFlags() {
	c.cmd.Flags().StringVar(
		&c.opts.Proxy,
		"proxy",
		"",
		"space-separated HTTPS proxy prefixes without userinfo, query, or fragment. Pass an empty value (--proxy \"\") to force direct GitHub access (default: built-in proxy chain)",
	)
}

// execute 收到 SIGINT 或 SIGTERM 时取消更新，由 run 清理临时文件。
func (c *Update) execute(ctx context.Context) error {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	return c.run(ctx, &updateState{})
}

type updateState struct {
	routes    []string
	latest    string
	asset     string
	binary    string
	tempDir   string
	target    string
	targetDir string
	staged    string
}

// run 编排升级流程：构建路由链、解析当前可执行文件的真实路径、获取最新
// 版本、判断是否需要安装、下载并校验归档，最后在安装锁内替换二进制。
// EvalSymlinks 把 /var 之类的符号链接解析为真实路径，避免替换前后目标
// 路径不一致（如 macOS 上 /var 与 /private/var）。
func (c *Update) run(ctx context.Context, st *updateState) (returnErr error) {
	if st.routes == nil {
		routes, err := buildRoutes(c.opts.Proxy, c.cmd.Flags().Changed("proxy"))
		if err != nil {
			return err
		}

		st.routes = routes
	}

	if st.target == "" {
		target, err := os.Executable()
		if err != nil {
			return fmt.Errorf("resolve executable: %w", err)
		}

		st.target = target
	}

	if resolved, err := filepath.EvalSymlinks(st.target); err == nil {
		st.target = resolved
	}

	st.targetDir = filepath.Dir(st.target)

	st.binary = "ncmctl"
	if runtime.GOOS == "windows" {
		st.binary = "ncmctl.exe"
	}

	asset, err := assetName(runtime.GOOS, runtime.GOARCH, buildGOARM())
	if err != nil {
		return err
	}

	st.asset = asset

	client := c.httpClient
	if client == nil {
		client = newUpdateHTTPClient()
		defer client.CloseIdleConnections()
	}

	st.latest, err = c.resolveLatestVersion(ctx, client, st.routes)
	if err != nil {
		return err
	}

	proceed, err := c.shouldInstall(ctx, st)
	if err != nil || !proceed {
		return err
	}

	st.tempDir, err = os.MkdirTemp("", "ncmctl_update-*")
	if err != nil {
		return fmt.Errorf("create temp dir: %w", err)
	}

	// 替换结果与清理结果分开记录。安装锁和下载目录都清理完毕后再报告成功。
	var replaced bool

	defer func() {
		if !replaced && st.staged != "" {
			returnErr = errors.Join(returnErr, removeStagedBinary(st.staged))
		}

		returnErr = errors.Join(returnErr, os.RemoveAll(st.tempDir))

		if !replaced {
			return
		}

		if returnErr != nil {
			returnErr = fmt.Errorf("ncmctl %s was installed at %s but cleanup failed: %w", st.latest, st.target, returnErr)
			return
		}

		c.cmd.Println("ncmctl installed successfully at " + st.target + " (version: " + st.latest + ").")
		c.cmd.Println("Restart ncmctl to use the new version.")
	}()

	st.staged, err = c.downloadAndVerify(ctx, client, st)
	if err != nil {
		return err
	}

	replaced, err = c.install(ctx, st)
	return err
}

// shouldInstall 在下载前和持锁后分别读取目标版本，允许重装无法识别的本地构建。
// 远端版本无效或用户取消时必须中止，不能当成本地版本不可读。
func (c *Update) shouldInstall(ctx context.Context, st *updateState) (bool, error) {
	latest, err := parseSemver(st.latest)
	if err != nil {
		return false, fmt.Errorf("invalid GitHub release version %q: %w", st.latest, err)
	}

	out, err := c.probeVersion(ctx, st.target)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return false, ctxErr
	}

	// 锁内复查超时无法排除其他安装器已换入更高版本，必须保留当前文件。
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, exec.ErrWaitDelay) {
		return false, fmt.Errorf("timed out reading the installed version: %w", err)
	}

	if err != nil {
		c.cmd.PrintErrln("Unable to read the installed version; reinstalling.")
		return true, ctx.Err()
	}

	installed, err := parseSemver(out)
	if err != nil {
		c.cmd.PrintErrf("Installed version %s is not valid SemVer; reinstalling %s.\n", out, st.latest)
		return true, ctx.Err()
	}

	switch installed.Compare(latest) {
	case 0:
		c.cmd.Printf("ncmctl is up-to-date (version: %s).\n", out)
		return false, ctx.Err()
	case 1:
		c.cmd.Printf("Installed version %s is newer than GitHub Release %s; skipping downgrade.\n", out, st.latest)
		return false, ctx.Err()
	default:
		c.cmd.Printf("Installed version: %s. A newer version (%s) is available.\n", out, st.latest)
		return true, ctx.Err()
	}
}

// resolveLatestVersion 依次尝试每个路由：对 /releases/latest 发 HEAD 请求，
// GitHub 会 302 重定向到 /releases/tag/vX.Y.Z，版本号从最终 URL 提取；
// 单个路由失败仅告警并回退到下一个，全部失败才返回错误。
func (c *Update) resolveLatestVersion(ctx context.Context, client *http.Client, routes []string) (string, error) {
	c.cmd.Println("Fetching the latest release tag from GitHub...")

	for _, prefix := range routes {
		if err := ctx.Err(); err != nil {
			return "", err
		}

		name := routeName(prefix)
		c.cmd.Println("Trying " + name + "...")

		version, err := fetchReleaseTag(ctx, client, prefix)
		if ctxErr := ctx.Err(); ctxErr != nil {
			return "", ctxErr
		}

		if err != nil {
			c.cmd.PrintErrln("Failed to resolve the latest release tag via " + name + ".")
			continue
		}

		c.cmd.Println("Latest version: " + version + ".")
		return version, nil
	}
	return "", errors.New("Unable to resolve the latest GitHub release from any configured route") //nolint:staticcheck // Spec-mandated message for parity with the reference installer script.
}

func fetchReleaseTag(ctx context.Context, client *http.Client, prefix string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, metadataTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodHead, prefix+releaseLatestURL, http.NoBody)
	if err != nil {
		return "", err
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}

	if closeErr := resp.Body.Close(); closeErr != nil {
		return "", fmt.Errorf("close release response: %w", closeErr)
	}

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return "", fmt.Errorf("unexpected status %d", resp.StatusCode)
	}
	return versionFromReleaseURL(resp.Request.URL.String(), prefix)
}

// downloadAndVerify 同一路由获取清单和归档，校验摘要后才解包并执行候选程序。
// 路由错误允许回退，本地目录不可写或用户取消时直接退出。
func (c *Update) downloadAndVerify(ctx context.Context, client *http.Client, st *updateState) (string, error) {
	var (
		tag           = strings.TrimPrefix(st.latest, "v")
		checksumsName = "ncmctl_" + tag + "_checksums.txt"
		downloadURL   = releaseDownloadPrefix + st.latest + "/"
		checksumsPath = filepath.Join(st.tempDir, checksumsName+".part")
		archivePath   = filepath.Join(st.tempDir, st.asset+".part")
	)

	for _, prefix := range st.routes {
		if err := ctx.Err(); err != nil {
			return "", err
		}

		name := routeName(prefix)
		c.cmd.Println("Downloading release checksums via " + name + "...")

		_, err := downloadFile(ctx, client, prefix+downloadURL+checksumsName, checksumsPath, metadataTimeout, checksumsMaxSize)
		if fatal := terminalDownloadError(ctx, checksumsPath, err); fatal != nil {
			return "", fatal
		}

		if err != nil {
			c.cmd.PrintErrln("Failed to download release checksums via " + name + ".")
			continue
		}

		expected, err := checksumFromManifest(checksumsPath, st.asset)
		if fatal := terminalDownloadError(ctx, checksumsPath, err); fatal != nil {
			return "", fatal
		}

		if err != nil {
			c.cmd.PrintErrf("Checksum entry for %s was not found via %s: %v.\n", st.asset, name, err)
			continue
		}

		c.cmd.Println("Downloading " + st.asset + " via " + name + "...")

		actual, err := downloadFile(ctx, client, prefix+downloadURL+st.asset, archivePath, archiveTimeout, archiveMaxSize)
		if fatal := terminalDownloadError(ctx, archivePath, err); fatal != nil {
			return "", fatal
		}

		if err != nil {
			c.cmd.PrintErrln("Download failed via " + name + ".")
			continue
		}

		if actual != expected {
			c.cmd.PrintErrln("SHA-256 verification failed via " + name + ".")
			continue
		}

		staged, err := extractBinaryFromArchive(archivePath, st.targetDir, st.binary, archiveMaxSize)
		if err != nil {
			if errors.Is(err, errCreateStaging) {
				return "", fmt.Errorf("unable to stage %s in %s: %w. Manual upgrade: %s", st.binary, st.targetDir, errors.Join(ctx.Err(), err), releasesURL)
			}

			if fatal := terminalDownloadError(ctx, archivePath, err); fatal != nil {
				return "", fatal
			}

			switch {
			case errors.Is(err, errNoBinaryEntry):
				c.cmd.PrintErrln("Archive does not contain " + st.binary + " via " + name + ".")
			case errors.Is(err, errEntryTooLarge):
				c.cmd.PrintErrln("Archive entry for " + st.binary + " exceeds the size limit via " + name + ".")
			default:
				c.cmd.PrintErrln("Failed to extract " + st.binary + " via " + name + ".")
			}
			continue
		}

		version, err := c.probeVersion(ctx, staged)
		if err == nil && strings.TrimPrefix(version, "v") == tag {
			return staged, nil
		}

		if cleanupErr := errors.Join(removeStagedBinary(staged), ctx.Err()); cleanupErr != nil {
			return "", cleanupErr
		}

		if err != nil {
			c.cmd.PrintErrln("Downloaded binary cannot report its version via " + name + ".")
		} else {
			c.cmd.PrintErrln("Downloaded binary version " + version + " does not match release " + st.latest + " via " + name + ".")
		}
	}
	return "", fmt.Errorf("Unable to download a valid %s from any configured route", st.asset) //nolint:staticcheck // Spec-mandated message for parity with the reference installer script.
}

// terminalDownloadError 只向上返回用户取消和本地文件错误。请求错误可能含有代理
// 路径中的凭据，由调用方按脱敏路由名报告并切换镜像。
func terminalDownloadError(ctx context.Context, filename string, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}

	if fileErr, ok := errors.AsType[*os.PathError](err); ok && fileErr.Path == filename {
		return fmt.Errorf("local release file: %w", fileErr)
	}
	return nil
}

// checksumFromManifest 按 GoReleaser 的清单格式精确匹配文件名及 64 位十六进制摘要。
func checksumFromManifest(filename, asset string) (string, error) {
	f, err := os.Open(filename)
	if err != nil {
		return "", err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(nil, checksumsMaxSize+1)

	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 || fields[1] != asset || len(fields[0]) != 64 {
			continue
		}

		if _, err := hex.DecodeString(fields[0]); err == nil {
			return strings.ToLower(fields[0]), nil
		}
	}

	if err := scanner.Err(); err != nil {
		return "", fmt.Errorf("read checksums: %w", err)
	}
	return "", errors.New("no matching SHA-256 checksum")
}

// downloadFile 流式写入 .part 并返回 SHA-256，响应长度未知时也必须执行大小限制。
func downloadFile(ctx context.Context, client *http.Client, requestURL, dest string, timeout time.Duration, maxBytes int64) (_ string, returnErr error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, requestURL, http.NoBody)
	if err != nil {
		return "", err
	}

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() {
		if closeErr := resp.Body.Close(); closeErr != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("close download response: %w", closeErr))
		}
	}()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return "", fmt.Errorf("unexpected status %d", resp.StatusCode)
	}

	if resp.ContentLength > maxBytes {
		return "", fmt.Errorf("response exceeds the %d byte size limit", maxBytes)
	}

	f, err := os.Create(dest)
	if err != nil {
		return "", err
	}

	written, digest, err := copyWithSHA256(f, io.LimitReader(resp.Body, maxBytes+1))
	if written > maxBytes {
		err = errors.Join(err, fmt.Errorf("response exceeds the %d byte size limit", maxBytes))
	}

	if err = errors.Join(err, f.Close()); err != nil {
		return "", errors.Join(err, os.Remove(dest))
	}
	return digest, nil
}

// install 返回是否已经替换程序。锁内复查避免覆盖并发安装的新版本，解锁错误不改变替换结果。
func (c *Update) install(ctx context.Context, st *updateState) (_ bool, returnErr error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}

	lockDir := filepath.Join(st.targetDir, installLockName)
	if err := os.Mkdir(lockDir, 0o750); err != nil {
		if !os.IsExist(err) {
			return false, fmt.Errorf("create installation lock: %w; Manual upgrade: %s", err, releasesURL)
		}
		return false, fmt.Errorf( //nolint:staticcheck // Spec-mandated message for parity with the reference installer script.
			"Unable to acquire installation lock %s; another installer may be running (remove a stale lock only after verifying no installer is active)",
			lockDir,
		)
	}
	defer func() {
		if err := os.Remove(lockDir); err != nil {
			returnErr = errors.Join(returnErr, fmt.Errorf("release installation lock: %w", err))
		}
	}()

	proceed, err := c.shouldInstall(ctx, st)
	if err != nil || !proceed {
		return false, err
	}

	// 在首次 rename 前响应取消。替换开始后必须完成整个操作或回滚。
	if ctxErr := ctx.Err(); ctxErr != nil {
		return false, ctxErr
	}

	if runtime.GOOS == "windows" {
		err = c.replaceWindowsExecutable(st.target, st.staged, os.Rename, os.Remove)
	} else {
		err = os.Rename(st.staged, st.target)
	}

	if err != nil {
		return false, fmt.Errorf("%w; Manual upgrade: %s", err, releasesURL)
	}

	return true, nil
}

// replaceWindowsExecutable 在 Windows 上替换程序。运行中的 exe 可能仍被占用，先移开旧文件，换入失败时尝试回滚。
// 若目标已缺失可直接换入，成功后旧文件仍被占用则只告警。
func (c *Update) replaceWindowsExecutable(target, staged string, rename func(string, string) error, remove func(string) error) error {
	old := target + ".old"

	_, statErr := os.Stat(target)
	if statErr != nil && !os.IsNotExist(statErr) {
		return fmt.Errorf("stat current binary: %w", statErr)
	}

	moved := statErr == nil
	if moved {
		if err := rename(target, old); err != nil {
			return fmt.Errorf("move current binary aside: %w", err)
		}
	}

	if err := rename(staged, target); err != nil {
		stageErr := fmt.Errorf("stage new binary: %w", err)

		// 缺失目标的恢复安装失败时保留原有备份，只回滚本次移开的文件。
		if !moved {
			return stageErr
		}

		if _, statErr := os.Lstat(target); os.IsNotExist(statErr) {
			if rollbackErr := rename(old, target); rollbackErr != nil {
				return errors.Join(stageErr, fmt.Errorf("restore previous binary from %s: %w", old, rollbackErr))
			}
		} else if statErr != nil {
			return errors.Join(stageErr, fmt.Errorf("check target before restoring %s: %w", old, statErr))
		}
		return stageErr
	}

	if err := remove(old); err != nil && !errors.Is(err, os.ErrNotExist) {
		c.cmd.PrintErrf("The previous binary could not be removed (%s): %v. The new binary is in place.\n", old, err)
	}
	return nil
}

// buildRoutes 构造路由链：未指定代理时使用内置镜像列表；末尾追加空前缀
// 路由作为 GitHub 直连兜底，保证所有代理失效时仍可重试直连。
func buildRoutes(proxy string, proxyChanged bool) ([]string, error) {
	prefixes := defaultGithubProxies
	if proxyChanged {
		prefixes = strings.Fields(proxy)
	}

	routes := make([]string, 0, len(prefixes)+1)
	for i, prefix := range prefixes {
		normalized, err := validateProxy(prefix)
		if err != nil {
			return nil, fmt.Errorf("invalid HTTPS proxy at position %d: %w", i+1, err)
		}

		routes = append(routes, normalized)
	}
	return append(routes, ""), nil
}

// validateProxy 校验并规范化代理前缀：拒绝非 HTTPS、带用户信息、缺主机或
// 端口非法的前缀；统一以单斜杠结尾，保证与 releaseLatestURL 等绝对 URL
// 直接拼接后仍是合法地址。
func validateProxy(prefix string) (string, error) {
	u, err := url.Parse(prefix)
	if err != nil {
		return "", errors.New("not a valid URL")
	}

	if u.Scheme != "https" {
		return "", errors.New("scheme must be https")
	}

	if u.User != nil {
		return "", errors.New("userinfo is not allowed")
	}

	if u.Host == "" || u.Hostname() == "" {
		return "", errors.New("missing host")
	}

	if strings.TrimSpace(u.Hostname()) != u.Hostname() {
		return "", errors.New("invalid hostname")
	}

	if strings.ContainsAny(prefix, "?#") {
		return "", errors.New("query and fragment are not allowed")
	}

	if strings.HasSuffix(u.Host, ":") {
		return "", errors.New("invalid port")
	}

	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", errors.New("invalid port")
		}
	}
	return strings.TrimRight(u.String(), "/") + "/", nil
}

// routeName 生成日志中使用的路由名，只暴露主机名与端口，避免把前缀路径
// 中的访问令牌等敏感信息打印到日志。
func routeName(prefix string) string {
	if prefix == "" {
		return "GitHub"
	}

	u, err := url.Parse(prefix)
	if err != nil || u.Host == "" || strings.TrimSpace(u.Host) != u.Host {
		return "configured HTTPS proxy"
	}
	return "HTTPS proxy " + u.Host
}

// semver holds a parsed SemVer 2.0.0 version; build metadata is stripped
// because it never participates in precedence.
type semver struct {
	core string
	pre  string
}

func parseSemver(version string) (*semver, error) {
	v := strings.TrimPrefix(version, "v")
	if !semverPattern.MatchString(v) {
		return nil, errors.New("invalid SemVer")
	}

	withoutBuild, _, _ := strings.Cut(v, "+")
	core, pre, _ := strings.Cut(withoutBuild, "-")
	return &semver{core: core, pre: pre}, nil
}

// Compare returns -1, 0 or 1 following the SemVer 2.0.0 precedence rules.
func (v *semver) Compare(o *semver) int {
	if order := slices.CompareFunc(strings.Split(v.core, "."), strings.Split(o.core, "."), compareDecimal); order != 0 {
		return order
	}

	switch {
	case v.pre == o.pre:
		return 0
	case v.pre == "":
		return 1
	case o.pre == "":
		return -1
	default:
		return slices.CompareFunc(strings.Split(v.pre, "."), strings.Split(o.pre, "."), compareIdentifier)
	}
}

// compareDecimal 比较十进制字符串，避免大版本号或预发布数字标识符溢出。
func compareDecimal(left, right string) int {
	return cmp.Or(cmp.Compare(len(left), len(right)), strings.Compare(left, right))
}

func compareIdentifier(left, right string) int {
	leftNumeric, rightNumeric := isNumeric(left), isNumeric(right)

	switch {
	case leftNumeric && rightNumeric:
		return compareDecimal(left, right)
	case leftNumeric:
		return -1
	case rightNumeric:
		return 1
	default:
		return strings.Compare(left, right)
	}
}

func isNumeric(s string) bool {
	if s == "" {
		return false
	}

	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func assetName(goos, goarch, goarm string) (string, error) {
	var osName string

	switch goos {
	case "linux":
		osName = "Linux"
	case "darwin":
		osName = "Darwin"
	case "windows":
		osName = "Windows"
	case "freebsd":
		osName = "Freebsd"
	case "openbsd":
		osName = "Openbsd"
	case "netbsd":
		osName = "Netbsd"
	default:
		return "", fmt.Errorf("unsupported GOOS: %s", goos)
	}

	var archName string

	switch goarch {
	case "amd64":
		archName = "x86_64"
	case "386":
		archName = "i386"
	case "arm":
		if goarm != "6" {
			return "", fmt.Errorf("unsupported GOARM: %s", goarm)
		}

		archName = "armv6"
	case "arm64", "s390x", "ppc64", "ppc64le", "riscv64", "mips", "mipsle", "mips64", "mips64le", "loong64":
		archName = goarch
	default:
		return "", fmt.Errorf("unsupported GOARCH: %s", goarch)
	}

	ext := "tar.gz"
	if goos == "windows" {
		ext = "zip"
	}
	return "ncmctl_" + osName + "_" + archName + "." + ext, nil
}

// versionFromReleaseURL 从重定向后的最终 URL 提取版本号，兼容两种形态：
// 一是代理前缀拼接出的 GitHub 直链（proxy.example/https://github.com/.../tag/v1.2.3），
// 二是代理把请求原样回弹给 GitHub 后的直连 tag 链接。两种情况都要求仓库
// 路径与本项目的 tag 前缀完全一致，外来仓库或多余路径一律拒绝。
func versionFromReleaseURL(releaseURL, prefix string) (string, error) {
	tag, ok := strings.CutPrefix(releaseURL, prefix+releaseTagPrefix)
	if !ok && prefix != "" {
		tag, ok = strings.CutPrefix(releaseURL, releaseTagPrefix)
	}

	if !ok {
		return "", errors.New("unexpected release URL")
	}

	version, ok := strings.CutPrefix(tag, "v")
	if !ok || !semverPattern.MatchString(version) {
		return "", errors.New("invalid release tag")
	}
	return tag, nil
}

// binaryVersion 执行目标二进制 --version 并扫描输出中的 "Version:" 行；
// 行首允许任意空白、行尾容忍 CRLF，以兼容带 ASCII art 等额外内容的输出。
// 在 Linux 等系统上，同进程多协程并发 fork/exec 时，刚写完关闭的可执行文件
// 可能短暂触发 ETXTBSY（https://go.dev/issue/22315），遇到该瞬时错误时退避重试。
func binaryVersion(ctx context.Context, binaryPath string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, binaryVersionTimeout)
	defer cancel()

	out, err := execBinaryOutput(ctx, func() ([]byte, error) {
		cmd := exec.CommandContext(ctx, binaryPath, "--version")
		cmd.WaitDelay = time.Second
		return cmd.Output()
	})
	if err != nil {
		return "", err
	}

	for line := range strings.SplitSeq(string(out), "\n") {
		rest, found := strings.CutPrefix(strings.TrimLeft(line, " \t"), "Version:")
		if version := strings.TrimSpace(rest); found && version != "" {
			return version, nil
		}
	}
	return "", errors.New("no Version line found")
}

// execBinaryOutput 仅对瞬时 ETXTBSY 有限次指数退避，所有重试共用版本探测的超时。
func execBinaryOutput(ctx context.Context, run func() ([]byte, error)) ([]byte, error) {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		out, err := run()

		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}

		if !errors.Is(err, syscall.ETXTBSY) || attempt+1 == binaryVersionAttempts {
			return out, err
		}

		if err := utils.Sleep(ctx, binaryVersionRetryDelay<<attempt); err != nil {
			return nil, err
		}
	}
}

// buildGOARM reports the GOARM build setting, which Go does not expose as a
// runtime constant; only relevant for the 32-bit ARM port.
func buildGOARM() string {
	if runtime.GOARCH != "arm" {
		return ""
	}

	info, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}

	for _, setting := range info.Settings {
		if setting.Key == "GOARM" {
			return setting.Value
		}
	}
	return ""
}

// newUpdateHTTPClient 构造升级流程专用的客户端：显式禁用环境代理（路由链
// 由 buildRoutes 决定，避免系统代理破坏回退语义），并禁止重定向到非 HTTPS。
func newUpdateHTTPClient() *http.Client {
	transport := &http.Transport{IdleConnTimeout: 90 * time.Second}
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = base.Clone()
	}

	transport.Proxy = nil
	transport.DialContext = (&net.Dialer{Timeout: connectTimeout, KeepAlive: 30 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = connectTimeout
	transport.ForceAttemptHTTP2 = true

	return &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			// 代理路径和下载地址可能含有令牌，重定向时不转发来源地址。
			req.Header.Del("Referer")

			if req.URL.Scheme != "https" {
				return errors.New("redirect to a non-HTTPS URL")
			}

			// 自定义 CheckRedirect 后需显式保留 net/http 的重定向上限。
			if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			return nil
		},
	}
}

// extractBinaryFromArchive 按扩展名分派到 tar.gz 或 zip 解包，仅提取与
// 二进制名完全相同的常规文件条目（GoReleaser 归档不含目录层级），写出为
// 可执行的暂存文件并返回其路径；条目大小超过 maxBytes 时拒绝。
func extractBinaryFromArchive(archivePath, destDir, binaryName string, maxBytes int64) (string, error) {
	if strings.HasSuffix(strings.TrimSuffix(archivePath, ".part"), ".zip") {
		return extractBinaryFromZip(archivePath, destDir, binaryName, maxBytes)
	}
	return extractBinaryFromTarGz(archivePath, destDir, binaryName, maxBytes)
}

func extractBinaryFromTarGz(archivePath, destDir, binaryName string, maxBytes int64) (string, error) {
	f, err := os.Open(archivePath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return "", errNoBinaryEntry
		}

		if err != nil {
			return "", err
		}

		if hdr.Name != binaryName || hdr.Typeflag != tar.TypeReg || !safeArchiveEntry(hdr.Name) {
			continue
		}
		return writeStagedBinary(destDir, tr, maxBytes)
	}
}

func extractBinaryFromZip(archivePath, destDir, binaryName string, maxBytes int64) (string, error) {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return "", err
	}
	defer func() { _ = zr.Close() }()

	for _, zf := range zr.File {
		if zf.Name != binaryName || !zf.FileInfo().Mode().IsRegular() || !safeArchiveEntry(zf.Name) {
			continue
		}

		rc, err := zf.Open()
		if err != nil {
			return "", err
		}

		staged, err := writeStagedBinary(destDir, rc, maxBytes)
		_ = rc.Close()
		return staged, err
	}
	return "", errNoBinaryEntry
}

// safeArchiveEntry rejects absolute paths and path traversal before the entry
// is extracted, even though the staged file name never derives from it.
func safeArchiveEntry(name string) bool {
	if path.IsAbs(name) || strings.Contains(name, "\\") {
		return false
	}

	cleaned := path.Clean(name)
	return cleaned != ".." && !strings.HasPrefix(cleaned, "../")
}

// removeStagedBinary 允许候选文件已被移走。安装锁由持锁者单独释放，不能忽略锁丢失。
func removeStagedBinary(filename string) error {
	if err := os.Remove(filename); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove staged binary: %w", err)
	}
	return nil
}

// writeStagedBinary 把归档条目写出到目标目录内的临时文件并赋予可执行权限；
// 临时文件与目标二进制同目录，保证后续 os.Rename 在同一文件系统上原子完成。
// Sync 确保替换前数据已落盘，避免崩溃在 rename 与落盘之间留下损坏二进制。
func writeStagedBinary(destDir string, r io.Reader, maxBytes int64) (_ string, returnErr error) {
	f, err := os.CreateTemp(destDir, ".ncmctl.update-*")
	if err != nil {
		return "", errors.Join(errCreateStaging, err)
	}
	defer func() {
		if closeErr := f.Close(); closeErr != nil {
			returnErr = errors.Join(returnErr, errCreateStaging, closeErr)
		}

		if returnErr != nil {
			if removeErr := removeStagedBinary(f.Name()); removeErr != nil {
				returnErr = errors.Join(returnErr, errCreateStaging, removeErr)
			}
		}
	}()

	written, err := io.Copy(f, io.LimitReader(r, maxBytes+1))
	if err != nil {
		if pathErr, ok := errors.AsType[*os.PathError](err); ok && pathErr.Path == f.Name() {
			return "", errors.Join(errCreateStaging, err)
		}
		return "", err
	}

	if written > maxBytes {
		return "", errEntryTooLarge
	}

	if err := f.Chmod(0o755); err != nil { // #nosec G302 -- staged release binary must be executable
		return "", errors.Join(errCreateStaging, err)
	}

	if err := f.Sync(); err != nil {
		return "", errors.Join(errCreateStaging, err)
	}
	return f.Name(), nil
}
