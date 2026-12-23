// Copyright (c) 2026 chaunsin
// SPDX-License-Identifier: MIT

package eapi

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	vipCheckinHistoryDetailResponse = `{
		"code": 200,
		"data": {
			"recordId": 1,
			"userId": 2,
			"time": 1785913200098,
			"songSrc": 3,
			"showTag": null,
			"songInfo": {
				"songId": 4,
				"songName": "test song",
				"artistName": "test artist",
				"album": "test album",
				"cover": "https://example.test/cover.jpg",
				"artistIds": [5],
				"seq": 0
			},
			"wishWords": "test wish",
			"wishWordType": 3,
			"wishUserNickname": null,
			"periodDto": {
				"periodType": 3,
				"startTime": "1722527999000",
				"endTime": "1893427199000"
			},
			"monthCheckInTotalDay": 3,
			"surprisePkgVo": null,
			"monthCheckInPrizList": [{
				"prizeId": 6,
				"vipType": 2,
				"prizeType": 0,
				"day": 28,
				"prizeShowName": "VIP",
				"showSubTitle": "3 days",
				"unitNum": 3,
				"userPrizeRecordId": 0,
				"time": 0
			}],
			"sceneId": 66,
			"jumpUrl": "https://example.test/detail"
		},
		"message": ""
	}`
	vipMinideskCompactResponse = `{
		"code": 200,
		"data": {
			"text": null,
			"subText": "compact card",
			"redPrize": false,
			"redDay": true,
			"btnText": "view",
			"bgTexture": "",
			"signInfoList": [{
				"dayText": "5",
				"sign": false,
				"songCoverUrl": null,
				"signTime": 0,
				"today": true
			}]
		},
		"message": ""
	}`
	vipMinideskDetailResponse = `{
		"code": 200,
		"data": {
			"text": "monthly music sign",
			"subText": "detail card",
			"redPrize": false,
			"redDay": true,
			"btnText": "view",
			"bgTexture": "https://example.test/background.png",
			"signInfoList": [{
				"dayText": "5",
				"sign": true,
				"songCoverUrl": "https://example.test/song.jpg",
				"signTime": 1785859200000,
				"today": true
			}]
		},
		"message": ""
	}`
)

func TestVipTaskSignRequestContract(t *testing.T) {
	client, transport := newOfflineEAPIClient(t, encryptXeapiTestResponse(t, []byte(`{"code":200,"data":true,"message":""}`)))

	got, err := New(client).VipTaskSign(t.Context(), &VipTaskSignReq{})
	require.NoError(t, err)
	assert.Equal(t, http.StatusOK, got.Code)
	assert.True(t, got.Data)
	assert.Equal(t, "/eapi/vip-center-bff/task/sign", transport.path)
	assertEAPIResponseEncrypted(t, transport.payload, true)
	assert.NotContains(t, transport.payload, "isNew")
}

func TestVipCheckinHistoryDetailRequestContract(t *testing.T) {
	t.Run("by sign day time", func(t *testing.T) {
		client, transport := newOfflineEAPIClient(t, encryptXeapiTestResponse(t, []byte(vipCheckinHistoryDetailResponse)))

		got, err := New(client).VipCheckinHistoryDetail(t.Context(), &VipCheckinHistoryDetailReq{
			SignDayTime: "1785913200098",
			Type:        "1",
		})
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, got.Code)
		require.NotNil(t, got.Data.SongInfo)
		assert.Equal(t, "test song", got.Data.SongInfo.SongName)
		require.Len(t, got.Data.MonthCheckInPrizeList, 1)
		assert.Equal(t, int64(6), got.Data.MonthCheckInPrizeList[0].PrizeId)
		assert.Equal(t, "/eapi/vipnewcenter/app/level/user/checkin/history/detail", transport.path)
		assertEAPIResponseEncrypted(t, transport.payload, true)
		assertJSONStringField(t, transport.payload, "signDayTime", "1785913200098")
		assertJSONStringField(t, transport.payload, "type", "1")
	})

	t.Run("by record id", func(t *testing.T) {
		client, transport := newOfflineEAPIClient(t, encryptXeapiTestResponse(t, []byte(vipCheckinHistoryDetailResponse)))

		_, err := New(client).VipCheckinHistoryDetail(t.Context(), &VipCheckinHistoryDetailReq{
			Type:     "2",
			RecordId: "42",
		})
		require.NoError(t, err)
		assert.Equal(t, "/eapi/vipnewcenter/app/level/user/checkin/history/detail", transport.path)
		assertJSONStringField(t, transport.payload, "type", "2")
		assertJSONStringField(t, transport.payload, "recordId", "42")
		assert.NotContains(t, transport.payload, "signDayTime")
	})
}

func TestVipCheckinHistoryDetailValidation(t *testing.T) {
	tests := []struct {
		name    string
		req     VipCheckinHistoryDetailReq
		wantErr string
	}{
		{name: "missing type", req: VipCheckinHistoryDetailReq{}, wantErr: "type is empty"},
		{name: "missing sign day time", req: VipCheckinHistoryDetailReq{Type: "1"}, wantErr: "SignDayTime is empty"},
		{name: "missing record id", req: VipCheckinHistoryDetailReq{Type: "2"}, wantErr: "RecordId is empty"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, transport := newOfflineEAPIClient(t, nil)

			got, err := New(client).VipCheckinHistoryDetail(t.Context(), &tt.req)
			require.EqualError(t, err, tt.wantErr)
			assert.Nil(t, got)
			assert.Empty(t, transport.path)
		})
	}
}

func TestVipMinideskMusicSignPCRequestContract(t *testing.T) {
	t.Run("compact", func(t *testing.T) {
		client, transport := newOfflineEAPIClient(t, encryptXeapiTestResponse(t, []byte(vipMinideskCompactResponse)))

		got, err := New(client).VipMinideskMusicSignPC(t.Context(), &VipMinideskMusicSignPCReq{Type: 0})
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, got.Code)
		assert.Nil(t, got.Data.Text)
		require.Len(t, got.Data.SignInfoList, 1)
		assert.Nil(t, got.Data.SignInfoList[0].SongCoverUrl)
		assert.Equal(t, "/eapi/vipnewcenter/app/minidesk/music/sign/pc", transport.path)
		assertEAPIResponseEncrypted(t, transport.payload, true)
		assertJSONStringField(t, transport.payload, "type", "0")
	})

	t.Run("detail", func(t *testing.T) {
		client, transport := newOfflineEAPIClient(t, encryptXeapiTestResponse(t, []byte(vipMinideskDetailResponse)))

		got, err := New(client).VipMinideskMusicSignPC(t.Context(), &VipMinideskMusicSignPCReq{Type: 1})
		require.NoError(t, err)
		assert.Equal(t, http.StatusOK, got.Code)
		require.NotNil(t, got.Data.Text)
		assert.Equal(t, "monthly music sign", *got.Data.Text)
		require.Len(t, got.Data.SignInfoList, 1)
		require.NotNil(t, got.Data.SignInfoList[0].SongCoverUrl)
		assert.Equal(t, "https://example.test/song.jpg", *got.Data.SignInfoList[0].SongCoverUrl)
		assert.Equal(t, "/eapi/vipnewcenter/app/minidesk/music/sign/pc", transport.path)
		assertEAPIResponseEncrypted(t, transport.payload, true)
		assertJSONStringField(t, transport.payload, "type", "1")
	})
}
