// Copyright (c) 2026 chaunsin
// SPDX-License-Identifier: MIT

package ncmctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/chaunsin/netease-cloud-music/api"
	"github.com/chaunsin/netease-cloud-music/api/eapi"
	"github.com/chaunsin/netease-cloud-music/api/types"
	"github.com/chaunsin/netease-cloud-music/api/weapi"
	"github.com/chaunsin/netease-cloud-music/pkg/log"
	"github.com/chaunsin/netease-cloud-music/pkg/utils"
)

const (
	audioFetchLimit int64 = 512 << 10 // 单次音频拉取上限 512 KiB (PRD FR-04)
	fansAvatarLimit int64 = 20 << 20  // 头像下载上限 20 MiB, 对齐 share 命令封面约定
)

// errStopTaskIterations 点赞遇 250 风控止损当前任务剩余迭代 (不向上触发全局熔断)。
var errStopTaskIterations = errors.New("stop fans group task iterations")

// errFansGroupSessionExpired 会话失效哨兵 (业务码 301); Error() 直接面向用户可读, 包装时不产生额外英文噪音。
var errFansGroupSessionExpired = errors.New("登录态已失效，需要重新登录")

// FansGroupOpts fansgroup 命令选项。
type FansGroupOpts struct {
	GroupID []string // 乐迷团 ID 列表; 为空时自动获取当前账号已加入的乐迷团
	Title   string   // 笔记标题覆盖
	Message string   // 笔记正文覆盖
	Image   string   // 本地图片路径; 空时下载乐迷团头像
	Delete  bool     // 任务循环完成后延时删除本次动态
}

// FansGroup 乐迷团任务命令。
type FansGroup struct {
	root   *Root
	cmd    *cobra.Command
	opts   FansGroupOpts
	l      *log.Logger
	uid    int64 // GetUserInfo 校验后的当前用户 ID, 点赞过滤剔除本人帖子
	status bool  // 位置参数解析结果
	// sleep 与 loadFn 为测试注入点 (不真睡、替换客户端来源), 默认分别为 utils.Sleep 与 c.load。
	sleep  func(ctx context.Context, d time.Duration, randomMax ...time.Duration) error
	loadFn func(ctx context.Context) (*api.Client, *weapi.Api, *eapi.Api, error)
}

// task 调度器通过 scheduledCommand 接口注册本命令 (SPEC 7)。
var _ scheduledCommand = (*FansGroup)(nil)

func NewFansGroup(root *Root, l *log.Logger) *FansGroup {
	c := &FansGroup{
		root:  root,
		l:     l,
		sleep: utils.Sleep,
		cmd: &cobra.Command{
			Use:   "fansgroup [status]",
			Short: "Run fans group (乐迷团) daily missions",
			Long: "Query and run NetEase Cloud Music fans group daily missions: play songs, share songs, " +
				"like fan notes, publish image-text notes and the daily speed-up task. " +
				"This changes account state (play logs, liked songs, likes and public notes); published notes are kept by default. " +
				"Use 'fansgroup status' for a read-only view. Random waits are applied between actions; " +
				"automating this command carries account risk and the usage frequency is up to you.",
			Example: "  # 查看乐迷团任务状态(只读)\n" +
				"  ncmctl fansgroup status\n\n" +
				"  # 自动列出已加入的乐迷团并执行全部任务\n" +
				"  ncmctl fansgroup\n\n" +
				"  # 指定乐迷团, 任务完成后删除本次发布的笔记\n" +
				"  ncmctl fansgroup --group-id <groupID> --delete\n\n" +
				"  # 等价的短参数写法\n" +
				"  ncmctl fansgroup -g <groupID> -d",
			Args: func(cmd *cobra.Command, args []string) error {
				if len(args) > 1 {
					return fmt.Errorf("only one optional 'status' argument is allowed, got %v", args)
				}

				for _, a := range args {
					if a != "status" {
						return fmt.Errorf("unknown argument %q, expected 'status'", a)
					}
				}
				return nil
			},
		},
	}
	c.loadFn = c.load
	c.addFlags()
	c.cmd.RunE = func(cmd *cobra.Command, args []string) error {
		c.status = len(args) > 0
		if err := c.validate(); err != nil {
			return err
		}

		// 参数校验错误保留 usage 与 Cobra Error 前缀; 业务执行失败由 Root.Execute 统一打印一次错误, 避免重复与 Usage 刷屏。
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true

		if c.status {
			return c.executeStatus(cmd.Context())
		}
		return c.execute(cmd.Context())
	}
	return c
}

func (c *FansGroup) Command() *cobra.Command {
	return c.cmd
}

func (c *FansGroup) addFlags() {
	f := c.cmd.Flags()
	f.StringSliceVarP(&c.opts.GroupID, "group-id", "g", nil, "fans group IDs (digits only); comma-separated or repeated; empty lists groups the account has joined")
	f.StringVarP(&c.opts.Title, "title", "t", "", "note title override")
	f.StringVarP(&c.opts.Message, "message", "m", "", "note message override; at least 10 Unicode characters")
	f.StringVarP(&c.opts.Image, "image", "i", "", "local image file; empty downloads the fans group avatar")
	f.BoolVarP(&c.opts.Delete, "delete", "d", false, "delete notes published by this run after the mission loop")
}

func (c *FansGroup) validate() error {
	// --group-id 每个值必须为非空纯数字 (AC-006)
	for _, id := range c.opts.GroupID {
		if !isNumericString(id) {
			return fmt.Errorf("group-id must be a non-empty numeric string, got %q", id)
		}
	}

	if c.status {
		// status 为只读模式, 与写操作 flag 互斥 (AC-004); --group-id 兼容 (AC-005)
		var conflicts []string
		if c.opts.Delete {
			conflicts = append(conflicts, "--delete")
		}

		if c.opts.Title != "" {
			conflicts = append(conflicts, "--title")
		}

		if c.opts.Message != "" {
			conflicts = append(conflicts, "--message")
		}

		if c.opts.Image != "" {
			conflicts = append(conflicts, "--image")
		}

		if len(conflicts) > 0 {
			return fmt.Errorf("'status' is read-only and cannot be combined with %s", strings.Join(conflicts, ", "))
		}
		return nil
	}

	// 标题/正文/图片规则与 share 命令一致, 共用校验
	return validateNoteContent(c.opts.Title, c.opts.Message, c.opts.Image, 10)
}

// load 创建 API 客户端并校验登录, 复用 share.go load() 模式。
func (c *FansGroup) load(ctx context.Context) (*api.Client, *weapi.Api, *eapi.Api, error) {
	cli, err := api.NewClient(c.root.Cfg.Network, c.l)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("create API client: %w", err)
	}

	e := eapi.New(cli)
	w := weapi.New(cli)

	u, err := w.GetUserInfo(ctx, &weapi.GetUserInfoReq{})
	if err != nil {
		_ = cli.Close(ctx)
		return nil, nil, nil, fmt.Errorf("get user info: %w", err)
	}

	if !fansGroupLoggedIn(u) {
		_ = cli.Close(ctx)

		if u.Code == 200 {
			return nil, nil, nil, errors.New("need login: code=200, 登录态已失效请执行 ncmctl login 登录")
		}
		return nil, nil, nil, fmt.Errorf("need login: %w; 请执行 ncmctl login 登录", bizErr(u.Code, false, u.Message, u.Msg))
	}

	c.uid = u.Profile.UserId
	c.cmd.Printf("\n🎵 乐迷团\n\n")
	c.cmd.Printf("  账号: %s(UID %d)\n", u.Profile.Nickname, u.Profile.UserId)

	return cli, w, e, nil
}

// resolveGroupIDs 返回本次要处理的乐迷团 ID 列表.
// 显式传入 --group-id 时原样使用; 未传入时调用接口自动列出当前账号已加入的乐迷团.
func (c *FansGroup) resolveGroupIDs(ctx context.Context, e *eapi.Api) ([]string, error) {
	if len(c.opts.GroupID) > 0 {
		return c.opts.GroupID, nil
	}

	resp, err := e.FansGroupUserGroupsGet(ctx, &eapi.FansGroupUserGroupsGetReq{})
	if err != nil {
		return nil, fmt.Errorf("list joined fans groups: %w", err)
	}

	if err := bizErr(resp.Code, resp.Error, resp.Message, resp.Msg); err != nil {
		return nil, fmt.Errorf("list joined fans groups: %w", err)
	}

	c.cmd.Printf("\n👥 已加入的乐迷团: %d 个\n", len(resp.Data.Groups))
	ids := make([]string, 0, len(resp.Data.Groups))

	for i := range resp.Data.Groups {
		g := &resp.Data.Groups[i]
		if !isNumericString(g.FansGroupId) {
			return nil, fmt.Errorf("list joined fans groups: invalid group id %q", g.FansGroupId)
		}

		c.cmd.Printf("  %s(groupID %s) 歌手: %s 等级: %s\n", g.FansGroupName, g.FansGroupId, g.ArtistName, g.UserLevel.Segment)
		ids = append(ids, g.FansGroupId)
	}

	if len(ids) == 0 {
		c.cmd.Printf("  未加入任何乐迷团\n")
	}

	return ids, nil
}

// readGroup 读取单团详情、加入状态与任务列表, 返回 missions=nil 表示经会话复核确认的真实未加入。
func (c *FansGroup) readGroup(ctx context.Context, e *eapi.Api, w *weapi.Api, gid string) (*eapi.FansGroupDetailGetResp, *eapi.FansGroupUserGroupDetailGetResp, *eapi.FansGroupMissionAllResp, error) {
	detail, err := e.FansGroupDetailGet(ctx, &eapi.FansGroupDetailGetReq{GroupId: gid})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("fans group detail: %w", err)
	}

	if err = bizErr(detail.Code, detail.Error, detail.Message, detail.Msg); err != nil {
		return nil, nil, nil, fmt.Errorf("fans group detail: %w", err)
	}

	member, err := e.FansGroupUserGroupDetailGet(ctx, &eapi.FansGroupUserGroupDetailGetReq{GroupId: gid})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("fans group member detail: %w", err)
	}

	if err = bizErr(member.Code, member.Error, member.Message, member.Msg); err != nil {
		return nil, nil, nil, fmt.Errorf("fans group member detail: %w", err)
	}

	m := member.Data.FansGroupMemberDetail
	mismatch := c.uid > 0 && m.UserId != 0 && m.UserId != c.uid

	// 会话失效时成员详情可能是 null/Joined=false 空壳或他人视角, 须先用只读 GetUserInfo 复核会话再判未加入。
	if !m.Joined || mismatch {
		if sErr := c.verifyFansGroupSession(ctx, w); sErr != nil {
			return nil, nil, nil, sErr
		}

		if !m.Joined {
			return detail, member, nil, nil
		}
		return nil, nil, nil, fmt.Errorf("fans group member detail: userId=%d 与当前登录用户 uid=%d 不一致", m.UserId, c.uid)
	}

	missions, err := e.FansGroupMissionAll(ctx, &eapi.FansGroupMissionAllReq{FansGroupId: gid})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("fans group mission all: %w", err)
	}

	if err := checkMissionAll(missions); err != nil {
		return nil, nil, nil, fmt.Errorf("fans group mission all: %w", err)
	}
	return detail, member, missions, nil
}

// verifyFansGroupSession 复核登录会话: 仅业务层确认无会话时返回会话失效哨兵, 传输失败返回普通前置错误。
func (c *FansGroup) verifyFansGroupSession(ctx context.Context, w *weapi.Api) error {
	u, err := w.GetUserInfo(ctx, &weapi.GetUserInfoReq{})
	if err != nil {
		return fmt.Errorf("GetUserInfo 复核会话失败: %w", err)
	}

	if fansGroupLoggedIn(u) {
		return nil
	}

	if u.Code == 200 {
		return fmt.Errorf("GetUserInfo 未返回有效用户 profile: %w", errFansGroupSessionExpired)
	}
	return fmt.Errorf("GetUserInfo: %w", bizErr(u.Code, false, u.Message, u.Msg))
}

func (c *FansGroup) executeStatus(ctx context.Context) error {
	if err := c.validate(); err != nil {
		return err
	}

	cli, w, e, err := c.loadFn(ctx)
	if err != nil {
		return err
	}
	defer closeAPIClient(ctx, cli, c.l)

	groupIDs, err := c.resolveGroupIDs(ctx, e)
	if err != nil {
		return err
	}

	// 只读流程: 逐团读取输出; 不等待、不执行、不上传、不发布、不点赞、不红心、不删除
	var errs []error

	for _, gid := range groupIDs {
		if err := c.statusGroup(ctx, e, w, gid); err != nil {
			if errors.Is(err, errFansGroupSessionExpired) {
				c.cmd.Printf("\n[登录态失效] 已停止剩余乐迷团查询，请重新登录\n")
				return err
			}

			errs = append(errs, err)
		}
	}

	if len(errs) > 0 {
		return errors.Join(errs...)
	}

	c.cmd.Printf("\n状态查看完成\n")
	return nil
}

// statusGroup 只读输出单团详情、加入状态与任务进度。
func (c *FansGroup) statusGroup(ctx context.Context, e *eapi.Api, w *weapi.Api, gid string) error {
	detail, member, missions, err := c.readGroup(ctx, e, w, gid)
	if err != nil {
		return fmt.Errorf("fans group %s: %w", gid, err)
	}

	info := detail.Data.FansGroupInfo
	c.cmd.Printf("\n👥 乐迷团: %s(groupID %s)\n", info.FansGroupName, gid)
	c.cmd.Printf("  歌手: %s\n", info.ArtistName)

	m := member.Data.FansGroupMemberDetail
	if !m.Joined {
		c.cmd.Printf("  加入状态: 未加入\n")
		return nil
	}

	c.cmd.Printf("  加入状态: 已加入 等级%s(%s) 头衔进度%s\n", m.Level.Level, m.Level.FanTitle, m.Level.Segment)

	c.printMissions(missions)
	return nil
}

func (c *FansGroup) printMissions(missions *eapi.FansGroupMissionAllResp) {
	c.cmd.Printf("  任务列表:\n")

	for i := range missions.Data.Normal.Data {
		v := &missions.Data.Normal.Data[i]
		c.cmd.Printf("    %s: 状态=%s 进度=%d/%d 积分=%s\n", v.Title, v.Status, v.CurrentProgress, v.AllProgress, v.Integral)
	}

	if o := missions.Data.Originality.Data; o.Title != "" {
		c.cmd.Printf("    %s(%s): 状态=%s 进度=%d/%d 积分=%s\n", o.Title, o.Subtitle, o.Status, o.CurrentProgress, o.AllProgress, o.Integral)
	}

	c.cmd.Printf("  剩余积分: %d 今日亲密度上限: %d\n", missions.Data.RemainingIntegral, missions.Data.DailyMaxIntimacy)
}

func (c *FansGroup) execute(ctx context.Context) error {
	if err := c.validate(); err != nil {
		return err
	}

	cli, w, e, err := c.loadFn(ctx)
	if err != nil {
		return err
	}
	defer closeAPIClient(ctx, cli, c.l)

	groupIDs, err := c.resolveGroupIDs(ctx, e)
	if err != nil {
		return err
	}

	// 逐团串行执行, 单团普通失败隔离 (AC-008); 301 会话失效全局熔断
	var groupErrs []error

	for i, gid := range groupIDs {
		if i > 0 {
			// 乐迷团之间 3~10s (D5)
			if err := c.sleep(ctx, 3*time.Second, 10*time.Second); err != nil {
				return err
			}
		}

		if err := c.runGroup(ctx, e, w, gid); err != nil {
			if errors.Is(err, errFansGroupSessionExpired) {
				c.cmd.Printf("\n[登录态失效] 已停止后续所有乐迷团任务，请重新登录 (如 ncmctl login)\n")
				return err
			}

			// ctx 取消/超时不是团失败: 立即整体退出, 不再进入下一团 (AC-031)
			if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return err
			}

			c.cmd.Printf("  [失败] %v\n", err)
			groupErrs = append(groupErrs, err)
		}
	}

	if len(groupErrs) > 0 {
		return errors.Join(groupErrs...)
	}

	c.cmd.Printf("\n乐迷团任务完成\n")
	return nil
}

// runGroup 单团编排: 详情 → 加入状态 → 任务列表 → 分发循环 → 加速任务 → 最终进度 → 可选删除 → 聚合。
// 会话失效返回包装 errFansGroupSessionExpired 的错误由 execute 全局熔断; 其余 error 按团隔离处理 (AC-008)。
func (c *FansGroup) runGroup(ctx context.Context, e *eapi.Api, w *weapi.Api, gid string) (err error) {
	detail, member, missions, err := c.readGroup(ctx, e, w, gid)
	if err != nil {
		return fmt.Errorf("fans group %s: %w", gid, err)
	}

	// todo: 后续考虑自动加入相应的乐迷团
	if !member.Data.FansGroupMemberDetail.Joined {
		c.cmd.Printf("\n👥 乐迷团 %s(groupID %s): 未加入,跳过任务执行\n", detail.Data.FansGroupInfo.FansGroupName, gid)
		return nil // 未加入不判失败 (D3)
	}

	var (
		info      = detail.Data.FansGroupInfo
		rt        = &fansGroupRuntime{groupID: gid, boardID: info.BoardId, groupName: info.FansGroupName, avatarURL: info.HeadAvatarUrl}
		normals   = missions.Data.Normal.Data
		orig      = missions.Data.Originality.Data
		hasOrig   = orig.Title != "" && !missionCompleted(orig.Status, orig.CurrentProgress, orig.AllProgress)
		noteIdx   = -1 // 发布任务结果在 rt.results 中的下标, 供删除结果回填
		undeleted []int64
	)

	c.cmd.Printf("\n👥 乐迷团: %s(groupID %s)\n", rt.groupName, gid)
	c.printMissions(missions)

	// 正常结束与会话熔断共用同一处汇总出口, 避免各阶段重复打印任务结果。
	defer func() {
		c.printTaskResults(rt.results)

		if c.opts.Delete && errors.Is(err, errFansGroupSessionExpired) {
			if len(undeleted) == 0 {
				undeleted = rt.eventIDs
			}

			if len(undeleted) > 0 {
				c.cmd.Printf("  以下动态未确认删除成功，请手动清理 (动态ID): %v\n", undeleted)
			}
		}
	}()

	// 执行普通任务
	for i := range normals {
		m := &normals[i]
		if missionCompleted(m.Status, m.CurrentProgress, m.AllProgress) {
			c.cmd.Printf("  [%s] 已完成(%d/%d),跳过\n", m.Title, m.CurrentProgress, m.AllProgress)
			rt.results = append(rt.results, skipResult(m.Title, "已完成"))
			continue
		}

		if err := c.sleep(ctx, 2*time.Second, 5*time.Second); err != nil {
			return err
		}

		var (
			result      taskResult
			dispatchErr error
		)

		switch {
		case strings.Contains(m.Title, "播放"):
			result, dispatchErr = c.runPlayMission(ctx, w, m, rt)
		case strings.Contains(m.Title, "分享"):
			result, dispatchErr = c.runShareMission(ctx, e, m)
		case strings.Contains(m.Title, "点赞"):
			result, dispatchErr = c.runLikeMission(ctx, e, m, rt)
		case strings.Contains(m.Title, "笔记"), strings.Contains(m.Title, "发布"):
			noteIdx = len(rt.results)
			result, dispatchErr = c.runNoteMission(ctx, e, m, rt)
		default:
			c.cmd.Printf("  [%s] 未知任务类型,跳过\n", m.Title)
			result = skipResult(m.Title, "未知任务类型")
		}

		if dispatchErr != nil {
			if errors.Is(dispatchErr, errFansGroupSessionExpired) {
				result.Reason = "登录态失效中止"

				rt.results = append(rt.results, result)

				for j := i + 1; j < len(normals); j++ {
					nm := &normals[j]
					if missionCompleted(nm.Status, nm.CurrentProgress, nm.AllProgress) {
						rt.results = append(rt.results, skipResult(nm.Title, "已完成"))
					} else {
						rt.results = append(rt.results, skipResult(nm.Title, "登录态失效中止，未执行"))
					}
				}

				if hasOrig {
					rt.results = append(rt.results, skipResult(orig.Title, "登录态失效中止，未执行"))
				}
			}
			return dispatchErr
		}

		rt.results = append(rt.results, result)
	}

	// 执行加速任务，无任务或已完成时静默跳过 (目前只实现红心加速)。
	if hasOrig {
		result, speedErr := c.runSpeedUpMission(ctx, w, &orig, rt)
		if speedErr != nil && errors.Is(speedErr, errFansGroupSessionExpired) {
			result.Reason = "登录态失效中止"
		}

		rt.results = append(rt.results, result)

		if speedErr != nil {
			return speedErr
		}
	}

	// 最终进度回显 (5.1.8): 本轮全部 skipped 未执行任何任务时不重复拉取; 仅 301 返回 error 触发熔断, 其余异常尽力而为
	if slices.ContainsFunc(rt.results, func(r taskResult) bool { return r.Status != taskSkipped }) {
		if err := c.printFinalProgress(ctx, e, gid); err != nil {
			return err
		}
	}

	// 可选删除 (5.1.8, D2 时序: 发布循环全部完成后统一延时删除)
	if c.opts.Delete {
		var deleteErr error

		undeleted, deleteErr = c.deleteNotes(ctx, e, rt.eventIDs)

		// 非 301 删除失败记为部分成功并列未删 ID, 不改退出码; 301 则由 defer 汇总未删 ID 并非零退出
		if len(undeleted) > 0 && noteIdx >= 0 {
			r := &rt.results[noteIdx]
			if r.Status == taskDone {
				r.Status = taskPartial
			}

			r.Reason = fmt.Sprintf("%d 条动态删除失败/未删除: %v", len(undeleted), undeleted)
		}

		if deleteErr != nil {
			return deleteErr
		}
	}

	// D3: 至少执行过一个任务且所有已执行结果均为 failed 才判团失败 (空集/全 skipped 不判失败, skipped 不计入已执行)
	var executed, failed int

	for _, r := range rt.results {
		if r.Status == taskSkipped {
			continue
		}

		executed++

		if r.Status == taskFailed {
			failed++
		}
	}

	if executed > 0 && failed == executed {
		return fmt.Errorf("fans group %s: all %d missions failed", rt.groupID, executed)
	}
	return nil
}

func (c *FansGroup) printTaskResults(results []taskResult) {
	if len(results) == 0 {
		c.cmd.Printf("\n  本轮无待执行任务\n")
		return
	}

	c.cmd.Printf("\n  任务结果:\n")

	for _, r := range results {
		line := fmt.Sprintf("    %s: %s", r.Title, r.Status.label())
		if r.Target > 0 {
			line += fmt.Sprintf(" (%d/%d)", r.Succeeded, r.Target)
		}

		if r.Reason != "" {
			line += " — " + r.Reason
		}

		c.cmd.Printf("%s\n", line)
	}
}

// runPlayMission 播放歌曲任务 (5.1.3), 经 weapi 上报播放日志故不依赖 eapi 客户端。
func (c *FansGroup) runPlayMission(ctx context.Context, w *weapi.Api, m *eapi.FansGroupMissionAllRespDataNormalData, rt *fansGroupRuntime) (taskResult, error) {
	remaining := missionRemaining(m.CurrentProgress, m.AllProgress)

	params, err := parseMissionParams(m.Button.Url, m.IconUi.TargetUrl)
	if err != nil {
		return failResult(m.Title, remaining, fmt.Sprintf("任务参数解析失败: %v", err)), nil
	}

	songIDs := mergeSongIDs(params)
	if len(songIDs) == 0 {
		return failResult(m.Title, remaining, "任务参数中无可用歌曲ID"), nil
	}

	rt.songIDs = append(rt.songIDs, songIDs...) // 供加速任务回退 (5.1.7)

	playIDs := toInt64SongIDs(songIDs)
	if len(playIDs) == 0 {
		return failResult(m.Title, remaining, "任务参数中无可用的数字歌曲ID"), nil
	}

	// 播放迭代之间 2~5s (D5)
	return c.runIterations(ctx, m.Title, remaining, 2*time.Second, 5*time.Second, func(int, int) error {
		return c.playOnce(ctx, w, playIDs[rand.Int64N(int64(len(playIDs)))])
	})
}

// playOnce 执行单次播放链路: 歌曲详情(可选) → startplay 上报 → 获取播放地址 →
// 限量拉取音频 → play 上报。链路内部步骤之间不插入 sleep (FR-04)。
// 失败返回 error (含 301 会话哨兵) 交由 runIterations 统一判定本轮失败打印、继续或熔断。
func (c *FansGroup) playOnce(ctx context.Context, w *weapi.Api, songID int64) error {
	// 获取歌名/时长/专辑信息, 属可选步骤: 失败仅记录, 不中断播放链路 (5.1.3)
	var song playSong

	resp, derr := w.SongDetail(ctx, &weapi.SongDetailReq{C: []weapi.SongDetailReqList{{Id: strconv.FormatInt(songID, 10)}}})

	switch {
	case derr != nil:
		c.l.Debugf("[fansgroup] song detail %d: %v", songID, derr)
	case resp.Code != 200 || len(resp.Songs) == 0:
		c.l.Debugf("[fansgroup] song detail %d: code=%d songs=%d", songID, resp.Code, len(resp.Songs))
	default:
		v := resp.Songs[0]
		song.name = v.Name
		song.duration = v.Dt / 1000
		song.albumID = v.Al.Id
	}

	// startplay 载荷对齐 api/weapi/feedback.go 样本注释 (4.3): id 为数字, content/mainsite 为字符串
	if err := c.reportLog(ctx, w, []map[string]any{{
		"action": "startplay",
		"json": map[string]any{
			"id":       songID,
			"type":     "song",
			"content":  "id=" + strconv.FormatInt(songID, 10),
			"mainsite": "1",
		},
	}}); err != nil {
		return fmt.Errorf("歌曲 %d(%s): startplay 上报失败: %w", songID, song.name, err)
	}

	player, err := w.SongPlayerV1(ctx, &weapi.SongPlayerV1Req{
		Ids:   types.IntsString{songID}, // 单曲, 不传 _uid 后缀
		Level: types.LevelStandard,      // 标准品质 128000
	})
	if err != nil {
		return fmt.Errorf("歌曲 %d(%s): 获取播放地址失败: %w", songID, song.name, err)
	}

	if err := bizErr(player.Code, false, player.Message, player.Msg); err != nil {
		return fmt.Errorf("歌曲 %d(%s): 获取播放地址失败: %w", songID, song.name, err)
	}

	if len(player.Data) == 0 {
		return fmt.Errorf("歌曲 %d(%s): 播放地址响应为空", songID, song.name)
	}
	// Data[0].Code 与外层业务 Code 分别判定: 404 表示歌曲下架变灰 (5.4)
	if d := player.Data[0]; d.Code != 200 || d.Url == "" {
		return fmt.Errorf("歌曲 %d(%s): 无可用播放地址(code=%d)", songID, song.name, d.Code)
	}

	if err := fetchMediaAudioSample(ctx, mediaPlain, c.root.Cfg.Network.Timeout, player.Data[0].Url, audioFetchLimit); err != nil {
		return fmt.Errorf("歌曲 %d(%s): 拉取音频失败: %w", songID, song.name, err)
	}

	// 上报时长 3~5 秒随机且不超过歌曲时长; 与实际拉取解耦 (FR-04)
	seconds := 3 + rand.Int64N(3)
	if song.duration > 0 && seconds > song.duration {
		seconds = song.duration
	}

	// 播放来源: 有专辑用 album/albumID, 否则按样本回退 toplist (11.1 Q4 待验证)
	source, sourceID := "toplist", ""
	if song.albumID > 0 {
		source, sourceID = "album", strconv.FormatInt(song.albumID, 10)
	}

	// 播放结束载荷 (4.3/11.1 Q4): id/time/wifi/download 为数字, sourceId/content 为字符串;
	// end=interrupt 表示播放中途切歌。
	if err := c.reportLog(ctx, w, []map[string]any{{
		"action": "play",
		"json": map[string]any{
			"type":     "song",
			"wifi":     0,
			"download": 0,
			"id":       songID,
			"time":     seconds,
			"end":      "interrupt",
			"source":   source,
			"sourceId": sourceID,
			"mainsite": "1",
			"content":  "id=" + strconv.FormatInt(songID, 10),
		},
	}}); err != nil {
		return fmt.Errorf("歌曲 %d(%s): play 上报失败: %w", songID, song.name, err)
	}

	c.cmd.Printf("    歌曲 %s(%d): 播放上报完成(%d秒,来源%s)\n", song.name, songID, seconds, source)
	return nil
}

func (c *FansGroup) reportLog(ctx context.Context, w *weapi.Api, logs []map[string]any) error {
	resp, err := w.WebLog(ctx, &weapi.WebLogReq{Logs: logs})
	if err != nil {
		return fmt.Errorf("weblog: %w", err)
	}

	if err := bizErr(resp.Code, false, resp.Message, resp.Msg); err != nil {
		return fmt.Errorf("weblog: %w", err)
	}
	return nil
}

// runShareMission 分享歌曲任务 (5.1.4): 仅做分享进度上报。
func (c *FansGroup) runShareMission(ctx context.Context, e *eapi.Api, m *eapi.FansGroupMissionAllRespDataNormalData) (taskResult, error) {
	remaining := missionRemaining(m.CurrentProgress, m.AllProgress)

	params, err := parseMissionParams(m.Button.Url, "")
	if err != nil {
		return failResult(m.Title, remaining, fmt.Sprintf("任务参数解析失败: %v", err)), nil
	}

	// 不猜测资源 ID (D8): 参数缺失直接失败
	resourceID := string(params.ActionCustomParams.ProgressParams.ResourceID)
	if resourceID == "" {
		return failResult(m.Title, remaining, "任务参数中无 resourceId"), nil
	}

	resourceType := string(params.ActionCustomParams.ProgressParams.ResourceType)
	if resourceType == "" {
		resourceType = "4" // 缺省按歌曲 (5.1.4)
	}

	// 分享迭代之间 2~5s (D5); Action/FansGroupId 由 wrapper 默认 (share / null)
	return c.runIterations(ctx, m.Title, remaining, 2*time.Second, 5*time.Second, func(_, ok int) error {
		resp, err := e.FansGroupMissionForwardProgress(ctx, &eapi.FansGroupMissionForwardProgressReq{
			ResourceId:   resourceID,
			ResourceType: resourceType,
		})
		if err != nil {
			return fmt.Errorf("分享上报失败: %w", err)
		}

		if err := bizErr(resp.Code, false, resp.Message, resp.Msg); err != nil {
			return fmt.Errorf("分享上报失败: %w", err)
		}

		c.cmd.Printf("    分享上报成功(%d/%d)\n", ok+1, remaining)
		return nil
	})
}

// runLikeMission 点赞乐迷笔记任务 (5.1.5), 前置获取推荐 Feed 作为点赞候选。
// 风控 250 仅止损当前点赞任务 (保留已成功的 ok 计数), 301 则返回会话哨兵触发全局熔断。
func (c *FansGroup) runLikeMission(ctx context.Context, e *eapi.Api, m *eapi.FansGroupMissionAllRespDataNormalData, rt *fansGroupRuntime) (taskResult, error) {
	remaining := missionRemaining(m.CurrentProgress, m.AllProgress)

	// FansGroupId 必须显式传入: wrapper 无默认值, 空串会导致帖子不按团过滤且点赞不计数 (SPEC 5.1.5)
	feed, feedErr := e.FansGroupFeedRecommend(ctx, &eapi.FansGroupFeedRecommendReq{
		FansGroupId: rt.groupID,
		Size:        strconv.Itoa(remaining + 5), // 覆盖剩余次数并留余量
		Cursor:      "0",
		ArtistSelf:  "0",
	})
	if feedErr != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return failResult(m.Title, remaining, fmt.Sprintf("获取推荐Feed中断: %v", ctxErr)), ctxErr
		}
		return failResult(m.Title, remaining, fmt.Sprintf("获取推荐Feed失败: %v", feedErr)), nil
	}

	if err := bizErr(feed.Code, false, feed.Message, feed.Msg); err != nil {
		r := failResult(m.Title, remaining, "获取推荐Feed失败: "+err.Error())

		if feed.Code == 250 {
			reason := "触发风控，未发起点赞"
			if msg := bizMsg(feed.Message, feed.Msg); msg != "" {
				reason += ": " + msg
			}

			r.Reason = reason
			return r, nil
		}

		if feed.Code == 301 {
			return r, fmt.Errorf("获取推荐Feed失败: %w", err)
		}
		return r, nil
	}

	// 过滤可点赞帖子: 仅 A_EV_2_ 动态笔记线程、未点赞、非本人帖子 (5.1.5)。
	// R_MLOG_ 视频笔记线程不在 /resource/like 支持的前缀内, 实测点它会返回 code=250「点赞异常」。
	posts := make([]eapi.FansGroupFeedRecommendRespDataRecords, 0, len(feed.Data.Records))

	for i := range feed.Data.Records {
		p := &feed.Data.Records[i]
		if strings.HasPrefix(p.ThreadId, "A_EV_2_") && !p.Info.Liked && p.User.UserId != c.uid {
			posts = append(posts, *p)
		}
	}

	if len(posts) == 0 {
		return skipResult(m.Title, "无可点赞帖子"), nil
	}

	// 可用帖子少于剩余次数是合法完成场景 (FR-06): 点完全部可用帖子即视为完成
	n := min(remaining, len(posts))

	var stopReason string

	// 点赞迭代之间 1~3s (D5)
	result, err := c.runIterations(ctx, m.Title, n, 1*time.Second, 3*time.Second, func(round, ok int) error {
		resp, err := e.ResourceLike(ctx, &eapi.ResourceLikeReq{
			ThreadId: posts[round].ThreadId,
			// appLogExt 携带乐迷团归属标记, JSON 结构待验证 (SPEC 11.1 Q3)。
			AppLogExt: fmt.Sprintf(`{"addRefer":{"resourceId":%q,"resourceType":"E"},"multiRefer":[],"fansGroupId":%q}`, rt.groupID, rt.groupID),
		})
		if err != nil {
			return fmt.Errorf("点赞帖子失败: %w", err)
		}

		if resp.Code == 250 {
			stopReason = "触发风控(code=250)，已停止剩余迭代"
			if m := bizMsg(resp.Message, resp.Msg); m != "" {
				stopReason += ": " + m
			}

			c.cmd.Printf("    点赞帖子失败: %s\n", stopReason)
			return errStopTaskIterations
		}

		if err := bizErr(resp.Code, false, resp.Message, resp.Msg); err != nil {
			return fmt.Errorf("点赞帖子失败: %w", err)
		}

		c.cmd.Printf("    点赞成功(%d/%d)\n", ok+1, n)
		return nil
	})
	if errors.Is(err, errStopTaskIterations) {
		result.Reason = stopReason
		return result, nil
	}

	if err != nil {
		return result, err
	}

	if result.Status == taskDone && len(posts) < remaining {
		c.cmd.Printf("    可用帖子(%d)少于剩余次数(%d),已全部点赞\n", len(posts), remaining)

		result.Reason = "可用帖子不足，已全部点赞"
	}
	return result, nil
}

// runNoteMission 发布图文笔记任务 (5.1.6)。
func (c *FansGroup) runNoteMission(ctx context.Context, e *eapi.Api, m *eapi.FansGroupMissionAllRespDataNormalData, rt *fansGroupRuntime) (taskResult, error) {
	// --image 非空时直接使用本地文件(校验已在 validate 完成); 否则下载乐迷团头像 (5.1.6)
	var (
		image   string
		cleanup func()
		prepErr error
	)

	switch {
	case c.opts.Image != "":
		image, cleanup = c.opts.Image, func() {}
	case rt.avatarURL == "":
		prepErr = errors.New("fans group has no avatar URL; specify --image")
	default:
		image, cleanup, prepErr = downloadMediaToTemp(ctx, mediaPlain, c.root.Cfg.Network.Timeout, rt.avatarURL, fansAvatarLimit, "ncmctl-fansgroup-*.img")
		if prepErr != nil {
			prepErr = fmt.Errorf("download avatar: %w", prepErr)
		}
	}

	remaining := missionRemaining(m.CurrentProgress, m.AllProgress)

	if prepErr != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return failResult(m.Title, remaining, fmt.Sprintf("准备图片中断: %v", ctxErr)), ctxErr
		}
		return failResult(m.Title, remaining, fmt.Sprintf("准备图片失败: %v", prepErr)), nil
	}

	defer cleanup()

	pics, err := e.EventUploadImage(ctx, image)
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return failResult(m.Title, remaining, fmt.Sprintf("上传图片中断: %v", ctxErr)), ctxErr
		}

		if biz, ok := errors.AsType[*eapi.BizError](err); ok {
			bErr := bizErr(biz.Code, false, biz.Message, biz.Msg)
			if biz.Code == 301 {
				return failResult(m.Title, remaining, "登录态失效中止"), fmt.Errorf("上传图片失败(%s): %w", biz.Op, bErr)
			}
			return failResult(m.Title, remaining, fmt.Sprintf("上传图片失败(%s): %v", biz.Op, bErr)), nil
		}
		return failResult(m.Title, remaining, fmt.Sprintf("上传图片失败: %v", err)), nil
	}

	// activityInfoList 的 id 来自详情接口 boardId, 不硬编码 (5.1.6)
	activityInfo, err := json.Marshal([]noteActivity{{
		ID:        rt.boardID,
		Type:      3,
		SubType:   11,
		Name:      rt.groupName,
		Selected:  true,
		CanChange: true,
	}})
	if err != nil {
		return failResult(m.Title, remaining, "构造活动信息失败: "+err.Error()), nil
	}

	// 发布失败时不删除、不重发 (AC-019); 发布迭代之间 2~5s (D5); 每次重新生成文案避免去重 (5.1.6)。
	return c.runIterations(ctx, m.Title, remaining, 2*time.Second, 5*time.Second, func(_, ok int) error {
		title, message := c.noteText(rt.groupName)

		resp, err := e.EventPublish(ctx, &eapi.EventPublishReq{
			Type:             "noresource",
			Title:            title,
			Msg:              message,
			Pics:             pics,
			ActivityInfoList: string(activityInfo),
		})
		if err != nil {
			return fmt.Errorf("发布笔记失败: %w", err)
		}

		if err := bizErr(resp.Code, false, resp.Message, resp.Msg); err != nil {
			return fmt.Errorf("发布笔记失败: %w", err)
		}

		if resp.Id > 0 {
			// 服务端去重命中已有动态时不产生新进度: 不计入 eventIDs 避免重复删除, 本轮记失败 (partial)
			if isDuplicateEventID(rt, resp.Id) {
				return fmt.Errorf("发布被服务端去重(动态ID %d 重复), 未产生新进度; 若使用 --message 固定文案请改为差异化内容", resp.Id)
			}

			c.cmd.Printf("    发布笔记成功: 动态ID %d(%d/%d)\n", resp.Id, ok+1, remaining)
			rt.eventIDs = append(rt.eventIDs, resp.Id) // 仅供 --delete 使用
		} else {
			c.cmd.Printf("    发布笔记成功但无有效动态ID(%d/%d)\n", ok+1, remaining)
		}
		return nil
	})
}

// isDuplicateEventID 判断动态ID是否已在本次执行链内发布过 (服务端内容去重的标志)。
// 仅对 id>0 且已存在于 rt.eventIDs 中者返回 true; id<=0 属"成功但无ID"分支, 不算去重。
func isDuplicateEventID(rt *fansGroupRuntime, id int64) bool {
	return id > 0 && slices.Contains(rt.eventIDs, id)
}

// noteText 生成笔记标题与正文: --title/--message 优先 (校验已在 validate 完成);
// 默认正文带随机元素, 每次调用编号不同, 避免同轮多次发布及连续多日内容相同被服务端去重 (5.1.6)。
func (c *FansGroup) noteText(groupName string) (string, string) {
	title := strings.TrimSpace(c.opts.Title)
	if title == "" {
		if groupName != "" {
			title = groupName + " | 今日乐迷团打卡"
		} else {
			title = "今日乐迷团打卡"
		}
	}

	message := strings.TrimSpace(c.opts.Message)
	if message == "" {
		// 内置默认正文带随机编号, 避免连续多日内容相同 (5.1.6)
		message = fmt.Sprintf("乐迷团今日打卡完成,今日份的好音乐已就位(No.%d)。", rand.Int64N(1_000_000_000))
	}
	return title, message
}

// runSpeedUpMission 今日加速任务 (5.1.7): 通过红心/取消红心完成收藏类加速。
// 副标题无法识别时同样按红心流程处理并输出原始副标题 (FR-08)。
func (c *FansGroup) runSpeedUpMission(ctx context.Context, w *weapi.Api, m *eapi.FansGroupMissionAllRespDataNormalData, rt *fansGroupRuntime) (taskResult, error) {
	var (
		songIDs   = speedUpSongIDs(m, rt.songIDs)
		likeIDs   = toInt64SongIDs(songIDs)
		remaining = missionRemaining(m.CurrentProgress, m.AllProgress)
	)

	if len(likeIDs) == 0 {
		// 不使用硬编码歌曲 (AC-022)
		return skipResult(m.Title, "无可用歌曲ID且无播放任务可回退"), nil
	}

	if !strings.Contains(m.Subtitle, "收藏") && !strings.Contains(m.Subtitle, "红心") {
		c.cmd.Printf("  [%s] 未知副标题 %q,按红心流程处理\n", m.Title, m.Subtitle)
	}

	// 首轮红心前按任务间隔等待 2~5s (D5): runIterations 首轮不 sleep, 避免与上一任务写请求背靠背连发
	if err := c.sleep(ctx, 2*time.Second, 5*time.Second); err != nil {
		return failResult(m.Title, remaining, "加速任务前等待中断: "+err.Error()), err
	}

	// 加速任务迭代之间 2~5s (D5)
	return c.runIterations(ctx, m.Title, remaining, 2*time.Second, 5*time.Second, func(int, int) error {
		return c.speedUpOnce(ctx, w, likeIDs[rand.Int64N(int64(len(likeIDs)))])
	})
}

// speedUpOnce 单轮红心流程: 归一化为未红心 → 红心计数 → 恢复原状, 不在账号遗留红心 (AC-021)。
// 任一步失败返回 error 交由 runIterations 统一处理 (普通失败本轮失败, 301/ctx 取消立即中止)。
func (c *FansGroup) speedUpOnce(ctx context.Context, w *weapi.Api, songID int64) error {
	if err := c.songLike(ctx, w, songID, false); err != nil {
		return fmt.Errorf("歌曲 %d: 归一化取消红心失败: %w", songID, err)
	}

	// 归一化→红心 1~3s (D5)
	if err := c.sleep(ctx, 1*time.Second, 3*time.Second); err != nil {
		return err
	}

	if err := c.songLike(ctx, w, songID, true); err != nil {
		return fmt.Errorf("歌曲 %d: 红心失败: %w", songID, err)
	}

	// 红心→取消恢复 3~10s (D5)
	if err := c.sleep(ctx, 3*time.Second, 10*time.Second); err != nil {
		return err
	}

	// AC-021 要求红心任务结束恢复原状: 此步失败会在账号遗留红心, 明确提示用户手工恢复。
	// 传输层已按 cfg.Retry 重试 (api/api.go), 应用层不再叠加重试。
	if err := c.songLike(ctx, w, songID, false); err != nil {
		return fmt.Errorf("歌曲 %d: 恢复取消红心失败 (账号将残留红心, 需手工取消): %w", songID, err)
	}

	c.cmd.Printf("    歌曲 %d: 红心加速完成\n", songID)
	return nil
}

// songLike 复用 weapi.SongLike (与云贝红心任务一致): 布尔 like、数字 trackId, 不发送 eapi 空 checkToken/多余 time;
// 非 200 输出 message/msg, 301 包装会话失效哨兵。
// TODO: 当前为加速红心临时复用 weapi.SongLike 并还原了 api/eapi/song.go 改动; 后续统一改回使用 eapi.SongLike
// (同步恢复 SongLikeResp 的 Message/Msg 字段及调用链 eapi 客户端传参), 并完善 checkToken 的真实获取与传入改造。
func (c *FansGroup) songLike(ctx context.Context, w *weapi.Api, songID int64, like bool) error {
	resp, err := w.SongLike(ctx, &weapi.SongLikeReq{
		TrackId: songID,
		Like:    like,
	})
	if err != nil {
		return fmt.Errorf("song like: %w", err)
	}

	if err := bizErr(resp.Code, false, resp.Message, resp.Msg); err != nil {
		return fmt.Errorf("song like: %w", err)
	}
	return nil
}

// deleteNotes 延时逐条删除本次发布的动态 (D2: 发布循环全部完成后统一删除)。
// 非 301 失败继续删除剩余项且不改变退出码; 301 立即停止后续 sleep 与删除并返回会话哨兵。
// 返回的 undeleted 为所有未确认删除成功的动态 ID (含当前失败与尚未尝试的)。
func (c *FansGroup) deleteNotes(ctx context.Context, e *eapi.Api, eventIDs []int64) ([]int64, error) {
	var undeleted []int64

	for i, eventID := range eventIDs {
		// 每条删除前 5~30s (D5)
		if err := c.sleep(ctx, 5*time.Second, 30*time.Second); err != nil {
			return append(undeleted, eventIDs[i:]...), err
		}

		resp, err := e.EventDelete(ctx, &eapi.EventDeleteReq{Id: eventID})
		if err != nil {
			if ctx.Err() != nil {
				return append(undeleted, eventIDs[i:]...), ctx.Err()
			}

			c.cmd.Printf("  删除动态 %d 失败: %v\n", eventID, err)
			undeleted = append(undeleted, eventID)
			continue
		}

		if err := bizErr(resp.Code, false, resp.Message, resp.Msg); err != nil {
			c.cmd.Printf("  删除动态 %d 失败: %v\n", eventID, err)

			if resp.Code == 301 {
				return append(undeleted, eventIDs[i:]...), fmt.Errorf("delete event %d: %w", eventID, err)
			}

			undeleted = append(undeleted, eventID)
			continue
		}

		c.cmd.Printf("  删除动态: 已删除(动态ID %d)\n", eventID)
	}
	return undeleted, nil
}

// printFinalProgress 尽力而为回显最终任务进度与剩余积分; 进度可能异步更新,
// 非 301 失败仅记录提示并返回 nil, 内层异常不展示空壳积分; 301 返回会话哨兵供全局熔断 (5.1.8)。
func (c *FansGroup) printFinalProgress(ctx context.Context, e *eapi.Api, gid string) error {
	final, err := e.FansGroupMissionAll(ctx, &eapi.FansGroupMissionAllReq{FansGroupId: gid})
	if err == nil {
		err = checkMissionAll(final)
	}

	if err != nil {
		if errors.Is(err, errFansGroupSessionExpired) {
			return fmt.Errorf("final progress: %w", err)
		}

		c.l.Warnf("[fansgroup] final progress: %v", err)
		c.cmd.Printf("  最终进度获取异常，已跳过展示（不影响已上报结果）: %v\n", err)
		return nil
	}

	n := final.Data.Normal

	c.cmd.Printf("  最终进度(可能存在异步延迟):\n")

	for i := range n.Data {
		v := &n.Data[i]
		c.cmd.Printf("    %s: 状态=%s 进度=%d/%d\n", v.Title, v.Status, v.CurrentProgress, v.AllProgress)
	}

	c.cmd.Printf("    剩余积分: %d\n", final.Data.RemainingIntegral)
	return nil
}

// fansGroupRuntime 保存单个乐迷团执行周期内的中间状态, 不持久化, 随命令结束丢弃 (3.2)。
type fansGroupRuntime struct {
	groupID   string   // 当前乐迷团 ID
	boardID   string   // 详情返回的 boardId, 发布笔记 activityInfoList 用
	groupName string   // 乐迷团名, activityInfoList.name 用
	avatarURL string   // 详情返回的头像 URL, 未指定 --image 时用
	songIDs   []string // normal 任务解析到的歌曲 ID, 加速任务回退用
	eventIDs  []int64  // 本次执行链内发布成功的动态 ID, --delete 用
	results   []taskResult
}

// taskResult 单个任务的最终结果, 团级聚合输入。
type taskResult struct {
	Title     string
	Status    taskStatus // done / partial / skipped / failed
	Succeeded int
	Target    int
	Reason    string
}

func failResult(title string, target int, reason string) taskResult {
	return taskResult{Title: title, Status: taskFailed, Target: target, Reason: reason}
}

func skipResult(title, reason string) taskResult {
	return taskResult{Title: title, Status: taskSkipped, Reason: reason}
}

type taskStatus string

const (
	taskDone    taskStatus = "done"
	taskPartial taskStatus = "partial"
	taskSkipped taskStatus = "skipped"
	taskFailed  taskStatus = "failed"
)

func (s taskStatus) label() string {
	switch s {
	case taskDone:
		return "成功"
	case taskPartial:
		return "部分成功"
	case taskSkipped:
		return "跳过"
	case taskFailed:
		return "失败"
	default:
		return string(s)
	}
}

// flexString 接收既可能是字符串也可能是数字的 JSON 值: 服务端在同一批参数里混用两种类型
// (实测分享任务 progressParams 的 resourceId 为字符串而 resourceType 为数字, songId 亦为数字)。
// null 视为空值; 对象与数组等非标量直接报错, 避免静默吞掉类型错误。
type flexString string

func (f *flexString) UnmarshalJSON(data []byte) error {
	switch {
	case len(data) == 0:
		return errors.New("flexString: empty JSON value")
	case string(data) == "null":
		*f = ""
	case data[0] == '"': // 字符串: 走标准解码以还原转义序列
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}

		*f = flexString(s)
	case data[0] == '-' || (data[0] >= '0' && data[0] <= '9'): // 数字: 按字面量保留
		*f = flexString(data)
	default:
		return fmt.Errorf("flexString: unsupported JSON value %s", data)
	}
	return nil
}

// missionButtonParams 是任务 button.url / iconUi.targetUrl 携带的参数 JSON 的结构化表示。
// 字段均为可选: 不同任务类型只填充其中的子集, 解析后按非空原则取值 (D8, 禁止正则兜底)。
// ID 与类型字段统一用 flexString, 兼容服务端字符串/数字混发。
type missionButtonParams struct {
	SongID   flexString   `json:"songId"`
	SongIDs  []flexString `json:"songIds"`
	TrackID  flexString   `json:"trackId"`
	TrackIDs []flexString `json:"trackIds"`

	// ActionMnbParams 是 mnb(客户端播放器动作) 任务参数内的嵌套结构。
	// 实测播放任务的 songIds 仅存在于此嵌套层 (button.url 形如
	// {"actionType":"mnb","actionMnbName":"nm.play.playSongs",
	//  "actionMnbParams":{"songIds":[...],"songIndex":0,...}}), 顶层 songId 为空。
	ActionMnbParams struct {
		SongID  flexString   `json:"songId"`
		SongIDs []flexString `json:"songIds"`
		// 服务端同层也可能携带 trackId(s), 一并解析以防后续任务复用同一结构。
		TrackID  flexString   `json:"trackId"`
		TrackIDs []flexString `json:"trackIds"`
	} `json:"actionMnbParams"`

	ActionCustomParams struct {
		ProgressParams struct {
			ResourceID   flexString `json:"resourceId"`
			ResourceType flexString `json:"resourceType"`
		} `json:"progressParams"`
	} `json:"actionCustomParams"`
}

// noteActivity 发布笔记 activityInfoList 的单条活动信息,
// 格式对齐 api/eapi/event.go EventPublishReq.ActivityInfoList 注释。
type noteActivity struct {
	ID        string `json:"id"`
	Type      int    `json:"type"`
	SubType   int    `json:"subType"`
	Name      string `json:"name"`
	Selected  bool   `json:"selected"`
	CanChange bool   `json:"canChange"`
}

// playSong 播放链路用到的歌曲概要信息。
type playSong struct {
	name     string
	duration int64 // 歌曲时长(秒), 0 表示未知
	albumID  int64
}

// missionCompleted 以服务端进度为唯一事实源判定任务是否已完成 (FR-02/FR-03),
// 客户端不推算自然日。
func missionCompleted(status string, current, all int) bool {
	return status == "COMPLETED" || (all > 0 && current >= all)
}

// missionRemaining 计算剩余执行次数; 服务端进度异常 (<=0) 时按 1 次处理 (PRD FR-03 规则 5)。
func missionRemaining(current, all int) int {
	if n := all - current; n > 0 {
		return n
	}
	return 1
}

// parseMissionParams 结构化解析任务参数 JSON (D8): primary 为空时回退 fallback
// (播放任务的 IconUi.TargetUrl); 失败即报错, 错误信息携带原文片段, 不做正则兜底。
func parseMissionParams(primary, fallback string) (*missionButtonParams, error) {
	raw := strings.TrimSpace(primary)
	if raw == "" {
		raw = strings.TrimSpace(fallback)
	}

	if raw == "" {
		return nil, errors.New("mission params is empty")
	}

	var p missionButtonParams
	if err := json.Unmarshal([]byte(raw), &p); err != nil {
		return nil, fmt.Errorf("unmarshal mission params: %w (raw: %.200s)", err, raw)
	}
	return &p, nil
}

// toInt64SongIDs 将数字字符串歌曲 ID 转为 int64, 跳过转换失败与非正数项
// (负数 ID 不应进入播放/红心链路)。
func toInt64SongIDs(ids []string) []int64 {
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if v, err := strconv.ParseInt(id, 10, 64); err == nil && v > 0 {
			out = append(out, v)
		}
	}
	return out
}

// mergeSongIDs 非空合并任务参数中的歌曲 ID (5.1.3)。
// 合并顺序: 顶层 SongIDs→SongID→TrackIDs→TrackID → 嵌套(actionMnbParams) SongIDs→SongID→TrackIDs→TrackID。
// 顶层优先是因为分享/红心任务把 ID 放在顶层, 播放任务仅嵌套层有值、顶层为空;
// 二者互斥, 顺序不影响实际取值, 仅作稳定约定。
// null 与空值项直接丢弃, 避免空串流入播放与红心链路。
func mergeSongIDs(p *missionButtonParams) []string {
	capHint := 0
	for _, n := range [...]int{
		len(p.SongIDs),
		len(p.TrackIDs),
		len(p.ActionMnbParams.SongIDs),
		len(p.ActionMnbParams.TrackIDs),
		4,
	} {
		if n > math.MaxInt-capHint {
			capHint = math.MaxInt
			break
		}

		capHint += n
	}

	ids := make([]string, 0, capHint)

	appendIDs := func(list ...flexString) {
		for _, id := range list {
			if id != "" {
				ids = append(ids, string(id))
			}
		}
	}

	appendIDs(p.SongIDs...)
	appendIDs(p.SongID)
	appendIDs(p.TrackIDs...)
	appendIDs(p.TrackID)
	appendIDs(p.ActionMnbParams.SongIDs...)
	appendIDs(p.ActionMnbParams.SongID)
	appendIDs(p.ActionMnbParams.TrackIDs...)
	appendIDs(p.ActionMnbParams.TrackID)
	return ids
}

// songIDsFromJSON 解析 JSON 原文中的歌曲 ID; 解析失败或为空返回 nil。
func songIDsFromJSON(raw string) []string {
	p, err := parseMissionParams(raw, "")
	if err != nil {
		return nil
	}
	return mergeSongIDs(p)
}

// speedUpSongIDs 解析加速任务歌曲 ID: 依次尝试 Button.Url / LogInfo / MissionDetail 中的
// JSON (5.1.7); 单个来源解析失败按空处理并继续尝试, 全部为空时回退到 normal 播放任务
// 累积的歌曲 ID, 仍为空则跳过 (AC-022), 不使用硬编码歌曲。
func speedUpSongIDs(m *eapi.FansGroupMissionAllRespDataNormalData, fallback []string) []string {
	for _, raw := range []string{m.Button.Url, m.LogInfo} {
		if ids := songIDsFromJSON(raw); len(ids) > 0 {
			return ids
		}
	}

	// MissionDetail 是已反序列化的 any, 可能是 JSON 字符串或对象, 统一转 JSON 再解析
	switch v := m.MissionDetail.(type) {
	case string:
		if ids := songIDsFromJSON(v); len(ids) > 0 {
			return ids
		}
	case map[string]any:
		if data, err := json.Marshal(v); err == nil {
			if ids := songIDsFromJSON(string(data)); len(ids) > 0 {
				return ids
			}
		}
	}
	return fallback
}

// runIterations 任务迭代统一脚手架 (5.1.2/5.3): 轮间在 [gapMin, gapMax] 内随机等待。
// action 返回 nil 记本轮成功; 返回普通 error 打印原因并继续下一轮;
// 返回 errFansGroupSessionExpired (301) 或 errStopTaskIterations (250 止损) 时立即停止剩余轮次并向上返回该 error。
// 无论何种退出路径, 返回的 taskResult 均携带已累计的成功次数与聚合状态。
func (c *FansGroup) runIterations(ctx context.Context, title string, total int, gapMin, gapMax time.Duration, action func(round, ok int) error) (taskResult, error) {
	var ok int

	result := func() taskResult {
		// 聚合状态 (5.3): 全部成功 done, 部分成功 partial, 全部失败 failed
		status := taskFailed

		switch {
		case ok == total:
			status = taskDone
		case ok > 0:
			status = taskPartial
		}
		return taskResult{Title: title, Status: status, Succeeded: ok, Target: total}
	}

	for i := range total {
		if err := ctx.Err(); err != nil {
			return result(), err
		}

		if i > 0 {
			if err := c.sleep(ctx, gapMin, gapMax); err != nil {
				return result(), err
			}
		}

		err := action(i, ok)
		if err == nil {
			ok++
			continue
		}

		if ctxErr := ctx.Err(); ctxErr != nil {
			return result(), ctxErr
		}

		if errors.Is(err, errStopTaskIterations) {
			return result(), err
		}

		c.cmd.Printf("    %v\n", err)

		if errors.Is(err, errFansGroupSessionExpired) {
			return result(), err
		}
	}
	return result(), nil
}

func fansGroupLoggedIn(u *weapi.GetUserInfoResp) bool {
	return u != nil && u.Code == 200 && u.Profile != nil && u.Profile.UserId > 0
}

// bizMsg 取 message/msg 中首个非空文案; bizErr 在非 200 或 error=true 时构造业务错误,
// 301 包装 errFansGroupSessionExpired (errors.Is 可判) 且不丢失 msg/message 原文。
func bizMsg(message, msg string) string {
	if s := strings.TrimSpace(message); s != "" {
		return s
	}
	return strings.TrimSpace(msg)
}

func bizErr[T ~int | ~int64](code T, errFlag bool, message, msg string) error {
	if code == 200 && !errFlag {
		return nil
	}

	m := bizMsg(message, msg)

	s := fmt.Sprintf("code=%d message=%q", code, m)
	if errFlag {
		s = "error=true " + s
	}

	switch {
	case code == 301:
		return fmt.Errorf("%s: %w", s, errFansGroupSessionExpired)
	case code == 250:
		return errors.New(s + "（触发风控/操作受限）")
	case m == "":
		return errors.New(s + "（服务端未返回错误说明）")
	default:
		return errors.New(s)
	}
}

// checkMissionAll 校验 mission/all 外层 code 与内层 Normal/Originality 包裹状态。
func checkMissionAll(resp *eapi.FansGroupMissionAllResp) error {
	if err := bizErr(resp.Code, false, resp.Message, resp.Msg); err != nil {
		return err
	}

	n := resp.Data.Normal
	if err := checkInnerWrap("normal", n.Success, n.Code, n.Message); err != nil {
		return err
	}

	o := resp.Data.Originality
	if o.Data.Title != "" || o.Code != nil || hasInnerMessage(o.Message) {
		return checkInnerWrap("originality", o.Success, o.Code, o.Message)
	}
	return nil
}

func hasInnerMessage(msg any) bool {
	s, ok := msg.(string)
	return ok && strings.TrimSpace(s) != ""
}

// checkInnerWrap 内层健康值为 success:true 且 code 为 null/200; 内层 code=301 同样视为会话失效。
func checkInnerWrap(name string, success bool, code, msg any) error {
	// encoding/json 解码到 any 的 JSON 数字固定为 float64, null 解码为 nil (此时 inner 为 0)。
	inner, _ := code.(float64)
	if int(inner) == 301 {
		s, _ := msg.(string)
		return fmt.Errorf("%s inner: %w", name, bizErr(301, false, s, ""))
	}

	if !success || (code != nil && inner != 200) {
		return fmt.Errorf("%s 内层状态异常: success=%t code=%v message=%v", name, success, code, msg)
	}
	return nil
}

// isNumericString 判断 s 是否为非空纯 ASCII 数字字符串 (AC-006)。
func isNumericString(s string) bool {
	return s != "" && !strings.ContainsFunc(s, func(r rune) bool { return r < '0' || r > '9' })
}
