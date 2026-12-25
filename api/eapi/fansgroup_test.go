// Copyright (c) 2026 chaunsin
// SPDX-License-Identifier: MIT

package eapi

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestFansGroupMemberDetailIdentify 校验成员详情的身份码键名 (2026-09-04 实测载荷键为 identify,
// 原结构体误写 json:"identity" 导致字段永不解析).
func TestFansGroupMemberDetailIdentify(t *testing.T) {
	var resp FansGroupUserGroupDetailGetResp

	err := json.Unmarshal([]byte(`{
		"code": 200,
		"message": null,
		"data": {"fansGroupMemberDetail": {"userId": 1289504343, "identify": 99}}
	}`), &resp)
	require.NoError(t, err)
	assert.Equal(t, int64(99), resp.Data.FansGroupMemberDetail.Identify)
}

// TestFansGroupFeedRecommendPics 校验动态图片两层建模 (2026-09-04 实测: 扁平层仅含
// URL/Str-ID/尺寸, 数字形态 ID 全集在嵌套 picInfo 内).
func TestFansGroupFeedRecommendPics(t *testing.T) {
	var resp FansGroupFeedRecommendResp

	err := json.Unmarshal([]byte(`{
		"code": 200,
		"data": {"records": [{
			"pics": [{
				"originUrl": "http://p1.music.126.net/a/109951173872813731.jpg",
				"squareUrl": "http://p1.music.126.net/b/109951173881483462.jpg",
				"rectangleUrl": "http://p1.music.126.net/c/109951173881494057.jpg",
				"originId": 109951173872813731,
				"originIdStr": "109951173872813731",
				"squareIdStr": "109951173881483462",
				"format": "jpg",
				"width": 1920,
				"height": 1920,
				"videoNosKey": null,
				"videoDurationMs": 0,
				"picInfo": {
					"originId": 109951173872813731,
					"squareId": 109951173881483462,
					"rectangleId": 109951173881494057,
					"pcSquareId": 109951173881493596,
					"pcRectangleId": 109951173881493115,
					"originJpgId": 109951173872813735,
					"transcodeStatus": null,
					"videoId": null
				}
			}]
		}]}
	}`), &resp)
	require.NoError(t, err)

	require.Len(t, resp.Data.Records, 1)
	require.Len(t, resp.Data.Records[0].Pics, 1)
	pic := resp.Data.Records[0].Pics[0]

	// 扁平层
	assert.Equal(t, "http://p1.music.126.net/a/109951173872813731.jpg", pic.OriginUrl)
	assert.Equal(t, "http://p1.music.126.net/b/109951173881483462.jpg", pic.SquareUrl)
	assert.Equal(t, "http://p1.music.126.net/c/109951173881494057.jpg", pic.RectangleUrl)
	assert.Equal(t, int64(109951173872813731), pic.OriginId)
	assert.Equal(t, "jpg", pic.Format)

	// 嵌套层: 数字 ID 全集 (原单一 PicInfo 直接建模扁平层时这些值全部丢失)
	assert.Equal(t, int64(109951173881483462), pic.PicInfo.SquareId)
	assert.Equal(t, int64(109951173881494057), pic.PicInfo.RectangleId)
	assert.Equal(t, int64(109951173881493596), pic.PicInfo.PcSquareId)
	assert.Equal(t, int64(109951173881493115), pic.PicInfo.PcRectangleId)
	assert.Equal(t, int64(109951173872813735), pic.PicInfo.OriginJpgId)
}

// TestFansGroupMemberDetailRemainingUpgradeDecimal 校验 remainingUpgrade 为小数时仍可解析.
// 线上已加入乐迷团会返回 4779.4000 这类数值, 原 int64 字段会导致整个成员详情解析失败.
func TestFansGroupMemberDetailRemainingUpgradeDecimal(t *testing.T) {
	var resp FansGroupUserGroupDetailGetResp

	err := json.Unmarshal([]byte(`{
		"code": 200,
		"data": {"fansGroupMemberDetail": {"remainingUpgrade": 4779.4000, "joined": true}}
	}`), &resp)
	require.NoError(t, err)
	assert.InDelta(t, 4779.4, resp.Data.FansGroupMemberDetail.RemainingUpgrade, 1e-9)
	assert.True(t, resp.Data.FansGroupMemberDetail.Joined)
}

// TestFansGroupUserGroupsGetResp 校验已加入乐迷团列表的字段解析.
func TestFansGroupUserGroupsGetResp(t *testing.T) {
	var resp FansGroupUserGroupsGetResp

	err := json.Unmarshal([]byte(`{
		"code": 200,
		"message": null,
		"data": {"groups": [{
			"fansGroupId": "1567123399255883867",
			"fansGroupName": "東雪蓮的乐迷团",
			"artistName": "東雪蓮",
			"userStatus": "PRIORITY",
			"userActive": true,
			"userIntegral": "1922.0600",
			"memberNo": 627,
			"userLevel": {"level": "5", "segment": "LV.5", "levelIntegral": 6000}
		}]},
		"error": false
	}`), &resp)
	require.NoError(t, err)
	require.Len(t, resp.Data.Groups, 1)

	g := resp.Data.Groups[0]
	assert.Equal(t, "1567123399255883867", g.FansGroupId)
	assert.Equal(t, "東雪蓮的乐迷团", g.FansGroupName)
	assert.Equal(t, "東雪蓮", g.ArtistName)
	assert.Equal(t, "PRIORITY", g.UserStatus)
	assert.True(t, g.UserActive)
	assert.Equal(t, "1922.0600", g.UserIntegral)
	assert.Equal(t, int64(627), g.MemberNo)
	assert.Equal(t, "5", g.UserLevel.Level)
	assert.Equal(t, "LV.5", g.UserLevel.Segment)
	assert.Equal(t, int64(6000), g.UserLevel.LevelIntegral)
}

// TestBizErrorMsgGoldenVectors 覆盖服务端混发 msg/message 时的落值 (message:null 不应吞掉 msg)。
func TestBizErrorMsgGoldenVectors(t *testing.T) {
	vectors := []struct {
		raw     string
		code    int
		message string
		msg     string
	}{
		{`{"code":250,"msg":"风险提示文案"}`, 250, "", "风险提示文案"},
		{`{"code":301,"msg":"需要登录","message":null}`, 301, "", "需要登录"},
		{`{"code":301,"message":"need login","msg":"备用"}`, 301, "need login", "备用"},
		{`{"code":200,"message":""}`, 200, "", ""},
	}

	for _, v := range vectors {
		t.Run(v.raw, func(t *testing.T) {
			var like ResourceLikeResp
			require.NoError(t, json.Unmarshal([]byte(v.raw), &like))
			assert.Equal(t, v.code, like.Code)
			assert.Equal(t, v.message, like.Message)
			assert.Equal(t, v.msg, like.Msg)
		})
	}

	// 其余乐迷团外层结构体同样解析 msg
	var detail FansGroupDetailGetResp
	require.NoError(t, json.Unmarshal([]byte(`{"code":301,"msg":"需要登录"}`), &detail))
	assert.Equal(t, "需要登录", detail.Msg)

	var missions FansGroupMissionAllResp
	require.NoError(t, json.Unmarshal([]byte(`{"code":301,"msg":"需要登录"}`), &missions))
	assert.Equal(t, "需要登录", missions.Msg)

	var feed FansGroupFeedRecommendResp
	require.NoError(t, json.Unmarshal([]byte(`{"code":250,"msg":"风控"}`), &feed))
	assert.Equal(t, "风控", feed.Msg)

	var forward FansGroupMissionForwardProgressResp
	require.NoError(t, json.Unmarshal([]byte(`{"code":301,"msg":"需要登录"}`), &forward))
	assert.Equal(t, "需要登录", forward.Msg)
}
