// Copyright (c) 2026 chaunsin
// SPDX-License-Identifier: MIT

package weapi

import (
	"bytes"
	"io"
	"net/http"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	weapiVipCheckinHistoryDetailResponse = `{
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
	weapiVipMinideskCompactResponse = `{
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
	weapiVipMinideskDetailResponse = `{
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

type vipWEAPITransport struct {
	body  []byte
	path  string
	host  string
	query url.Values
	form  url.Values
}

func (t *vipWEAPITransport) RoundTrip(request *http.Request) (*http.Response, error) {
	body, err := io.ReadAll(request.Body)
	if err != nil {
		return nil, err
	}

	form, err := url.ParseQuery(string(body))
	if err != nil {
		return nil, err
	}

	t.path = request.URL.Path
	t.host = request.URL.Host
	t.query = request.URL.Query()
	t.form = form
	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        make(http.Header),
		Body:          io.NopCloser(bytes.NewReader(t.body)),
		ContentLength: int64(len(t.body)),
		Request:       request,
	}, nil
}

func TestVipTaskSignRequestContract(t *testing.T) {
	tests := []struct {
		name      string
		req       VipTaskSignReq
		wantIsNew string
	}{
		{name: "omit isNew", req: VipTaskSignReq{}, wantIsNew: ""},
		{name: "explicit isNew", req: VipTaskSignReq{IsNew: "1"}, wantIsNew: "1"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			request, transport := newVipWEAPI(t, `{"code":200,"data":true,"message":""}`)

			got, err := request.VipTaskSign(t.Context(), &tt.req)
			require.NoError(t, err)
			assert.Equal(t, int64(http.StatusOK), got.Code)
			assert.True(t, got.Data)
			assert.Equal(t, "/weapi/vip-center-bff/task/sign", transport.path)
			assert.Equal(t, "interface3.music.163.com", transport.host)
			assert.Equal(t, tt.wantIsNew, transport.query.Get("isNew"))
			assert.NotEmpty(t, transport.form.Get("params"))
			assert.NotEmpty(t, transport.form.Get("encSecKey"))
		})
	}
}

func TestVipCheckinHistoryDetailRequestContract(t *testing.T) {
	request, transport := newVipWEAPI(t, weapiVipCheckinHistoryDetailResponse)

	got, err := request.VipCheckinHistoryDetail(t.Context(), &VipCheckinHistoryDetailReq{
		SignDayTime: "1785913200098",
		Type:        "1",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(http.StatusOK), got.Code)
	require.NotNil(t, got.Data.SongInfo)
	assert.Equal(t, "test song", got.Data.SongInfo.SongName)
	require.Len(t, got.Data.MonthCheckInPrizeList, 1)
	assert.Equal(t, int64(6), got.Data.MonthCheckInPrizeList[0].PrizeId)
	assert.Equal(t, "/weapi/vipnewcenter/app/level/user/checkin/history/detail", transport.path)
	assert.Equal(t, "interface3.music.163.com", transport.host)
	assert.Empty(t, transport.query)
	assert.NotEmpty(t, transport.form.Get("params"))
	assert.NotEmpty(t, transport.form.Get("encSecKey"))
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
			request, transport := newVipWEAPI(t, `{"code":200}`)

			got, err := request.VipCheckinHistoryDetail(t.Context(), &tt.req)
			require.EqualError(t, err, tt.wantErr)
			assert.Nil(t, got)
			assert.Empty(t, transport.path)
		})
	}
}

func TestVipMinideskMusicSignPCRequestContract(t *testing.T) {
	t.Run("compact", func(t *testing.T) {
		request, transport := newVipWEAPI(t, weapiVipMinideskCompactResponse)

		got, err := request.VipMinideskMusicSignPC(t.Context(), &VipMinideskMusicSignPCReq{Type: 0})
		require.NoError(t, err)
		assert.Equal(t, int64(http.StatusOK), got.Code)
		assert.Nil(t, got.Data.Text)
		require.Len(t, got.Data.SignInfoList, 1)
		assert.Nil(t, got.Data.SignInfoList[0].SongCoverUrl)
		assert.Equal(t, "/weapi/vipnewcenter/app/minidesk/music/sign/pc", transport.path)
		assert.Equal(t, "interface3.music.163.com", transport.host)
		assert.Empty(t, transport.query)
		assert.NotEmpty(t, transport.form.Get("params"))
	})

	t.Run("detail", func(t *testing.T) {
		request, transport := newVipWEAPI(t, weapiVipMinideskDetailResponse)

		got, err := request.VipMinideskMusicSignPC(t.Context(), &VipMinideskMusicSignPCReq{Type: 1})
		require.NoError(t, err)
		assert.Equal(t, int64(http.StatusOK), got.Code)
		require.NotNil(t, got.Data.Text)
		assert.Equal(t, "monthly music sign", *got.Data.Text)
		require.Len(t, got.Data.SignInfoList, 1)
		require.NotNil(t, got.Data.SignInfoList[0].SongCoverUrl)
		assert.Equal(t, "https://example.test/song.jpg", *got.Data.SignInfoList[0].SongCoverUrl)
		assert.Equal(t, "/weapi/vipnewcenter/app/minidesk/music/sign/pc", transport.path)
		assert.Equal(t, "interface3.music.163.com", transport.host)
		assert.Empty(t, transport.query)
		assert.NotEmpty(t, transport.form.Get("params"))
	})
}

func newVipWEAPI(t *testing.T, response string) (*Api, *vipWEAPITransport) {
	t.Helper()

	request := newOfflineWEAPI(t)
	transport := &vipWEAPITransport{body: []byte(response)}
	request.client.SetTransport(transport)
	return request, transport
}
