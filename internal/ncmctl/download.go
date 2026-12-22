// Copyright (c) 2024-2026 chaunsin
// SPDX-License-Identifier: MIT

package ncmctl

import (
	"context"
	"crypto/md5" //nolint:gosec // Download integrity is verified against the server-provided MD5 checksum.
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http/httputil"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/cheggaaa/pb/v3"
	"github.com/mattn/go-runewidth"
	"github.com/spf13/cobra"
	"golang.org/x/sync/semaphore"

	"github.com/chaunsin/netease-cloud-music/api"
	"github.com/chaunsin/netease-cloud-music/api/types"
	"github.com/chaunsin/netease-cloud-music/api/weapi"
	"github.com/chaunsin/netease-cloud-music/pkg/log"
	"github.com/chaunsin/netease-cloud-music/pkg/utils"
)

const (
	barNameWidth = 35
	// barTemplate see: https://github.com/cheggaaa/pb/blob/master/v3/element.go .
	barTemplate = `{{string . "prefix"}} {{ bar . (blue "[") (green "-") (cycle . "↖" "↗" "↘" "↙" ) " " (blue "]") }} {{counters . "%s/%s"}} {{percent . "%6.2f%%"}}`
)

func fixedWidthName(s string, width int) string {
	return runewidth.FillRight(runewidth.Truncate(s, width, "..."), width)
}

type DownloadOpts struct {
	Output      string // 输出目录
	Parallel    int64  // 并发下载数量
	Level       string // 歌曲品质 types.Level
	EncodeType  string // 编码类型
	ImmerseType string // 沉浸式类型
	Strict      bool   // 严格模式。当开起时指定的歌曲品质不符合要求,则不进行下载
	Tag         bool
}

type Download struct {
	root *Root
	cmd  *cobra.Command
	opts DownloadOpts
	l    *log.Logger
}

func NewDownload(root *Root, l *log.Logger) *Download {
	c := &Download{
		root: root,
		l:    l,
		cmd: &cobra.Command{
			Use:   "download <id-or-url> [id-or-url...]",
			Short: "Download songs, albums, artists, or playlists",
			Long: "Download one or more resources after resolving song IDs or NetEase song, album, " +
				"artist, and playlist URLs. Login is required. Completed files are written to --output " +
				"after MD5 verification; --strict skips songs when the exact quality is unavailable.",
			Example: "  ncmctl download 2161154646\n" +
				"  ncmctl download --level hires 'https://music.163.com/song?id=1820944399'\n" +
				"  ncmctl download --strict 'https://music.163.com/playlist?id=593617579'\n" +
				"  ncmctl download --output ./music --parallel 5 2161154646",
			Args: cobra.MinimumNArgs(1),
		},
	}
	c.addFlags()
	c.cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return c.execute(cmd.Context(), args)
	}
	return c
}

func (c *Download) Add(command ...*cobra.Command) {
	c.cmd.AddCommand(command...)
}

func (c *Download) Command() *cobra.Command {
	return c.cmd
}

func (c *Download) addFlags() {
	c.cmd.PersistentFlags().StringVarP(&c.opts.Output, "output", "o", "./download", "directory for completed music files")
	c.cmd.PersistentFlags().Int64VarP(&c.opts.Parallel, "parallel", "p", 5, "maximum concurrent downloads (1-20)")
	c.cmd.PersistentFlags().StringVarP(
		&c.opts.Level,
		"level",
		"l",
		string(types.LevelLossless),
		"requested quality: standard/128, higher/192, exhigh/HQ/320, lossless/SQ, or hires/HR",
	)
	c.cmd.PersistentFlags().StringVarP(&c.opts.EncodeType, "encode-type", "", "flac", "encode type sent to the player URL endpoint")
	c.cmd.PersistentFlags().StringVarP(&c.opts.ImmerseType, "immerse-type", "", "c51", "immersive-audio type sent to the player URL endpoint")
	c.cmd.PersistentFlags().BoolVar(&c.opts.Strict, "strict", false, "skip a song when the exact requested quality is unavailable")
	c.cmd.PersistentFlags().BoolVar(&c.opts.Tag, "tag", true, "reserved for compatibility; download tag writing is not implemented")
}

func (c *Download) validate() error {
	if c.opts.Parallel <= 0 || c.opts.Parallel > 20 {
		return errors.New("parallel must be between 1 and 20")
	}

	lv, err := strconv.ParseInt(c.opts.Level, 10, 64)
	if err == nil {
		switch lv {
		case 128:
			c.opts.Level = string(types.LevelStandard)
		case 192:
			c.opts.Level = string(types.LevelHigher)
		case 320:
			c.opts.Level = string(types.LevelExhigh)
		default:
			return fmt.Errorf("%v level is not support", lv)
		}
	}

	switch types.Level(c.opts.Level) {
	case "":
		return errors.New("level is empty")
	case types.LevelStandard,
		types.LevelHigher,
		types.LevelExhigh,
		types.LevelLossless,
		types.LevelHires:
		// types.LevelJyeffect,
		// types.LevelSky,
		// types.LevelJymaster:
		// validate ok
	default:
		switch strings.ToUpper(c.opts.Level) {
		case "HQ":
			c.opts.Level = string(types.LevelExhigh)
		case "SQ":
			c.opts.Level = string(types.LevelLossless)
		case "HR":
			c.opts.Level = string(types.LevelHires)
		default:
			return fmt.Errorf("[%s] quality is not support", c.opts.Level)
		}
	}
	return nil
}

func (c *Download) execute(ctx context.Context, args []string) error {
	if err := c.validate(); err != nil {
		return fmt.Errorf("validate: %w", err)
	}

	cli, err := api.NewClient(c.root.Cfg.Network, c.l)
	if err != nil {
		return fmt.Errorf("NewClient: %w", err)
	}
	defer closeAPIClient(ctx, cli, c.l)

	request := weapi.New(cli)

	// 判断是否需要登录
	if request.NeedLogin(ctx) {
		return errors.New("need login")
	}

	// 刷新token过期时间
	defer func() {
		refresh, refreshErr := request.TokenRefresh(ctx, &weapi.TokenRefreshReq{})
		if refreshErr != nil || refresh.Code != 200 {
			c.l.Warnf("TokenRefresh resp:%+v err: %s", refresh, refreshErr)
		}
	}()

	if mkdirErr := utils.MkdirIfNotExist(c.opts.Output, 0o755); mkdirErr != nil {
		return fmt.Errorf("MkdirIfNotExist: %w", mkdirErr)
	}

	// 解析处理输入的资源类型
	songs, err := c.inputParse(ctx, args, request)
	if err != nil {
		return fmt.Errorf("inputParse: %w", err)
	}

	var (
		total  = int64(len(songs))
		failed atomic.Int64
		sema   = semaphore.NewWeighted(c.opts.Parallel)
	)

	pool, err := pb.StartPool()
	if err != nil {
		return fmt.Errorf("StartPool: %w", err)
	}

	defer func() {
		_ = pool.Stop()

		c.cmd.Printf("report total: %v success: %v failed: %v\n", total, total-failed.Load(), failed.Load())
	}()

	for i := range songs {
		song := &songs[i]

		if err := sema.Acquire(ctx, 1); err != nil {
			return fmt.Errorf("acquire: %w", err)
		}
		go func() {
			defer sema.Release(1)

			if err := c.download(ctx, cli, request, song, pool); err != nil {
				failed.Add(1)
				c.l.Errorf("download %s err: %v", song.String(), err)
				// c.cmd.Printf("download %s err: %v\n", song.String(), err)
				return
			}
		}()
	}

	if err := sema.Acquire(ctx, c.opts.Parallel); err != nil {
		return fmt.Errorf("wait: %w", err)
	}

	if n := failed.Load(); n > 0 {
		return fmt.Errorf("%d of %d downloads failed", n, total)
	}
	return nil
}

func (c *Download) fetchSongDetails(ctx context.Context, request *weapi.Api, ids []int64) ([]Music, error) {
	pages, err := utils.SplitSlice(ids, 500)
	if err != nil {
		return nil, fmt.Errorf("split song IDs: %w", err)
	}

	var songs []Music

	for _, page := range pages {
		details := make([]weapi.SongDetailReqList, 0, len(page))
		for _, id := range page {
			details = append(details, weapi.SongDetailReqList{Id: strconv.FormatInt(id, 10), V: 0})
		}

		resp, err := request.SongDetail(ctx, &weapi.SongDetailReq{C: details})
		if err != nil {
			return nil, fmt.Errorf("SongDetail: %w", err)
		}

		if resp.Code != 200 {
			return nil, fmt.Errorf("SongDetail err: %+v", resp)
		}

		if len(resp.Songs) == 0 {
			c.l.Warnf("SongDetail Songs is empty")
			continue
		}

		for i := range resp.Songs {
			song := &resp.Songs[i]
			songs = append(songs, Music{
				Id:      song.Id,
				Name:    song.Name,
				Artist:  song.Ar,
				Album:   song.Al,
				AlbumId: song.Al.Id,
				Time:    song.Dt,
			})
		}
	}
	return songs, nil
}

func (c *Download) inputParse(ctx context.Context, args []string, request *weapi.Api) ([]Music, error) {
	var (
		source = make(map[string][]int64)
		set    = make(map[int64]struct{})
		list   []Music
	)

	for _, arg := range args {
		kind, id, err := Parse(arg)
		if err != nil {
			return nil, fmt.Errorf("Parse: %w", err)
		}

		if v, ok := source[kind]; ok {
			source[kind] = append(v, id)
		} else {
			source[kind] = []int64{id}
		}
	}

	for k, ids := range source {
		switch k {
		case "song":
			tmp := make([]int64, 0, len(ids))
			for _, id := range ids {
				if _, ok := set[id]; ok {
					continue
				}

				set[id] = struct{}{}
				tmp = append(tmp, id)
			}

			songs, err := c.fetchSongDetails(ctx, request, tmp)
			if err != nil {
				return nil, err
			}

			list = append(list, songs...)
		case "artist":
			for _, id := range ids {
				for page := 1; ; page++ {
					artist, err := request.ArtistSongs(ctx, &weapi.ArtistSongsReq{
						Id:           id,
						PrivateCloud: "true",
						WorkType:     1,
						Order:        "hot",
						Offset:       int64(page), // 沿用原语义: 第几页, 重叠歌曲由 set 去重
						Limit:        500,
					})
					if err != nil {
						return nil, fmt.Errorf("ArtistSongs(%v): %w", id, err)
					}

					if artist.Code != 200 {
						return nil, fmt.Errorf("ArtistSongs(%v) err: %+v", id, artist)
					}

					if len(artist.Songs) == 0 {
						c.l.Warnf("ArtistSongs(%v) songs is empty", id)
						break
					}

					for i := range artist.Songs {
						v := &artist.Songs[i]
						if _, ok := set[v.Id]; ok {
							continue
						}

						set[v.Id] = struct{}{}

						list = append(list, Music{
							Id:      v.Id,
							Name:    v.Name,
							Artist:  v.Ar,
							Album:   v.Al,
							AlbumId: v.Al.Id,
							Time:    v.Dt,
						})
					}

					if !artist.More {
						break
					}
					// Pending: 处理版权,状态等有效性校验
				}
			}
		case "album":
			for _, id := range ids {
				album, err := request.Album(ctx, &weapi.AlbumReq{Id: strconv.FormatInt(id, 10)})
				if err != nil {
					return nil, fmt.Errorf("Album(%v): %w", id, err)
				}

				if album.Code != 200 {
					return nil, fmt.Errorf("Album(%v) err: %+v", id, album)
				}

				if len(album.Songs) == 0 {
					c.l.Warnf("Album(%v) Songs is empty", id)
					continue
				}

				for i := range album.Songs {
					v := &album.Songs[i]
					if _, ok := set[v.Id]; ok {
						continue
					}

					set[v.Id] = struct{}{}

					list = append(list, Music{
						Id:      v.Id,
						Name:    v.Name,
						Artist:  v.Ar,
						Album:   v.Al,
						AlbumId: v.Al.Id,
						Time:    v.Dt,
					})
				}
				// Pending: 处理版权,状态等有效性校验
			}
		case "playlist":
			for _, id := range ids {
				playlist, err := request.PlaylistDetail(ctx, &weapi.PlaylistDetailReq{Id: strconv.FormatInt(id, 10)})
				if err != nil {
					return nil, fmt.Errorf("PlaylistDetail(%v): %w", id, err)
				}

				if playlist.Code != 200 {
					return nil, fmt.Errorf("PlaylistDetail(%v) err: %+v", id, playlist)
				}

				if playlist.Playlist.TrackIds == nil {
					c.l.Warnf("PlaylistDetail(%v) Tracks is nil", id)
					continue
				}

				tmp := make([]int64, 0, len(playlist.Playlist.TrackIds))
				for i := range playlist.Playlist.TrackIds {
					v := &playlist.Playlist.TrackIds[i]
					if _, ok := set[v.Id]; ok {
						continue
					}

					set[v.Id] = struct{}{}
					tmp = append(tmp, v.Id)
				}

				songs, err := c.fetchSongDetails(ctx, request, tmp)
				if err != nil {
					return nil, err
				}

				list = append(list, songs...)
			}
		default:
			return nil, fmt.Errorf("[%s] is not support", k)
		}
	}

	if len(list) == 0 {
		return nil, errors.New("input resource is empty or the song is copyrighted")
	}
	return list, nil
}

func (c *Download) download(ctx context.Context, cli *api.Client, request *weapi.Api, music *Music, pool *pb.Pool) error {
	var (
		songId    = music.Id
		songIdStr = strconv.FormatInt(songId, 10)
	)

	// 下载进度条
	bar := pb.New64(0).
		Set(pb.Bytes, true).
		Set("prefix", fixedWidthName(fmt.Sprintf("%s - %s", music.ArtistString(), music.NameString()), barNameWidth)).
		SetTemplateString(barTemplate)

	pool.Add(bar)
	defer bar.Finish()

	// 查询音乐支持哪些音质
	qualityResp, err := request.SongMusicQuality(ctx, &weapi.SongMusicQualityReq{SongId: songIdStr})
	if err != nil {
		return fmt.Errorf("SongMusicQuality(%v): %w", songId, err)
	}

	if qualityResp.Code != 200 {
		return fmt.Errorf("SongMusicQuality(%v) err: %+v", songId, qualityResp)
	}

	quality, level, ok := qualityResp.Data.FindBetter(types.Level(c.opts.Level))
	c.l.Debugf("SongMusicQuality(%v) quality level=%s info=%+v", songId, types.LevelString[level], quality)

	if !ok && c.opts.Strict {
		return fmt.Errorf("SongMusicQuality(%v) not support %v", songId, types.Level(c.opts.Level))
	}

	// SongMusicQuality 可能返回全空音质(如无版权/试听歌曲), 此时 quality 为 nil,
	// 但 SongPlayerV1 仍可能返回可用音源; quality 后续仅用于日志输出, 此处提取码率避免空指针解引用。
	var br int64
	if quality != nil {
		br = quality.Br
	}

	// // 获取下载链接地址
	// var downReq = &weapi.SongDownloadUrlReq{
	// 	Id: songIdStr,
	// 	Br: fmt.Sprintf("%d", quality.Br),
	// }
	// downResp, err := request.SongDownloadUrl(ctx, downReq)
	// if err != nil {
	// 	return fmt.Errorf("SongDownloadUrl(%v): %w", songId, err)
	// }
	// if downResp.Code != 200 {
	// 	return fmt.Errorf("SongDownloadUrl(%v) err: %+v", songId, downResp)
	// }
	// // 歌曲变灰则不能下载
	// if downResp.Data.Code != 200 || downResp.Data.Url == "" {
	// 	var msg error
	// 	switch downResp.Data.Code {
	// 	case -110:
	// 		msg = fmt.Errorf("无音源(%v) br: %v code: %v", songId, quality.Br, downResp.Data.Code)
	// 	case -105: // Pending: 待确定完善,目前测试发现,当用户没有会员权益时,会返回-105，其他情况可能也会返回此值
	// 		fallthrough
	// 	default:
	// 		msg = fmt.Errorf("资源已下架或无版权(%v) br: %v code: %v", songId, quality.Br, downResp.Data.Code)
	// 	}
	// 	c.l.Warnf("资源已下架或无版权(%v) detail: %+v", songId, downResp)
	// 	return msg
	// }

	// var downReq = &weapi.SongPlayerReq{
	// 	Ids: []int64{songId},
	// 	Br:  fmt.Sprintf("%d", quality.Br),
	// }
	// downResp, err := request.SongPlayer(ctx, downReq)
	// if err != nil {
	// 	return fmt.Errorf("SongPlayer(%v): %w", songId, err)
	// }
	// if downResp.Code != 200 {
	// 	return fmt.Errorf("SongPlayer(%v) err: %+v", songId, downResp)
	// }
	// if len(downResp.Data) == 0 {
	// 	return fmt.Errorf("SongPlayer(%v) is empty: %+v", songId, downResp)
	// }
	// //歌曲变灰则不能下载
	// if ret := downResp.Data[0]; ret.Code != 200 || ret.Url == "" {
	// 	var msg error
	// 	switch ret.Code {
	// 	case -110:
	// 		msg = fmt.Errorf("无音源(%v) br: %v code: %v", songId, quality.Br, downResp.Data.Code)
	// 	case -105: // Pending: 待确定完善,目前测试发现,当用户没有会员权益时,会返回-105，其他情况可能也会返回此值
	// 		fallthrough
	// 	default:
	// 		msg = fmt.Errorf("资源已下架或无版权(%v) br: %v code: %v", songId, quality.Br, downResp.Data.Code)
	// 	}
	// 	c.l.Warnf("资源已下架或无版权(%v) detail: %+v", songId, downResp)
	// 	return msg
	// }

	// Pending: 待解决传入得音质和下载的品质不准确问题，尝试传入os=pc
	downReq := &weapi.SongPlayerV1Req{
		Ids:         []int64{songId},
		Level:       types.Level(c.opts.Level),
		EncodeType:  c.opts.EncodeType,
		ImmerseType: c.opts.ImmerseType,
	}

	downResp, err := request.SongPlayerV1(ctx, downReq)
	if err != nil {
		return fmt.Errorf("SongPlayerV1(%v): %w", songId, err)
	}

	if downResp.Code != 200 {
		return fmt.Errorf("SongPlayerV1(%v) code=%d message=%q", songId, downResp.Code, downResp.Message)
	}

	if len(downResp.Data) == 0 {
		return fmt.Errorf("SongPlayerV1(%v) returned no download data", songId)
	}
	// 歌曲变灰则不能下载
	if ret := downResp.Data[0]; ret.Code != 200 || ret.Url == "" {
		var msg error

		switch ret.Code {
		case -110:
			msg = fmt.Errorf("无音源(%v) br: %v code: %v", songId, br, ret.Code)
		case -105: // Pending: 待确定完善,目前测试发现,当用户没有会员权益时,会返回-105，其他情况可能也会返回此值
			msg = fmt.Errorf("资源已下架或无版权(%v) br: %v code: %v", songId, br, ret.Code)
		default:
			msg = fmt.Errorf("资源已下架或无版权(%v) br: %v code: %v", songId, br, ret.Code)
		}

		c.l.Warnf("资源已下架或无版权(%v) code=%v message=%v", songId, ret.Code, ret.Message)
		return msg
	}

	drd := downResp.Data[0]

	ext := strings.ToLower(drd.Type)
	if !validOutputExtension(ext) {
		return fmt.Errorf("unexpected download file type %q", drd.Type)
	}

	var (
		dest     = filepath.Join(c.opts.Output, fmt.Sprintf("%s - %s.%s", music.ArtistString(), music.NameString(), ext))
		tempName = fmt.Sprintf("download-*-%s.tmp", music.NameString())
	)

	// 创建临时文件
	file, err := os.CreateTemp(c.opts.Output, tempName)
	if err != nil {
		return fmt.Errorf("CreateTemp: %w", err)
	}
	defer file.Close()

	bar.SetTotal(drd.Size)

	// 下载
	resp, err := cli.Download(ctx, drd.Url, nil, nil, file, bar) //nolint:bodyclose // Download owns and closes the response body.
	if err != nil {
		_ = os.Remove(file.Name())
		return fmt.Errorf("download: %w", err)
	}

	if c.root.Opts.Debug {
		dump, err := httputil.DumpResponse(resp, false)
		if err != nil {
			c.l.Debugf("DumpResponse err: %s", err)
		} else {
			c.l.Debugf("Download DumpResponse: %s", dump)
		}
	}

	size := resp.ContentLength
	c.l.Debugf("id=%v status=%d downloadUrl=%v wantLevel=%v-%v realLevel=%v-%v encodeType=%v type=%v size=%vM,%vKB free=%v tempFile=%s outDir=%s",
		drd.Id, resp.StatusCode, drd.Url, c.opts.Level, br, drd.Level, drd.Br, drd.EncodeType, drd.Type, size/utils.MB, size, types.Free(drd.Fee), file.Name(), dest)

	// 校验md5文件完整性
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		_ = os.Remove(file.Name())
		return fmt.Errorf("seek: %w", err)
	}

	m := md5.New() //nolint:gosec // The remote API provides only an MD5 checksum for this file.
	if _, err := io.Copy(m, file); err != nil {
		_ = os.Remove(file.Name())
		return err
	}

	if m := hex.EncodeToString(m.Sum(nil)); m != drd.Md5 {
		_ = os.Remove(file.Name())
		return fmt.Errorf("file %v md5 not match, want=%s, got=%s", file.Name(), drd.Md5, m)
	}

	// Pending: 设置歌曲tag值
	// if c.opts.Tag {
	//
	// }

	// 显示关闭文件避免Windows系统无法重命名错误: The process cannot access the file because it is being used by another process
	if err := file.Close(); err != nil {
		c.l.Errorf("close %s file err: %s", file.Name(), err)
		_ = os.Remove(file.Name())
		return fmt.Errorf("close temp file: %w", err)
	}

	dest, err = reserveOutputPath(c.opts.Output, fmt.Sprintf("%s - %s", music.ArtistString(), music.NameString()), ext)
	if err != nil {
		_ = os.Remove(file.Name())
		return fmt.Errorf("reserve output: %w", err)
	}

	if err := os.Rename(file.Name(), dest); err != nil {
		_ = os.Remove(file.Name())
		_ = os.Remove(dest)
		return fmt.Errorf("rename: %w", err)
	}

	if err := os.Chmod(dest, 0o644); err != nil { //nolint:gosec // Downloaded media keeps conventional read permissions.
		return fmt.Errorf("chmod: %w", err)
	}
	return nil
}
