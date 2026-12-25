// Copyright (c) 2026 chaunsin
// SPDX-License-Identifier: MIT

package eapi

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/chaunsin/netease-cloud-music/api"
	"github.com/chaunsin/netease-cloud-music/pkg/cookie"
	"github.com/chaunsin/netease-cloud-music/pkg/log"
)

type eventUploadTestTransport struct {
	t     *testing.T
	reply func(path string) string
}

func (tr *eventUploadTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Body != nil {
		_, _ = io.Copy(io.Discard, req.Body)
	}

	raw := tr.reply(req.URL.Path)

	var body []byte
	if strings.HasPrefix(req.URL.Path, "/eapi/") {
		body = encryptXeapiTestResponse(tr.t, []byte(raw))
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

func TestEventUploadImageBizError(t *testing.T) {
	imgPath := filepath.Join(t.TempDir(), "cover.jpg")
	require.NoError(t, os.WriteFile(imgPath, []byte("fake-jpeg-data"), 0o600))

	tests := []struct {
		name        string
		tokenBody   string
		imgInfoBody string
		wantOp      string
		wantCode    int64
		wantMessage string
		wantMsg     string
		wantErrText string
	}{
		{
			name:        "nos token 301 preserves msg when message is null",
			tokenBody:   `{"code":301,"msg":"需要登录","message":null}`,
			wantOp:      "get nos token",
			wantCode:    301,
			wantMessage: "",
			wantMsg:     "需要登录",
			wantErrText: "get nos token failed: code=301, msg=需要登录",
		},
		{
			name:        "event img info 301 preserves msg",
			tokenBody:   `{"code":200,"result":{"bucket":"b","objectKey":"k","token":"t","docId":"d"}}`,
			imgInfoBody: `{"code":301,"msg":"需要登录"}`,
			wantOp:      "get event img info",
			wantCode:    301,
			wantMessage: "",
			wantMsg:     "需要登录",
			wantErrText: "get event img info failed: code=301, msg=需要登录",
		},
		{
			name:        "prefers message over msg when both present",
			tokenBody:   `{"code":250,"message":"上传受限","msg":"备用"}`,
			wantOp:      "get nos token",
			wantCode:    250,
			wantMessage: "上传受限",
			wantMsg:     "备用",
			wantErrText: "get nos token failed: code=250, msg=上传受限",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			home := t.TempDir()
			logger := log.New(&log.Config{Level: "error"})
			cli, err := api.NewClient(&api.Config{
				Timeout: time.Second,
				HomeDir: home,
				Cookie:  cookie.Config{Filepath: filepath.Join(home, "cookie.json"), Interval: 0},
			}, logger)
			require.NoError(t, err)
			t.Cleanup(func() {
				require.NoError(t, cli.Close(context.Background()))
				require.NoError(t, logger.Close())
			})

			cli.SetTransport(&eventUploadTestTransport{
				t: t,
				reply: func(p string) string {
					switch p {
					case "/lbs":
						return `{"upload":["http://nos.fake"]}`
					case "/eapi/nos/token/alloc":
						return tt.tokenBody
					case "/eapi/upload/event/img/v1":
						return tt.imgInfoBody
					default:
						return `{"code":200}`
					}
				},
			})

			_, err = New(cli).EventUploadImage(context.Background(), imgPath)
			require.Error(t, err)

			var biz *BizError
			require.True(t, errors.As(err, &biz))
			assert.Equal(t, tt.wantOp, biz.Op)
			assert.Equal(t, tt.wantCode, biz.Code)
			assert.Equal(t, tt.wantMessage, biz.Message)
			assert.Equal(t, tt.wantMsg, biz.Msg)
			assert.Equal(t, tt.wantErrText, err.Error())
		})
	}
}
