// Copyright (c) 2026 chaunsin
// SPDX-License-Identifier: MIT

package ncmctl

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/chaunsin/netease-cloud-music/api"
	"github.com/chaunsin/netease-cloud-music/api/eapi"
	"github.com/chaunsin/netease-cloud-music/api/weapi"
	ncmcookie "github.com/chaunsin/netease-cloud-music/pkg/cookie"
	"github.com/chaunsin/netease-cloud-music/pkg/log"
)

// fansgroup_test.go 覆盖 SPEC 9.1/9.2/9.3 中可离线验证的部分:
// 纯函数黄金向量、校验分支、聚合退出码与 task 选择器。
// 依赖真实账号的编排验证 (live) 需 NCMCTL_RUN_LIVE_TESTS=1 且不在本文件范围。

func TestParseMissionParamsPlay(t *testing.T) {
	// 播放任务黄金向量: songIds 数组 + 单值字段, 合并顺序 SongIDs→SongID→TrackIDs→TrackID
	p, err := parseMissionParams(`{"songIds":["111","222"],"songId":"333"}`, "")
	require.NoError(t, err)
	assert.Equal(t, []string{"111", "222", "333"}, mergeSongIDs(p))

	// primary 为空时回退 fallback (播放任务的 IconUi.TargetUrl)
	p, err = parseMissionParams("", `{"trackIds":["444"],"trackId":"555"}`)
	require.NoError(t, err)
	assert.Equal(t, []string{"444", "555"}, mergeSongIDs(p))

	// primary 优先于 fallback
	p, err = parseMissionParams(`{"songId":"1"}`, `{"songId":"2"}`)
	require.NoError(t, err)
	assert.Equal(t, []string{"1"}, mergeSongIDs(p))

	// 数字形态: songId/songIds 均可为 number
	p, err = parseMissionParams(`{"songIds":[111,222],"songId":333}`, "")
	require.NoError(t, err)
	assert.Equal(t, []string{"111", "222", "333"}, mergeSongIDs(p))

	// 线上真实播放任务载荷 (2026-09-04 日志解密原文): songIds 嵌套在 actionMnbParams 内,
	// 顶层 songId 为空。修复前该载荷 mergeSongIDs 返回空, 触发 runPlayMission 提前
	// taskFailed("任务参数中无可用歌曲ID"), playOnce 从未执行。
	realPlay := `{"actionType":"mnb","actionMnbName":"nm.play.playSongs",` +
		`"actionMnbParams":{"songIndex":0,"songIds":[3372978601,3357688069],` +
		`"playParams":{"playerType":"music","showUI":"true"}}}`
	p, err = parseMissionParams(realPlay, "")
	require.NoError(t, err)
	assert.Equal(t, []string{"3372978601", "3357688069"}, mergeSongIDs(p))

	// 顶层 + 嵌套混合: 顶层优先于嵌套
	mixed := `{"songIds":["11"],"actionMnbParams":{"songIds":["22","33"]}}`
	p, err = parseMissionParams(mixed, "")
	require.NoError(t, err)
	assert.Equal(t, []string{"11", "22", "33"}, mergeSongIDs(p))
}

func TestMergeSongIDsNested(t *testing.T) {
	// 嵌套为空时退化为纯顶层行为
	p, err := parseMissionParams(`{"songId":"1","songIds":["2"]}`, "")
	require.NoError(t, err)
	assert.Equal(t, []string{"2", "1"}, mergeSongIDs(p))

	// 仅嵌套有值 (播放任务真实情形), 数字/字符串混发
	p, err = parseMissionParams(`{"actionMnbParams":{"songIds":[111,"222"],"songId":333}}`, "")
	require.NoError(t, err)
	assert.Equal(t, []string{"111", "222", "333"}, mergeSongIDs(p))

	// 嵌套 trackId(s) 也并入
	p, err = parseMissionParams(`{"actionMnbParams":{"trackIds":["9"],"trackId":"8"}}`, "")
	require.NoError(t, err)
	assert.Equal(t, []string{"9", "8"}, mergeSongIDs(p))

	// 嵌套内 null 项丢弃
	p, err = parseMissionParams(`{"actionMnbParams":{"songIds":["1",null],"songId":null}}`, "")
	require.NoError(t, err)
	assert.Equal(t, []string{"1"}, mergeSongIDs(p))

	// 顶层与嵌套都为空
	p, err = parseMissionParams(`{"actionMnbParams":{}}`, "")
	require.NoError(t, err)
	assert.Empty(t, mergeSongIDs(p))
}

func TestIsDuplicateEventID(t *testing.T) {
	rt := &fansGroupRuntime{eventIDs: []int64{37891477077}}
	assert.True(t, isDuplicateEventID(rt, 37891477077))         // 已存在 → 服务端去重
	assert.False(t, isDuplicateEventID(rt, 37891477078))        // 新动态ID
	assert.False(t, isDuplicateEventID(rt, 0))                  // id<=0 属"成功但无ID"分支
	assert.False(t, isDuplicateEventID(rt, -1))                 // 负数同理
	assert.False(t, isDuplicateEventID(&fansGroupRuntime{}, 1)) // 空执行链
}

func TestParseMissionParamsShare(t *testing.T) {
	// 分享任务黄金向量: actionCustomParams.progressParams
	p, err := parseMissionParams(`{"actionCustomParams":{"progressParams":{"resourceId":"666","resourceType":"4"}}}`, "")
	require.NoError(t, err)
	assert.Equal(t, "666", string(p.ActionCustomParams.ProgressParams.ResourceID))
	assert.Equal(t, "4", string(p.ActionCustomParams.ProgressParams.ResourceType))

	// 线上真实载荷: resourceId 为字符串, resourceType 与 songId 为数字, fansGroupId 为 null。
	// 三者混发曾让 resourceType 声明为 string 时整个任务解析失败。
	raw := `{"actionType":"custom","actionCustomName":"SHARE_SONG_EVENT","actionCustomParams":` +
		`{"progressParams":{"resourceId":"3357361025","resourceType":4,"action":"share","fansGroupId":null}},` +
		`"songId":3357361025}`
	p, err = parseMissionParams(raw, "")
	require.NoError(t, err)
	assert.Equal(t, "3357361025", string(p.ActionCustomParams.ProgressParams.ResourceID))
	assert.Equal(t, "4", string(p.ActionCustomParams.ProgressParams.ResourceType))
	assert.Equal(t, []string{"3357361025"}, mergeSongIDs(p))
}

func TestFlexString(t *testing.T) {
	// 字符串 / 数字 / null 均可落到 flexString, 非标量快速失败
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{`"123"`, "123"},
		{`123`, "123"},
		{`0`, "0"},
		{`-1`, "-1"},
		{`"a\"b"`, `a"b`}, // 转义序列需还原
		{`null`, ""},
		{`"null"`, "null"}, // 字符串 "null" 不应被当成 null
	} {
		var v flexString
		require.NoError(t, json.Unmarshal([]byte(tc.raw), &v), "raw=%s", tc.raw)
		assert.Equal(t, tc.want, string(v), "raw=%s", tc.raw)
	}

	for _, raw := range []string{`{"a":1}`, `[1]`, `true`} {
		var v flexString
		require.Error(t, json.Unmarshal([]byte(raw), &v), "raw=%s", raw)
	}

	// 数组元素同样逐项生效
	var ids []flexString
	require.NoError(t, json.Unmarshal([]byte(`["a",1,null]`), &ids))
	assert.Equal(t, []flexString{"a", "1", ""}, ids)
}

func TestParseMissionParamsEdgeCases(t *testing.T) {
	// 字段全空: 解析成功但取值为空
	p, err := parseMissionParams("{}", "")
	require.NoError(t, err)
	assert.Empty(t, mergeSongIDs(p))
	assert.Empty(t, p.ActionCustomParams.ProgressParams.ResourceID)

	// 双空输入
	_, err = parseMissionParams("  ", "")
	require.ErrorContains(t, err, "empty")

	// 畸形 JSON: 错误信息包含原文片段, 不做正则兜底 (D8)
	_, err = parseMissionParams(`{"songIds":oops}`, "")
	require.ErrorContains(t, err, "oops")
	require.ErrorContains(t, err, "songIds")

	// 非标量值: 报错而非静默接受 (数字/字符串/null 之外的类型不兜底)
	_, err = parseMissionParams(`{"songId":{"nested":1}}`, "")
	require.ErrorContains(t, err, "flexString")

	// 数组内字符串与数字混发
	p, err = parseMissionParams(`{"songIds":["1",2,null]}`, "")
	require.NoError(t, err)
	assert.Equal(t, []string{"1", "2"}, mergeSongIDs(p))
}

func TestSpeedUpSongIDs(t *testing.T) {
	var m eapi.FansGroupMissionAllRespDataNormalData

	m.Button.Url = `{"songId":"111"}`
	assert.Equal(t, []string{"111"}, speedUpSongIDs(&m, nil))

	m.Button.Url = ""
	m.LogInfo = `{"trackIds":["222"]}`
	assert.Equal(t, []string{"222"}, speedUpSongIDs(&m, nil))

	m.LogInfo = ""
	m.MissionDetail = map[string]any{"songIds": []any{"333"}}
	assert.Equal(t, []string{"333"}, speedUpSongIDs(&m, nil))

	m.MissionDetail = `{"songId":"444"}`
	assert.Equal(t, []string{"444"}, speedUpSongIDs(&m, nil))

	// 各来源解析失败时回退 normal 播放任务累积的歌曲 ID (5.1.7)
	m.MissionDetail = nil
	m.LogInfo = "{bad"
	assert.Equal(t, []string{"555"}, speedUpSongIDs(&m, []string{"555"}))

	// 全空且无回退 → 空 (AC-022: 跳过而非硬编码)
	empty := eapi.FansGroupMissionAllRespDataNormalData{}
	assert.Empty(t, speedUpSongIDs(&empty, nil))
}

func TestMissionCompletedAndRemaining(t *testing.T) {
	// 完成判定以服务端为准 (FR-02/FR-03)
	assert.True(t, missionCompleted("COMPLETED", 0, 3))
	assert.True(t, missionCompleted("PROCESSING", 3, 3))
	assert.False(t, missionCompleted("INIT", 1, 3))
	assert.False(t, missionCompleted("PROCESSING", 2, 0)) // all==0 时只看状态

	// 剩余次数 = AllProgress - CurrentProgress, <=0 时按 1 次处理
	assert.Equal(t, 2, missionRemaining(1, 3))
	assert.Equal(t, 1, missionRemaining(0, 0))
	assert.Equal(t, 1, missionRemaining(3, 3))
}

func TestFansGroupNoteText(t *testing.T) {
	c := NewFansGroup(&Root{}, nil)

	title, message := c.noteText("周杰伦")
	assert.Equal(t, "周杰伦 | 今日乐迷团打卡", title)

	// 内置默认正文: 长度 >=10 Unicode 字符且带随机编号 (两次不相等)
	assert.GreaterOrEqual(t, len([]rune(message)), 10)
	assert.NotEqual(t, message, func() string { _, m := c.noteText("周杰伦"); return m }())

	title, _ = c.noteText("")
	assert.Equal(t, "今日乐迷团打卡", title)

	// --title/--message 优先 (TrimSpace 后)
	c.opts.Title = "  自定义标题  "
	c.opts.Message = "自定义正文内容"
	title, message = c.noteText("周杰伦")
	assert.Equal(t, "自定义标题", title)
	assert.Equal(t, "自定义正文内容", message)
}

func TestRunIterations(t *testing.T) {
	c := NewFansGroup(&Root{}, nil)

	var sleeps int

	c.sleep = func(context.Context, time.Duration, ...time.Duration) error { sleeps++; return nil }

	// 全部成功 → done
	r, err := c.runIterations(context.Background(), "t", 3, 0, 0, func(int, int) error { return nil })
	require.NoError(t, err)
	assert.Equal(t, taskResult{Title: "t", Status: taskDone, Succeeded: 3, Target: 3}, r)

	// 普通失败 (非哨兵 error) → 打印原因后继续下一轮, round 下标与累计成功数按预期传入
	var rounds []int

	r, err = c.runIterations(context.Background(), "t", 3, 0, 0, func(round, ok int) error {
		rounds = append(rounds, round*10+ok)
		if round == 1 {
			return errors.New("round failed")
		}
		return nil
	})
	require.NoError(t, err)
	assert.Equal(t, taskPartial, r.Status)
	assert.Equal(t, 2, r.Succeeded)
	assert.Equal(t, []int{0, 11, 21}, rounds)

	// 全部失败 → failed
	r, err = c.runIterations(context.Background(), "t", 2, 0, 0, func(int, int) error { return errors.New("fail") })
	require.NoError(t, err)
	assert.Equal(t, taskFailed, r.Status)

	// errStopTaskIterations (如 250 风控止损) → 带出已累计结果与哨兵 error, 不再执行剩余 sleep
	sleeps = 0
	r, err = c.runIterations(context.Background(), "t", 5, time.Second, time.Second, func(round, _ int) error {
		if round == 1 {
			return errStopTaskIterations
		}
		return nil
	})
	require.ErrorIs(t, err, errStopTaskIterations)
	assert.Equal(t, taskPartial, r.Status)
	assert.Equal(t, 1, r.Succeeded)
	assert.Equal(t, 5, r.Target)
	assert.Equal(t, 1, sleeps, "止损后不再执行剩余轮间 sleep")

	// 301 会话失效 → 带出已累计部分进度与 error 供上层全局熔断
	r, err = c.runIterations(context.Background(), "t", 5, 0, 0, func(round, _ int) error {
		if round == 1 {
			return bizErr(301, false, "需要登录", "")
		}
		return nil
	})
	require.ErrorIs(t, err, errFansGroupSessionExpired)
	assert.Equal(t, 1, r.Succeeded)
	assert.Equal(t, taskPartial, r.Status)

	// ctx 取消 → 透传 ctx.Err() 立即中止, 保留中止前成功计数
	ctx, cancel := context.WithCancel(context.Background())
	r, err = c.runIterations(ctx, "t", 5, 0, 0, func(round, _ int) error {
		if round == 1 {
			cancel()
		}
		return nil
	})
	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 2, r.Succeeded)
}

func TestFetchAudioSampleInvalidLimit(t *testing.T) {
	// limit<=0 直接 fail-fast, 不发起请求 (否则会构造非法 Range 头 bytes=0--1)
	err := fetchMediaAudioSample(context.Background(), mediaPlain, time.Second, "http://127.0.0.1:1/a.mp3", 0)
	require.ErrorContains(t, err, "limit must be positive")
}

func TestFansGroupValidate(t *testing.T) {
	c := NewFansGroup(&Root{}, nil)

	// 未指定 --group-id 时合法: 执行阶段自动列出当前账号已加入的乐迷团
	assert.Empty(t, c.opts.GroupID)
	require.NoError(t, c.validate())

	// --group-id 必须为非空纯数字 (AC-006)
	c.opts.GroupID = []string{"abc"}
	require.ErrorContains(t, c.validate(), "numeric")
	c.opts.GroupID = []string{"123", ""}
	require.ErrorContains(t, c.validate(), "numeric")
	c.opts.GroupID = []string{"123"}

	// status 与写 flag 互斥 (AC-004)
	c.status = true
	c.opts.Delete = true
	require.ErrorContains(t, c.validate(), "read-only")
	c.opts.Delete = false
	c.opts.Title = "x"
	require.ErrorContains(t, c.validate(), "read-only")
	c.opts.Title = ""
	c.opts.Message = "x"
	require.ErrorContains(t, c.validate(), "read-only")
	c.opts.Message = ""
	c.opts.Image = "whatever.png"
	require.ErrorContains(t, c.validate(), "read-only")
	c.opts.Image = ""

	// status 与 --group-id 兼容 (AC-005)
	require.NoError(t, c.validate())

	// 任务模式: --title TrimSpace 后非空
	c.status = false
	c.opts.Title = "   "
	require.ErrorContains(t, c.validate(), "title")
	c.opts.Title = ""

	// --message TrimSpace 后 >=10 Unicode 字符
	c.opts.Message = "一二三四五六七八九"
	require.ErrorContains(t, c.validate(), "10 Unicode")
	c.opts.Message = "一二三四五六七八九十"
	require.NoError(t, c.validate())
	c.opts.Message = ""

	// --image 非符号链接、非空常规文件
	dir := t.TempDir()
	target := filepath.Join(dir, "real.img")
	require.NoError(t, os.WriteFile(target, []byte("x"), 0o600))

	link := filepath.Join(dir, "link.img")
	require.NoError(t, os.Symlink(target, link))
	c.opts.Image = link
	require.ErrorContains(t, c.validate(), "symlink")
	c.opts.Image = filepath.Join(dir, "empty.img")
	require.NoError(t, os.WriteFile(c.opts.Image, nil, 0o600))
	require.Error(t, c.validate())
	c.opts.Image = target
	require.NoError(t, c.validate())
}

func TestFansGroupResolveGroupIDsExplicit(t *testing.T) {
	c := NewFansGroup(&Root{}, nil)
	c.opts.GroupID = []string{"123", "456"}

	// 显式 group-id 时直接使用, 不调用自动发现接口 (e=nil 不会被访问)
	ids, err := c.resolveGroupIDs(context.Background(), nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"123", "456"}, ids)
}

func TestTaskSelectionFansGroup(t *testing.T) {
	c := NewTask(&Root{}, nil)

	// 空选择报错信息含 --fansgroup (AC-027)
	_, err := c.taskSelection()
	require.ErrorContains(t, err, "--fansgroup")

	// --fansgroup 单选 (AC-024)
	c.opts.FansGroup = true
	sel, err := c.taskSelection()
	require.NoError(t, err)
	assert.True(t, sel.FansGroup)
	assert.False(t, sel.SignIn)
	assert.False(t, sel.SongShare)

	// --runAll 六项全选 (AC-026)
	c.opts.RunAll = true
	sel, err = c.taskSelection()
	require.NoError(t, err)
	assert.True(t, sel.SignIn && sel.YunBei && sel.Partner && sel.Scrobble && sel.SongShare && sel.FansGroup)
}

func TestTaskValidateFansGroup(t *testing.T) {
	c := NewTask(&Root{}, nil)
	c.opts.FansGroup = true

	// 非法 --fansgroup.cron 在启动 cron 前失败 (AC-028)
	c.opts.FansGroupOptsCrontab = "not-a-cron"
	require.ErrorContains(t, c.validate(), "ParseStandard")

	// 合法 cron + 非法 group-id
	c.opts.FansGroupOptsCrontab = "30 10 * * *"
	c.opts.GroupID = []string{"abc"}
	require.ErrorContains(t, c.validate(), "numeric")

	// 全部合法
	c.opts.GroupID = []string{"1872529203038486609"}
	require.NoError(t, c.validate())

	// 未指定 --fansgroup.group-id 时合法: 每次任务执行时自动列出已加入的乐迷团
	c.opts.GroupID = nil
	require.NoError(t, c.validate())
}

func TestIsNumericString(t *testing.T) {
	assert.True(t, isNumericString("1872529203038486609"))
	assert.False(t, isNumericString(""))
	assert.False(t, isNumericString("12a"))
	assert.False(t, isNumericString("-1"))
	assert.False(t, isNumericString(" 1"))
}

func TestToInt64SongIDs(t *testing.T) {
	assert.Equal(t, []int64{1, 2}, toInt64SongIDs([]string{"1", "2"}))
	assert.Empty(t, toInt64SongIDs([]string{"abc", ""}))
	assert.Empty(t, toInt64SongIDs(nil))

	// 非正数 ID 跳过, 不进入播放/红心链路
	assert.Equal(t, []int64{7}, toInt64SongIDs([]string{"-5", "7"}))
	assert.Empty(t, toInt64SongIDs([]string{"-5", "0"}))
}

// ---------------------------------------------------------------------------
// 以下为离线编排与熔断测试: 通过 fake RoundTripper 按 URL 分发响应, 不发起真实网络请求、不真睡。
// ---------------------------------------------------------------------------

const (
	fgDetailPath  = "/eapi/social/fansgroup/bff/detail/get"
	fgMemberPath  = "/eapi/social/fansgroup/bff/user/group/detail/get"
	fgGroupsPath  = "/eapi/social/fansgroup/bff/user/groups/get"
	fgMissionPath = "/eapi/fans/group/mission/all"
	fgFeedPath    = "/eapi/fans/group/feed/recommend/get"
	fgLikePath    = "/eapi/resource/like"
	fgSharePath   = "/eapi/fans/group/mission/forward/progress"
	fgSongLike    = "/weapi/song/like"
	fgPublishPath = "/eapi/note/share/friends/resource"
	fgDeletePath  = "/eapi/event/delete"
	fgUserInfo    = "/weapi/w/nuser/account/get"
)

func TestFansGroupBizErrorAndInnerHelpers(t *testing.T) {
	require.NoError(t, bizErr(200, false, "", ""))

	// message 为空或纯空白时回退 msg; 301 包装会话哨兵且保留文案
	err := bizErr(301, false, " ", "需要登录")
	require.ErrorIs(t, err, errFansGroupSessionExpired)
	assert.Contains(t, err.Error(), `message="需要登录"`)

	err = bizErr(301, false, "need login", "备用")
	require.ErrorIs(t, err, errFansGroupSessionExpired)
	assert.Contains(t, err.Error(), `message="need login"`)
	assert.Contains(t, bizErr(301, false, "", "").Error(), `message=""`)
	assert.Contains(t, bizErr(250, false, "", "风控提示").Error(), "触发风控/操作受限")
	assert.Contains(t, bizErr(403, false, "", "").Error(), "服务端未返回错误说明")

	// 内层 Code/Message 反序列化自 encoding/json: 数字为 float64, null 为 nil
	require.NoError(t, checkInnerWrap("normal", true, nil, nil))
	require.NoError(t, checkInnerWrap("normal", true, float64(200), nil))
	require.ErrorIs(t, checkInnerWrap("normal", true, float64(301), "登录失效"), errFansGroupSessionExpired)
	require.ErrorIs(t, checkInnerWrap("normal", false, float64(301), nil), errFansGroupSessionExpired)
	require.Error(t, checkInnerWrap("normal", false, nil, nil))
	require.Error(t, checkInnerWrap("normal", true, float64(500), "异常"))
}

func TestFansGroupLike301CircuitBreak(t *testing.T) {
	orig := `{"title":"今日加速红心","status":"INIT","currentProgress":0,"allProgress":1}`
	normals := []string{
		fgMissionItem("发布图文笔记", 0, 2, ""),
		fgMissionItem("点赞乐迷笔记", 0, 6, ""),
		fgMissionItem("分享歌曲", 0, 1, fgShareParams),
	}
	missions := fgMissionsJSON(normals, orig)

	publishIdx := 0
	cli, e, rt := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, call int) string {
		switch u.Path {
		case fgMissionPath:
			return missions
		case fgPublishPath:
			publishIdx++
			return fmt.Sprintf(`{"code":200,"id":%d}`, 5000+publishIdx)
		case fgFeedPath:
			return fgFeedOK(12)
		case fgLikePath:
			if call == 1 {
				return `{"code":500,"message":"临时异常"}`
			}
			return `{"code":301,"msg":"需要登录"}`
		}
		return ""
	}))

	c, out := newOfflineFansGroup(cli)
	c.opts.Image = fgImageFile(t)
	c.opts.Delete = true
	sleeps := 0
	c.sleep = func(context.Context, time.Duration, ...time.Duration) error { sleeps++; return nil }

	err := c.runGroup(context.Background(), e, weapi.New(cli), "100")
	require.ErrorIs(t, err, errFansGroupSessionExpired)
	assert.Equal(t, 2, rt.count(fgLikePath), "第 2 枪 301 后立即停止剩余 5 枪")
	assert.Equal(t, 0, rt.count(fgSharePath), "301 后不再执行后续分享任务")
	assert.Equal(t, 0, rt.count(fgSongLike), "301 后不再执行加速红心任务")
	assert.Equal(t, 0, rt.count(fgDeletePath), "301 后不执行 --delete 删除请求")
	assert.Equal(t, 1, rt.count(fgMissionPath), "301 后不再请求 mission/all 最终进度")

	// 4 次预期 sleep: 笔记前、笔记第2轮前、点赞前、点赞第2轮前; 第2枪301后不得再 sleep
	assert.Equal(t, 4, sleeps)
	assert.Contains(t, out.String(), "需要登录")
	assert.Contains(t, out.String(), "任务结果")
	assert.Contains(t, out.String(), "登录态失效中止，未执行")
	assert.Contains(t, out.String(), "手动清理 (动态ID): [5001 5002]")
}

func TestFansGroupCrossGroupCircuitBreak(t *testing.T) {
	likeNorms := []string{fgMissionItem("点赞乐迷笔记", 0, 3, "")}

	// group2DetailCalls 统计发往团 2 的前置接口请求数 (execute 与 executeStatus 共用查询参数检查)
	group2Queries := func(u *url.URL) bool {
		return u.Query().Get("groupId") == "2002" || u.Query().Get("fansGroupId") == "2002"
	}

	t.Run("任务301熔断不进团2而非301团失败仍隔离继续", func(t *testing.T) {
		for _, tc := range []struct {
			name       string
			detailFail string
			likeReply  string
			wantGroup2 bool
			wantSess   bool
		}{
			{"任务301熔断", "", `{"code":301,"msg":"需要登录"}`, false, true},
			{"非301前置失败隔离", `{"code":500,"msg":"详情服务异常"}`, `{"code":200}`, true, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var group2Calls int

				cli, _, rt := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, _ int) string {
					if group2Queries(u) {
						group2Calls++
					}

					switch u.Path {
					case fgDetailPath:
						if u.Query().Get("groupId") == "1001" && tc.detailFail != "" {
							return tc.detailFail
						}
					case fgMissionPath:
						return fgMissionsJSON(likeNorms, "")
					case fgFeedPath:
						return fgFeedOK(5)
					case fgLikePath:
						return tc.likeReply
					}
					return ""
				}))
				c, _ := newOfflineFansGroup(cli)
				c.opts.GroupID = []string{"1001", "2002"}

				err := c.execute(context.Background())
				require.Error(t, err)
				assert.Equal(t, tc.wantSess, errors.Is(err, errFansGroupSessionExpired))
				assert.Equal(t, tc.wantGroup2, group2Calls > 0)

				if tc.wantSess {
					assert.Equal(t, 1, rt.count(fgLikePath))
				}
			})
		}
	})

	t.Run("status只读遇301立即熔断不进团2", func(t *testing.T) {
		var group2Calls int

		cli, _, _ := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, _ int) string {
			if group2Queries(u) {
				group2Calls++
			}

			if u.Path == fgMissionPath {
				return `{"code":301,"msg":"需要登录"}`
			}
			return ""
		}))
		c, _ := newOfflineFansGroup(cli)
		c.opts.GroupID = []string{"1001", "2002"}
		c.status = true

		err := c.executeStatus(context.Background())
		require.ErrorIs(t, err, errFansGroupSessionExpired)
		assert.Equal(t, 0, group2Calls)
	})
}

func TestFansGroupCobraSilenceUsage(t *testing.T) {
	newCmd := func(missionReply string) (*FansGroup, *bytes.Buffer) {
		cli, _, _ := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, _ int) string {
			if u.Path == fgMissionPath {
				return missionReply
			}
			return ""
		}))
		c, out := newOfflineFansGroup(cli)
		return c, out
	}

	t.Run("业务301不输出Usage也不重复输出Cobra的Error前缀", func(t *testing.T) {
		c, out := newCmd(`{"code":301,"msg":"需要登录"}`)
		c.cmd.SetArgs([]string{"-g", "1001"})
		err := c.cmd.ExecuteContext(context.Background())
		require.ErrorIs(t, err, errFansGroupSessionExpired)
		// 独立 CLI 下由 Root.Execute() 统一 PrintErrln 一次, Cobra 自身不再重复打印 Error: 与 Usage
		assert.True(t, c.cmd.SilenceErrors)
		assert.NotContains(t, out.String(), "Usage:")
		assert.NotContains(t, out.String(), "Error:")
	})

	t.Run("参数校验错误仍输出Usage", func(t *testing.T) {
		c, out := newCmd(`{"code":200}`)
		c.cmd.SetArgs([]string{"-g", "abc"})
		err := c.cmd.ExecuteContext(context.Background())
		require.Error(t, err)
		assert.Contains(t, out.String(), "Usage:")
	})
}

func TestFansGroupLikeRiskControl250(t *testing.T) {
	var likeMission eapi.FansGroupMissionAllRespDataNormalData
	require.NoError(t, json.Unmarshal([]byte(fgMissionItem("点赞乐迷笔记", 0, 5, "")), &likeMission))

	t.Run("点赞迭代遇250止损并保留已成功计数", func(t *testing.T) {
		for _, tc := range []struct {
			name      string
			okCalls   int // 前 okCalls 枪返回 200, 其后返回 250
			wantLike  int
			wantSlept int
			wantStat  taskStatus
		}{
			{"首枪250判failed", 0, 1, 0, taskFailed},
			{"成功1枪后250判partial", 1, 2, 1, taskPartial},
		} {
			t.Run(tc.name, func(t *testing.T) {
				cli, e, rt := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, call int) string {
					switch u.Path {
					case fgFeedPath:
						return fgFeedOK(10)
					case fgLikePath:
						if call <= tc.okCalls {
							return `{"code":200}`
						}
						return `{"code":250,"msg":"操作过于频繁"}`
					}
					return ""
				}))
				c, _ := newOfflineFansGroup(cli)
				sleeps := 0
				c.sleep = func(context.Context, time.Duration, ...time.Duration) error { sleeps++; return nil }

				r, err := c.runLikeMission(context.Background(), e, &likeMission, &fansGroupRuntime{groupID: "100"})
				require.NoError(t, err)
				assert.Equal(t, tc.wantStat, r.Status)
				assert.Equal(t, tc.okCalls, r.Succeeded)
				assert.Equal(t, 5, r.Target)
				assert.Equal(t, tc.wantLike, rt.count(fgLikePath), "250 后不得继续剩余点赞")
				assert.Equal(t, tc.wantSlept, sleeps, "250 止损后不再 sleep")
				assert.Contains(t, r.Reason, "触发风控(code=250)")
				assert.Contains(t, r.Reason, "操作过于频繁")
			})
		}
	})

	t.Run("Feed遇250不发起点赞且后续分享继续", func(t *testing.T) {
		normals := []string{
			fgMissionItem("点赞乐迷笔记", 0, 3, ""),
			fgMissionItem("分享歌曲", 0, 2, fgShareParams),
		}
		cli, e, rt := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, _ int) string {
			switch u.Path {
			case fgMissionPath:
				return fgMissionsJSON(normals, "")
			case fgFeedPath:
				return `{"code":250,"msg":"Feed风控拦截"}`
			}
			return ""
		}))
		c, out := newOfflineFansGroup(cli)

		require.NoError(t, c.runGroup(context.Background(), e, weapi.New(cli), "100"))
		assert.Equal(t, 0, rt.count(fgLikePath))
		assert.Equal(t, 2, rt.count(fgSharePath), "250 后后续分享任务仍正常执行")
		assert.Contains(t, out.String(), "点赞乐迷笔记: 失败")
		assert.Contains(t, out.String(), "分享歌曲: 成功 (2/2)")
	})

	t.Run("250止损后后续接口301立即全局熔断", func(t *testing.T) {
		normals := []string{
			fgMissionItem("点赞乐迷笔记", 0, 4, ""),
			fgMissionItem("分享歌曲", 0, 2, fgShareParams),
		}
		cli, e, rt := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, call int) string {
			switch u.Path {
			case fgMissionPath:
				return fgMissionsJSON(normals, "")
			case fgFeedPath:
				return fgFeedOK(10)
			case fgLikePath:
				if call == 1 {
					return `{"code":200}`
				}
				return `{"code":250,"msg":"点赞风控"}`
			case fgSharePath:
				return `{"code":301,"msg":"需要登录"}`
			}
			return ""
		}))
		c, out := newOfflineFansGroup(cli)
		c.opts.Delete = true

		require.ErrorIs(t, c.runGroup(context.Background(), e, weapi.New(cli), "100"), errFansGroupSessionExpired)
		assert.Equal(t, 2, rt.count(fgLikePath))
		assert.Equal(t, 1, rt.count(fgSharePath), "分享遇 301 后不得继续剩余分享迭代")
		assert.Contains(t, out.String(), "任务结果")
	})

	t.Run("非点赞接口250按普通业务失败继续迭代不熔断", func(t *testing.T) {
		normals := []string{fgMissionItem("分享歌曲", 0, 2, fgShareParams)}
		cli, e, rt := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, _ int) string {
			switch u.Path {
			case fgMissionPath:
				return fgMissionsJSON(normals, "")
			case fgSharePath:
				return `{"code":250,"msg":"分享受限"}`
			}
			return ""
		}))
		c, out := newOfflineFansGroup(cli)

		// 全部失败 D3 判团失败, 但不是会话哨兵, 且 2 次迭代均正常完成未被风控打断
		err := c.runGroup(context.Background(), e, weapi.New(cli), "100")
		require.Error(t, err)
		require.NotErrorIs(t, err, errFansGroupSessionExpired)
		assert.Equal(t, 2, rt.count(fgSharePath))
		assert.Contains(t, out.String(), "分享受限")
		assert.Contains(t, out.String(), "触发风控/操作受限")
	})
}

func TestFansGroupBFFInnerAndNotJoinedGuard(t *testing.T) {
	t.Run("groups与detail外层error=true视为失败且不拉任务列表", func(t *testing.T) {
		cli, e, rt := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, _ int) string {
			switch u.Path {
			case fgGroupsPath:
				return `{"code":200,"error":true,"msg":"列表异常","data":{"groups":[]}}`
			case fgDetailPath:
				return `{"code":200,"error":true,"msg":"详情风控","data":{}}`
			}
			return ""
		}))
		c, _ := newOfflineFansGroup(cli)

		_, err := c.resolveGroupIDs(context.Background(), e)
		require.ErrorContains(t, err, "列表异常")
		require.NotErrorIs(t, err, errFansGroupSessionExpired)

		err = c.runGroup(context.Background(), e, weapi.New(cli), "100")
		require.ErrorContains(t, err, "详情风控")
		require.NotErrorIs(t, err, errFansGroupSessionExpired)
		assert.Equal(t, 0, rt.count(fgMissionPath))
	})

	t.Run("mission内层异常与内层301区分处理", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			inner    string
			wantSess bool
			needle   string
		}{
			{"内层非301异常按团前置失败", `{"success":false,"code":500,"message":"内层异常"}`, false, "内层异常"},
			{"内层301按会话失效", `{"success":false,"code":301,"message":"需要重新登录"}`, true, "需要重新登录"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				cli, e, _ := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, _ int) string {
					if u.Path == fgMissionPath {
						return `{"code":200,"data":{"normal":` + tc.inner + `,"originality":{"success":true,"data":{}}}}`
					}
					return ""
				}))
				c, out := newOfflineFansGroup(cli)
				err := c.runGroup(context.Background(), e, weapi.New(cli), "100")
				require.Error(t, err)
				assert.Equal(t, tc.wantSess, errors.Is(err, errFansGroupSessionExpired))
				assert.Contains(t, err.Error(), tc.needle)

				if tc.wantSess {
					assert.NotContains(t, out.String(), "任务结果")
				}
			})
		}
	})

	t.Run("未加入或空壳成员复核会话分支", func(t *testing.T) {
		memberNull := `{"code":200,"data":{"fansGroupMemberDetail":null}}`
		memberNo := `{"code":200,"data":{"fansGroupMemberDetail":{"joined":false}}}`
		memberOther := `{"code":200,"data":{"fansGroupMemberDetail":{"joined":true,"userId":999}}}`

		for _, tc := range []struct {
			name        string
			member      string
			userInfo    string
			groupID2    bool // 通过 execute 验证跨团行为; false 则单团 runGroup
			wantErr     bool
			wantSess    bool
			wantText    string // 期望出现在终端输出的子串
			notText     string // 不应出现在终端输出的子串
			wantMission int
		}{
			{"成员null且GetUserInfo无profile熔断不进团2", memberNull, `{"code":200,"profile":null}`, true, true, true, "登录态已失效", "未加入,跳过", 0},
			{"成员null且GetUserInfo返回301熔断", memberNull, `{"code":301,"msg":"需要登录"}`, false, true, true, "需要登录", "未加入,跳过", 0},
			{"成员null且GetUserInfo返回500仅报前置失败不误判未加入", memberNull, `{"code":500,"msg":"服务繁忙"}`, false, true, false, "服务繁忙", "未加入,跳过", 0},
			{"真未加入且会话有效跳过且不拉mission", memberNo, fgUserInfoOK, false, false, false, "未加入,跳过任务执行", "", 0},
			{"成员userId不匹配且会话有效报异常", memberOther, fgUserInfoOK, false, true, false, "", "未加入,跳过", 0},
		} {
			t.Run(tc.name, func(t *testing.T) {
				var group2Calls int

				cli, e, rt := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, _ int) string {
					gid := u.Query().Get("groupId")
					if gid == "" {
						gid = u.Query().Get("fansGroupId")
					}

					if gid == "200" {
						group2Calls++
					}

					switch u.Path {
					case fgMemberPath:
						return tc.member
					case fgUserInfo:
						return tc.userInfo
					}
					return ""
				}))
				c, out := newOfflineFansGroup(cli)

				var err error

				if tc.groupID2 {
					c.opts.GroupID = []string{"100", "200"}
					err = c.execute(context.Background())

					assert.Equal(t, 0, group2Calls, "会话失效后不得请求后续团")
				} else {
					err = c.runGroup(context.Background(), e, weapi.New(cli), "100")
				}

				if tc.wantErr {
					require.Error(t, err)
				} else {
					require.NoError(t, err)
				}

				assert.Equal(t, tc.wantSess, errors.Is(err, errFansGroupSessionExpired))

				if tc.wantText != "" {
					// 任务开始前的前置失败原因在返回 err 中, 任务中止后的原因在汇总输出中
					combined := out.String()
					if err != nil {
						combined += "\n" + err.Error()
					}

					assert.Contains(t, combined, tc.wantText)
				}

				if tc.notText != "" {
					assert.NotContains(t, out.String(), tc.notText)
				}

				assert.Equal(t, tc.wantMission, rt.count(fgMissionPath))
			})
		}
	})
}

func TestFansGroupDeleteRules(t *testing.T) {
	newPublishGroup := func(t *testing.T, deleteReply func(call int) string) (*FansGroup, *eapi.Api, *weapi.Api, *fgFakeTransport, *bytes.Buffer) {
		t.Helper()

		normals := []string{fgMissionItem("发布图文笔记", 0, 2, "")}
		pubCount := 0
		cli, e, rt := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, call int) string {
			switch u.Path {
			case fgMissionPath:
				return fgMissionsJSON(normals, "")
			case fgPublishPath:
				pubCount++
				return fmt.Sprintf(`{"code":200,"id":%d}`, 5000+pubCount)
			case fgDeletePath:
				return deleteReply(call)
			}
			return ""
		}))
		c, out := newOfflineFansGroup(cli)
		c.opts.Image = fgImageFile(t)
		c.opts.Delete = true
		return c, e, weapi.New(cli), rt, out
	}

	t.Run("非301删除失败笔记任务partial且团不返回错误", func(t *testing.T) {
		c, e, w, rt, out := newPublishGroup(t, func(call int) string {
			if call == 2 {
				return `{"code":403,"msg":"删除受限"}`
			}
			return `{"code":200}`
		})
		require.NoError(t, c.runGroup(context.Background(), e, w, "100"))
		assert.Equal(t, 2, rt.count(fgDeletePath))
		assert.Contains(t, out.String(), "删除动态 5002 失败")
		assert.Contains(t, out.String(), "删除受限")
		assert.Contains(t, out.String(), "发布图文笔记: 部分成功")
		assert.Contains(t, out.String(), "未删除: [5002]")
	})

	t.Run("301删除中止后续不请求且提醒全部未删ID", func(t *testing.T) {
		c, e, w, rt, out := newPublishGroup(t, func(int) string {
			return `{"code":301,"msg":"需要登录"}`
		})
		require.ErrorIs(t, c.runGroup(context.Background(), e, w, "100"), errFansGroupSessionExpired)
		assert.Equal(t, 1, rt.count(fgDeletePath), "第 1 条删除 301 后第 2 条不得发起")
		assert.Contains(t, out.String(), "任务结果")
		assert.Contains(t, out.String(), "手动清理 (动态ID): [5001 5002]")
	})

	t.Run("deleteNotes返回未删差集且无多余sleep", func(t *testing.T) {
		cli, e, rt := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, call int) string {
			if u.Path == fgDeletePath && call == 1 {
				return `{"code":301,"msg":"需要登录"}`
			}
			return ""
		}))
		c, _ := newOfflineFansGroup(cli)
		sleeps := 0
		c.sleep = func(context.Context, time.Duration, ...time.Duration) error { sleeps++; return nil }
		undeleted, err := c.deleteNotes(context.Background(), e, []int64{11, 12, 13})
		require.ErrorIs(t, err, errFansGroupSessionExpired)
		assert.Equal(t, []int64{11, 12, 13}, undeleted)
		assert.Equal(t, 1, rt.count(fgDeletePath))
		assert.Equal(t, 1, sleeps)
	})
}

func TestFansGroupPrintFinalProgress(t *testing.T) {
	t.Run("空壳或非健康内层不展示积分而301返回哨兵", func(t *testing.T) {
		for _, tc := range []struct {
			name     string
			body     string
			wantSess bool
			wantNil  bool
		}{
			{"data为null不展示空壳积分", `{"code":200,"message":null,"data":null}`, false, true},
			{"内层301返回会话哨兵", `{"code":200,"data":{"normal":{"success":false,"code":301,"message":"登录过期"}},"remainingIntegral":99}`, true, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				cli, e, _ := newFansGroupFakeAPI(t, fgRoute(func(*url.URL, int) string { return tc.body }))
				c, out := newOfflineFansGroup(cli)
				err := c.printFinalProgress(context.Background(), e, "100")
				assert.Equal(t, tc.wantNil, err == nil)
				assert.Equal(t, tc.wantSess, errors.Is(err, errFansGroupSessionExpired))
				assert.NotContains(t, out.String(), "剩余积分")
			})
		}
	})

	t.Run("健康内层正常展示积分", func(t *testing.T) {
		cli, e, _ := newFansGroupFakeAPI(t, fgRoute(func(*url.URL, int) string {
			return fgMissionsJSON([]string{fgMissionItem("播放歌曲", 2, 3, "")}, "")
		}))
		c, out := newOfflineFansGroup(cli)
		require.NoError(t, c.printFinalProgress(context.Background(), e, "100"))
		assert.Contains(t, out.String(), "剩余积分: 14")
		assert.Contains(t, out.String(), "播放歌曲: 状态=PROCESSING 进度=2/3")
	})

	t.Run("runGroup中最终进度301熔断且跳过delete", func(t *testing.T) {
		missionCalls := 0
		cli, e, rt := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, _ int) string {
			if u.Path == fgMissionPath {
				missionCalls++
				if missionCalls == 1 {
					return fgMissionsJSON([]string{fgMissionItem("分享歌曲", 0, 1, fgShareParams)}, "")
				}
				return `{"code":301,"msg":"需要登录"}`
			}
			return ""
		}))
		c, out := newOfflineFansGroup(cli)
		c.opts.Delete = true

		require.ErrorIs(t, c.runGroup(context.Background(), e, weapi.New(cli), "100"), errFansGroupSessionExpired)
		assert.Equal(t, 0, rt.count(fgDeletePath))
		assert.Contains(t, out.String(), "任务结果")
		assert.NotContains(t, out.String(), "最终进度(可能存在异步延迟):")
	})
}

func TestFansGroupLiveFindingsRegressions(t *testing.T) {
	t.Run("点赞过滤跳过R_MLOG只点A_EV_2_动态线程", func(t *testing.T) {
		var m eapi.FansGroupMissionAllRespDataNormalData
		require.NoError(t, json.Unmarshal([]byte(fgMissionItem("点赞乐迷笔记", 0, 5, "")), &m))

		feed := `{"code":200,"data":{"records":[` +
			`{"threadId":"R_MLOG_1001_abc","info":{"liked":false},"user":{"userId":99}},` +
			`{"threadId":"A_EV_2_123_99","info":{"liked":false},"user":{"userId":99}}` +
			`]}}`
		cli, e, rt := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, _ int) string {
			if u.Path == fgFeedPath {
				return feed
			}
			return ""
		}))
		c, _ := newOfflineFansGroup(cli)

		r, err := c.runLikeMission(context.Background(), e, &m, &fansGroupRuntime{groupID: "100"})
		require.NoError(t, err)
		// 若 R_MLOG_ 未被过滤, 候选会有 2 条从而调用 ResourceLike 2 次; 过滤后仅 1 条 A_EV_2_
		assert.Equal(t, 1, rt.count(fgLikePath))
		assert.Equal(t, taskDone, r.Status)
		assert.Equal(t, 1, r.Succeeded)
	})

	t.Run("250止损后加速任务先sleep再用weapiSongLike遇301熔断", func(t *testing.T) {
		normals := []string{fgMissionItem("点赞乐迷笔记", 0, 2, "")}
		orig := `{"title":"今日加速任务","subtitle":"收藏ta的一首歌","status":"INIT","currentProgress":0,"allProgress":1,` +
			`"button":{"url":"{\"songId\":\"3417896676\"}"}}`

		sleeps := 0
		sleepsAtLike, sleepsBeforeSongLike := 0, 0
		cli, e, rt := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, _ int) string {
			switch u.Path {
			case fgMissionPath:
				return fgMissionsJSON(normals, orig)
			case fgFeedPath:
				return fgFeedOK(10)
			case fgLikePath:
				sleepsAtLike = sleeps
				return `{"code":250,"msg":"点赞异常，请稍后再试！"}`
			case fgSongLike:
				sleepsBeforeSongLike = sleeps
				// 实测 301 响应 message/msg 均为「系统错误」而非「需要登录」
				return `{"code":301,"message":"系统错误","msg":"系统错误"}`
			}
			return ""
		}))
		c, out := newOfflineFansGroup(cli)
		c.sleep = func(context.Context, time.Duration, ...time.Duration) error { sleeps++; return nil }

		err := c.runGroup(context.Background(), e, weapi.New(cli), "100")
		require.ErrorIs(t, err, errFansGroupSessionExpired)
		assert.Equal(t, 1, rt.count(fgLikePath), "250 止损当前点赞任务")
		assert.Equal(t, 1, sleepsBeforeSongLike-sleepsAtLike, "250 后首个 SongLike 写请求前必须有 1 次加速任务间隔 sleep")
		assert.Equal(t, 1, rt.count(fgSongLike), "首步取消红心 301 后不再发起红心/恢复请求")
		assert.Contains(t, out.String(), "点赞异常，请稍后再试！")
		assert.Contains(t, out.String(), "系统错误")
		assert.Contains(t, out.String(), "登录态已失效")
		assert.Contains(t, out.String(), "任务结果")
	})

	t.Run("全部任务skipped时不重复拉取最终进度且无多余sleep", func(t *testing.T) {
		normals := []string{fgMissionItem("分享歌曲", 1, 1, fgShareParams)} // current>=all 已完成
		cli, e, rt := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, _ int) string {
			if u.Path == fgMissionPath {
				return fgMissionsJSON(normals, "")
			}
			return ""
		}))
		c, out := newOfflineFansGroup(cli)
		sleeps := 0
		c.sleep = func(context.Context, time.Duration, ...time.Duration) error { sleeps++; return nil }

		require.NoError(t, c.runGroup(context.Background(), e, weapi.New(cli), "100"))
		assert.Equal(t, 1, rt.count(fgMissionPath), "仅前置拉取一次 mission/all, 全 skipped 不再拉最终进度")
		assert.Equal(t, 0, sleeps, "无任务执行时不产生任务间 sleep")
		assert.Equal(t, 0, rt.count(fgSharePath))
		assert.Contains(t, out.String(), "任务结果")
	})

	t.Run("未开启delete时发布后遇301不误报手动清理", func(t *testing.T) {
		normals := []string{
			fgMissionItem("发布图文笔记", 0, 1, ""),
			fgMissionItem("点赞乐迷笔记", 0, 2, ""),
			fgMissionItem("分享歌曲", 1, 1, fgShareParams), // 已完成
		}
		cli, e, rt := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, _ int) string {
			switch u.Path {
			case fgMissionPath:
				return fgMissionsJSON(normals, "")
			case fgPublishPath:
				return `{"code":200,"id":6001}`
			case fgFeedPath:
				return fgFeedOK(5)
			case fgLikePath:
				return `{"code":301,"msg":"需要登录"}`
			}
			return ""
		}))
		c, out := newOfflineFansGroup(cli)
		c.opts.Image = fgImageFile(t)
		c.opts.Delete = false

		err := c.runGroup(context.Background(), e, weapi.New(cli), "100")
		require.ErrorIs(t, err, errFansGroupSessionExpired)
		assert.Equal(t, 0, rt.count(fgDeletePath))
		assert.NotContains(t, out.String(), "手动清理")
		assert.NotContains(t, out.String(), "未确认删除成功")
		assert.Contains(t, out.String(), "分享歌曲: 跳过 — 已完成")
		assert.NotContains(t, out.String(), "分享歌曲: 跳过 — 登录态失效中止，未执行")
	})

	t.Run("图片上传遇301触发全局熔断并保留msg与步骤上下文", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			path   string
			wantOp string
		}{
			{"nos_token_301", "/eapi/nos/token/alloc", "get nos token"},
			{"event_img_info_301", "/eapi/upload/event/img/v1", "get event img info"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				normals := []string{
					fgMissionItem("发布图文笔记", 0, 1, ""),
					fgMissionItem("分享歌曲", 0, 1, fgShareParams),
				}
				cli, e, rt := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, _ int) string {
					switch u.Path {
					case fgMissionPath:
						return fgMissionsJSON(normals, "")
					case tc.path:
						return `{"code":301,"msg":"需要登录","message":null}`
					}
					return ""
				}))
				c, out := newOfflineFansGroup(cli)
				c.opts.Image = fgImageFile(t)

				err := c.runGroup(context.Background(), e, weapi.New(cli), "100")
				require.ErrorIs(t, err, errFansGroupSessionExpired)
				assert.Contains(t, err.Error(), tc.wantOp)
				assert.Contains(t, err.Error(), "需要登录")
				assert.Equal(t, 0, rt.count(fgPublishPath))
				assert.Equal(t, 0, rt.count(fgSharePath))
				assert.Equal(t, 1, rt.count(fgMissionPath))
				assert.Contains(t, out.String(), "分享歌曲: 跳过 — 登录态失效中止，未执行")
			})
		}
	})

	t.Run("D3聚合跳过不掩盖已执行任务全部失败", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			normals []string
			wantErr bool
		}{
			{
				name: "已完成跳过加剩余任务全失败应判团失败",
				normals: []string{
					fgMissionItem("播放歌曲", 2, 2, ""),
					fgMissionItem("分享歌曲", 0, 1, fgShareParams),
				},
				wantErr: true,
			},
			{
				name: "跳过加一个成功和一个失败应判团成功",
				normals: []string{
					fgMissionItem("播放歌曲", 2, 2, ""),
					fgMissionItem("分享歌曲", 0, 1, fgShareParams),
					fgMissionItem("点赞乐迷笔记", 0, 1, ""),
				},
				wantErr: false,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				cli, e, _ := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, _ int) string {
					switch u.Path {
					case fgMissionPath:
						return fgMissionsJSON(tc.normals, "")
					case fgSharePath:
						return `{"code":500,"msg":"分享失败"}`
					case fgFeedPath:
						return fgFeedOK(3)
					case fgLikePath:
						return `{"code":200}`
					}
					return ""
				}))
				c, _ := newOfflineFansGroup(cli)

				err := c.runGroup(context.Background(), e, weapi.New(cli), "100")
				if tc.wantErr {
					require.Error(t, err)
					require.NotErrorIs(t, err, errFansGroupSessionExpired)
					assert.Contains(t, err.Error(), "all 1 missions failed")
				} else {
					require.NoError(t, err)
				}
			})
		}
	})

	t.Run("originality空data携带内层301或非200仍能拦截", func(t *testing.T) {
		var resp301 eapi.FansGroupMissionAllResp
		require.NoError(t, json.Unmarshal([]byte(
			`{"code":200,"data":{"normal":{"success":true,"code":null,"data":[]},"originality":{"success":false,"code":301,"message":"需要登录","data":null}}}`,
		), &resp301))
		require.ErrorIs(t, checkMissionAll(&resp301), errFansGroupSessionExpired)

		var resp500 eapi.FansGroupMissionAllResp
		require.NoError(t, json.Unmarshal([]byte(
			`{"code":200,"data":{"normal":{"success":true,"code":null,"data":[]},"originality":{"success":false,"code":500,"message":"加速服务异常","data":null}}}`,
		), &resp500))
		err := checkMissionAll(&resp500)
		require.Error(t, err)
		require.NotErrorIs(t, err, errFansGroupSessionExpired)
		assert.Contains(t, err.Error(), "originality")

		var respOmitted eapi.FansGroupMissionAllResp
		require.NoError(t, json.Unmarshal([]byte(
			`{"code":200,"data":{"normal":{"success":true,"code":null,"data":[]}}}`,
		), &respOmitted))
		require.NoError(t, checkMissionAll(&respOmitted))
	})

	t.Run("推荐Feed301保留接口上下文且250空文案无悬空冒号", func(t *testing.T) {
		var likeMission eapi.FansGroupMissionAllRespDataNormalData
		require.NoError(t, json.Unmarshal([]byte(fgMissionItem("点赞乐迷笔记", 0, 2, "")), &likeMission))

		cli301, e301, _ := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, _ int) string {
			if u.Path == fgFeedPath {
				return `{"code":301,"msg":"需要登录"}`
			}
			return ""
		}))
		c301, _ := newOfflineFansGroup(cli301)
		_, err := c301.runLikeMission(context.Background(), e301, &likeMission, &fansGroupRuntime{groupID: "100"})
		require.ErrorIs(t, err, errFansGroupSessionExpired)
		assert.Contains(t, err.Error(), "获取推荐Feed失败")

		cli250, e250, _ := newFansGroupFakeAPI(t, fgRoute(func(u *url.URL, _ int) string {
			if u.Path == fgFeedPath {
				return `{"code":250,"message":"","msg":""}`
			}
			return ""
		}))
		c250, _ := newOfflineFansGroup(cli250)
		r, err := c250.runLikeMission(context.Background(), e250, &likeMission, &fansGroupRuntime{groupID: "100"})
		require.NoError(t, err)
		assert.Equal(t, taskFailed, r.Status)
		assert.Equal(t, "触发风控，未发起点赞", r.Reason)
	})
}

type fgFakeTransport struct {
	t     *testing.T
	mu    sync.Mutex
	calls map[string]int
	reply func(u *url.URL, call int) string
}

func (f *fgFakeTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := req.Context().Err(); err != nil {
		return nil, err
	}

	if req.Body != nil {
		_, _ = io.Copy(io.Discard, req.Body)
	}

	path := req.URL.Path

	f.mu.Lock()
	f.calls[path]++
	call := f.calls[path]
	f.mu.Unlock()

	raw := f.reply(req.URL, call)

	var body []byte
	if strings.HasPrefix(path, "/eapi/") {
		body = encryptSignTestResponse(f.t, []byte(raw))
	} else {
		body = []byte(raw)
	}

	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        make(http.Header),
		Body:          io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)),
		Request:       req,
	}, nil
}

func (f *fgFakeTransport) count(path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.calls[path]
}

func newFansGroupFakeAPI(t *testing.T, reply func(u *url.URL, call int) string) (*api.Client, *eapi.Api, *fgFakeTransport) {
	t.Helper()

	home := t.TempDir()
	logger := log.New(&log.Config{Level: "error"})
	cli, err := api.NewClient(&api.Config{
		Timeout: time.Second,
		HomeDir: home,
		Cookie:  ncmcookie.Config{Filepath: filepath.Join(home, "cookie.json"), Interval: 0},
	}, logger)
	require.NoError(t, err)

	rt := &fgFakeTransport{t: t, calls: make(map[string]int), reply: reply}
	cli.SetTransport(rt)
	t.Cleanup(func() {
		_ = cli.Close(context.Background())
		_ = logger.Close()
	})

	return cli, eapi.New(cli), rt
}

// fgRoute 为离线 handler 提供健康默认响应: fn 返回 "" 时回落到已加入团的常规响应
// (含 detail/member/空任务列表/NOS 图片上传链路与 200), 避免各用例重复编写默认分支样板。
func fgRoute(fn func(u *url.URL, call int) string) func(u *url.URL, call int) string {
	return func(u *url.URL, call int) string {
		if s := fn(u, call); s != "" {
			return s
		}

		if body, ok := fgUploadReply(u.Path); ok {
			return body
		}

		switch u.Path {
		case fgDetailPath:
			return fgDetailOK
		case fgMemberPath:
			return fgMemberJoined
		case fgMissionPath:
			return fgMissionsJSON(nil, "")
		default:
			return `{"code":200}`
		}
	}
}

func fgMissionItem(title string, current, all int, buttonURL string) string {
	return fmt.Sprintf(`{"title":%q,"subtitle":"收藏红心","status":"PROCESSING","currentProgress":%d,"allProgress":%d,"button":{"url":%q}}`,
		title, current, all, buttonURL)
}

func fgMissionsJSON(normal []string, origJSON string) string {
	if origJSON == "" {
		origJSON = `{}`
	}

	return fmt.Sprintf(`{"code":200,"message":"","data":{`+
		`"normal":{"success":true,"code":null,"message":null,"data":[%s]},`+
		`"originality":{"success":true,"code":null,"message":null,"data":%s},`+
		`"remainingIntegral":14,"dailyMaxIntimacy":17}}`, strings.Join(normal, ","), origJSON)
}

const (
	fgDetailOK     = `{"code":200,"message":"","error":false,"data":{"fansGroupInfo":{"fansGroupId":"100","fansGroupName":"测试团","boardId":"B1"}}}`
	fgMemberJoined = `{"code":200,"message":"","error":false,"data":{"fansGroupMemberDetail":{"userId":42,"joined":true}}}`
	fgShareParams  = `{"actionCustomParams":{"progressParams":{"resourceId":"666","resourceType":"4"}}}`
	fgUserInfoOK   = `{"code":200,"profile":{"userId":42,"nickname":"tester"}}`
)

func fgFeedOK(n int) string {
	posts := make([]string, 0, n)

	for i := range n {
		posts = append(posts, fmt.Sprintf(`{"threadId":"A_EV_2_%d_99","info":{"liked":false},"user":{"userId":99}}`, i+1))
	}

	return `{"code":200,"data":{"records":[` + strings.Join(posts, ",") + `]}}`
}

func newOfflineFansGroup(cli *api.Client) (*FansGroup, *bytes.Buffer) {
	c := NewFansGroup(&Root{}, nil)
	c.uid = 42

	var out bytes.Buffer

	c.cmd.SetOut(&out)
	c.cmd.SetErr(&out)
	c.sleep = func(context.Context, time.Duration, ...time.Duration) error { return nil }
	c.loadFn = func(context.Context) (*api.Client, *weapi.Api, *eapi.Api, error) {
		c.uid = 42
		return cli, weapi.New(cli), eapi.New(cli), nil
	}

	return c, &out
}

// fgImageFile 创建合法非空本地图片供 --image 使用, 避开头像下载。
func fgImageFile(t *testing.T) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "note.jpg")
	require.NoError(t, os.WriteFile(p, []byte("fake-jpeg"), 0o600))

	return p
}

// fgUploadReply 为笔记发布提供离线 NOS 上传链路响应 (lbs / nos token / PUT 上传 / 图片信息)。
func fgUploadReply(path string) (string, bool) {
	switch path {
	case "/lbs":
		return `{"upload":["http://nos.fake"]}`, true
	case "/eapi/nos/token/alloc":
		return `{"code":200,"result":{"bucket":"b","objectKey":"o","token":"t","docId":"d"}}`, true
	case "/eapi/upload/event/img/v1":
		return `{"code":200}`, true
	default:
		return "", false
	}
}
