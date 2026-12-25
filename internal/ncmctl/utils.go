// Copyright (c) 2024-2026 chaunsin
// SPDX-License-Identifier: MIT

package ncmctl

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/chaunsin/netease-cloud-music/api"
	"github.com/chaunsin/netease-cloud-music/api/types"
	"github.com/chaunsin/netease-cloud-music/pkg/cookiecloud"
	"github.com/chaunsin/netease-cloud-music/pkg/log"
	"github.com/chaunsin/netease-cloud-music/pkg/utils"
)

var (
	urlPattern = "/(song|artist|album|playlist)\\?id=(\\d+)"
	reg        = regexp.MustCompile(urlPattern)

	// outputExtensionPattern 限制输出文件扩展名, 避免服务端或元数据中的特殊字符构造路径.
	outputExtensionPattern = regexp.MustCompile(`^[a-z0-9]{1,8}$`)
)

func Parse(source string) (string, int64, error) {
	// 歌曲id
	id, err := strconv.ParseInt(source, 10, 64)
	if err == nil {
		return "song", id, nil
	}

	if !strings.Contains(source, "music.163.com") {
		return "", 0, fmt.Errorf("could not parse the url: %s", source)
	}

	matched, ok := reg.FindStringSubmatch(source), reg.MatchString(source)
	if !ok || len(matched) < 3 {
		return "", 0, fmt.Errorf("could not parse the url: %s", source)
	}

	id, err = strconv.ParseInt(matched[2], 10, 64)
	if err != nil {
		return "", 0, err
	}
	return matched[1], id, nil
}

// ParseCookeJson 解析cookie.json文件.
func ParseCookeJson(r io.Reader) ([]*http.Cookie, error) {
	var (
		temp    []cookiecloud.CookieData
		cookies []*http.Cookie
	)
	if err := json.NewDecoder(r).Decode(&temp); err != nil {
		return nil, fmt.Errorf("could not read cookies: %w", err)
	}

	for _, v := range temp {
		cookies = append(cookies, &http.Cookie{
			Domain:   v.Domain,
			Expires:  v.GetExpired(),
			HttpOnly: v.HttpOnly,
			Name:     v.Name,
			Path:     v.Path,
			Secure:   v.Secure,
			Value:    v.Value,
			SameSite: sameSite(v.SameSite),
			// Quoted:   false,
		})
	}
	return cookies, nil
}

type Music struct {
	Id      int64
	Name    string
	Artist  []types.Artist
	Album   types.Album
	AlbumId int64
	Time    int64
}

// NameString 返回去除特殊符号的歌曲名.
func (m *Music) NameString() string {
	return utils.Filename(m.Name, "_")
}

func (m *Music) ArtistString() string {
	if len(m.Artist) == 0 {
		return ""
	}

	artistList := make([]string, 0, len(m.Artist))
	for _, ar := range m.Artist {
		artistList = append(artistList, utils.Filename(ar.Name, "_")) // #11 避免文件名中包含特殊字符
	}
	return strings.Join(artistList, ",")
}

func (m *Music) String() string {
	var (
		seconds = m.Time / 1000 // 毫秒换成秒
		hours   = seconds / 3600
		minutes = (seconds % 3600) / 60
		secs    = seconds % 60
		format  = fmt.Sprintf("%02d:%02d:%02d", hours, minutes, secs)
	)
	return fmt.Sprintf("%s-%s(%v) [%s]", m.ArtistString(), m.Name, m.Id, format)
}

// validOutputExtension reports whether ext is safe to append to an output file name.
func validOutputExtension(ext string) bool {
	return outputExtensionPattern.MatchString(ext)
}

// reserveOutputPath 原子地占用 dir 下一个尚不存在的输出文件名, 避免并发任务写入同名文件.
// 返回的路径会创建空占位文件, 调用方负责重命名覆盖或失败时删除.
func reserveOutputPath(dir, base, ext string) (string, error) {
	for i := 0; ; i++ {
		fileName := base
		if i > 0 {
			fileName = fmt.Sprintf("%s(%d)", base, i)
		}

		dest := filepath.Join(dir, fileName+"."+ext)

		file, err := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			if closeErr := file.Close(); closeErr != nil {
				_ = os.Remove(dest)
				return "", fmt.Errorf("close reserved file %q: %w", dest, closeErr)
			}
			return dest, nil
		}

		if !errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("reserve %q: %w", dest, err)
		}
	}
}

func closeAPIClient(ctx context.Context, client *api.Client, l *log.Logger) {
	if err := client.Close(ctx); err != nil {
		l.Errorf("close API client: %v", err)
	}
}

func relativePathDepth(path string) int {
	cleaned := filepath.Clean(path)
	if cleaned == "." {
		return 0
	}
	return len(strings.Split(filepath.ToSlash(cleaned), "/"))
}

func writeFile(cmd *cobra.Command, out string, data []byte) error {
	if out == "" {
		cmd.Println(string(data))
		return nil
	}

	file := out

	if !filepath.IsAbs(out) {
		wd, err := os.Getwd()
		if err != nil {
			return err
		}

		file = filepath.Join(wd, out)
	}

	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return fmt.Errorf("MkdirAll: %w", err)
	}

	if err := os.WriteFile(file, data, 0o600); err != nil {
		return fmt.Errorf("WriteFile: %w", err)
	}

	cmd.Printf("generate file path: %s\n", file)
	return nil
}

// isPrint returns whether s is ASCII and printable according to
// https://tools.ietf.org/html/rfc20#section-4.2.
func isPrint(s string) bool {
	for i := range len(s) {
		if s[i] < ' ' || s[i] > '~' {
			return false
		}
	}
	return true
}

// toLower returns the lowercase version of s if s is ASCII and printable.
func toLower(s string) (string, bool) {
	if !isPrint(s) {
		return "", false
	}
	return strings.ToLower(s), true
}

func sameSite(val string) http.SameSite {
	lowerVal, ascii := toLower(val)
	if !ascii {
		return http.SameSiteDefaultMode
	}

	switch lowerVal {
	case "strict":
		return http.SameSiteStrictMode
	case "lax":
		return http.SameSiteLaxMode
	case "none":
		return http.SameSiteNoneMode
	case "unspecified": // is means http.SameSiteDefaultMode or http.SameSiteNoneMode ?
		return http.SameSiteDefaultMode
	default:
		return http.SameSiteDefaultMode
	}
}

// copyWithSHA256 在写入目标的同时计算摘要，复制失败时不返回部分数据的摘要。
func copyWithSHA256(dst io.Writer, src io.Reader) (int64, string, error) {
	h := sha256.New()

	n, err := io.Copy(io.MultiWriter(dst, h), src)
	if err != nil {
		return n, "", err
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}
