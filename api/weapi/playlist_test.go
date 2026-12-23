// Copyright (c) 2024-2026 chaunsin
// SPDX-License-Identifier: MIT

package weapi

import (
	"bytes"
	"io"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type recordingPlaylistTransport struct {
	rawQuery string
}

func (t *recordingPlaylistTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.Body != nil {
		if _, err := io.Copy(io.Discard, request.Body); err != nil {
			return nil, err
		}
	}

	t.rawQuery = request.URL.RawQuery
	body := []byte(`{"code":200,"playlist":{"id":5,"name":"mine","trackCount":1,"trackIds":[{"id":9}]}}`)
	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        make(http.Header),
		Body:          io.NopCloser(bytes.NewReader(body)),
		ContentLength: int64(len(body)),
		Request:       request,
	}, nil
}

func TestPlaylistDetailSendsQueryParameters(t *testing.T) {
	request := newOfflineWEAPI(t)
	transport := &recordingPlaylistTransport{}
	request.client.SetTransport(transport)

	reply, err := request.PlaylistDetail(t.Context(), &PlaylistDetailReq{Id: "5"})
	require.NoError(t, err)
	assert.Equal(t, int64(5), reply.Playlist.Id)
	assert.Equal(t, "id=5&n=100000&s=8", transport.rawQuery)

	reply, err = request.PlaylistDetail(t.Context(), &PlaylistDetailReq{Id: "5", N: "20", S: "2"})
	require.NoError(t, err)
	assert.Equal(t, int64(5), reply.Playlist.Id)
	assert.Equal(t, "id=5&n=20&s=2", transport.rawQuery)
}

func TestPlaylist(t *testing.T) {
	cli := newLiveWEAPI(t)

	req := PlaylistReq{
		Uid:    "1289504343",
		Offset: "",
		Limit:  "30",
	}
	got, err := cli.Playlist(t.Context(), &req)
	require.NoError(t, err)
	t.Logf("Playlist: %+v\n", got)
}
