// Copyright (c) 2026 chaunsin
// SPDX-License-Identifier: MIT

package proxy

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/stretchr/testify/require"
)

func TestBodyOmissionReason(t *testing.T) {
	t.Parallel()

	tests := []struct {
		contentType string
		path        string
		want        string
	}{
		{contentType: "audio/mpeg", path: "/song.mp3", want: "audio body omitted"},
		{contentType: "video/mp4", path: "/video.mp4", want: "video body omitted"},
		{contentType: "image/jpeg", path: "/cover.jpg", want: "image body omitted"},
		{contentType: "multipart/form-data; boundary=test", path: "/api/upload", want: "multipart body omitted"},
		{contentType: "text/event-stream", path: "/api/events", want: "streaming body omitted"},
		{contentType: "application/octet-stream", path: "/file", want: "binary body omitted"},
		{contentType: "application/octet-stream", path: "/api/blob", want: ""},
		{contentType: "application/zip", path: "/archive", want: "binary body omitted"},
		{contentType: "application/x-protobuf", path: "/api/data", want: "binary body omitted"},
	}
	for _, test := range tests {
		if got := bodyOmissionReason(test.contentType, test.path); got != test.want {
			t.Errorf("bodyOmissionReason(%q, %q) = %q, want %q", test.contentType, test.path, got, test.want)
		}
	}
}

func TestCaptureReadCloserFinalizesOnClose(t *testing.T) {
	t.Parallel()

	original := []byte("complete response")
	snapshots := make(chan bodySnapshot, 2)
	initial := newBodySnapshot(http.Header{"Content-Type": []string{"text/plain"}}, int64(len(original)))
	reader := newCaptureReadCloser(
		&eofWithDataReadCloser{data: original, terminalErr: io.EOF},
		&initial,
		int64(len(original)),
		func(snapshot bodySnapshot) { snapshots <- snapshot },
	)

	buffer := make([]byte, len(original))
	n, err := reader.Read(buffer)
	require.ErrorIs(t, err, io.EOF)
	require.Equal(t, len(original), n)
	require.Equal(t, original, buffer)
	require.Empty(t, snapshots, "response logging must not run in the Read hot path")

	require.NoError(t, reader.Close())

	snapshot := <-snapshots
	require.Equal(t, original, snapshot.raw)
	require.NoError(t, snapshot.captureErr)
	require.NoError(t, reader.Close())
	require.Empty(t, snapshots, "Close must finalize exactly once")
}

func TestCaptureReadCloserReportsEarlyClose(t *testing.T) {
	t.Parallel()

	snapshots := make(chan bodySnapshot, 1)
	initial := newBodySnapshot(http.Header{}, 6)
	reader := newCaptureReadCloser(
		io.NopCloser(bytes.NewReader([]byte("unread"))),
		&initial,
		64,
		func(snapshot bodySnapshot) { snapshots <- snapshot },
	)

	require.NoError(t, reader.Close())

	snapshot := <-snapshots
	require.ErrorIs(t, snapshot.captureErr, errBodyClosedBeforeEOF)
	require.Empty(t, snapshot.raw)
}

func TestCaptureReadCloserWaitsForInFlightRead(t *testing.T) {
	t.Parallel()

	original := []byte("bytes returned while closing")
	underlying := &closeUnblocksReadCloser{
		data:    original,
		started: make(chan struct{}),
		closed:  make(chan struct{}),
	}
	snapshots := make(chan bodySnapshot, 1)
	initial := newBodySnapshot(http.Header{}, int64(len(original)))
	reader := newCaptureReadCloser(
		underlying,
		&initial,
		int64(len(original)),
		func(snapshot bodySnapshot) { snapshots <- snapshot },
	)

	readResult := make(chan struct {
		body []byte
		err  error
	}, 1)
	go func() {
		buffer := make([]byte, len(original))

		n, err := reader.Read(buffer)
		readResult <- struct {
			body []byte
			err  error
		}{body: buffer[:n], err: err}
	}()

	<-underlying.started

	closeResult := make(chan error, 1)
	go func() { closeResult <- reader.Close() }()

	select {
	case err := <-closeResult:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not wait for the in-flight read")
	}

	result := <-readResult
	require.ErrorIs(t, result.err, io.EOF)
	require.Equal(t, original, result.body)

	snapshot := <-snapshots
	require.Equal(t, original, snapshot.raw)
	require.NoError(t, snapshot.captureErr)
}

func TestDecodeHTTPContent(t *testing.T) {
	t.Parallel()

	original := bytes.Repeat([]byte("decoded body "), 20)
	tests := []struct {
		name     string
		encoding string
		encode   func(*testing.T, []byte) []byte
	}{
		{
			name:     "gzip",
			encoding: "gzip",
			encode: func(t *testing.T, input []byte) []byte {
				t.Helper()

				var output bytes.Buffer

				writer := gzip.NewWriter(&output)
				_, err := writer.Write(input)
				require.NoError(t, err)
				require.NoError(t, writer.Close())
				return output.Bytes()
			},
		},
		{
			name:     "zlib deflate",
			encoding: "deflate",
			encode: func(t *testing.T, input []byte) []byte {
				t.Helper()

				var output bytes.Buffer

				writer := zlib.NewWriter(&output)
				_, err := writer.Write(input)
				require.NoError(t, err)
				require.NoError(t, writer.Close())
				return output.Bytes()
			},
		},
		{
			name:     "raw deflate",
			encoding: "deflate",
			encode: func(t *testing.T, input []byte) []byte {
				t.Helper()

				var output bytes.Buffer

				writer, err := flate.NewWriter(&output, flate.DefaultCompression)
				require.NoError(t, err)
				_, err = writer.Write(input)
				require.NoError(t, err)
				require.NoError(t, writer.Close())
				return output.Bytes()
			},
		},
		{
			name:     "brotli",
			encoding: "br",
			encode: func(t *testing.T, input []byte) []byte {
				t.Helper()

				var output bytes.Buffer

				writer := brotli.NewWriter(&output)
				_, err := writer.Write(input)
				require.NoError(t, err)
				require.NoError(t, writer.Close())
				return output.Bytes()
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			decoded, truncated, err := decodeHTTPContent(test.encode(t, original), test.encoding, 1<<20)
			require.NoError(t, err)
			require.False(t, truncated)
			require.Equal(t, original, decoded)
		})
	}
}

func TestDecodeHTTPContentLimitsExpandedBody(t *testing.T) {
	t.Parallel()

	var compressed bytes.Buffer

	writer := gzip.NewWriter(&compressed)
	_, err := writer.Write(bytes.Repeat([]byte("x"), 4096))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	decoded, truncated, err := decodeHTTPContent(compressed.Bytes(), "gzip", 128)
	require.NoError(t, err)
	require.True(t, truncated)
	require.Len(t, decoded, 128)
}

func TestDecodeHTTPContentFailureReturnsNoPartialData(t *testing.T) {
	t.Parallel()

	var compressed bytes.Buffer

	writer := gzip.NewWriter(&compressed)
	_, err := writer.Write([]byte("inner plaintext"))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	decoded, truncated, err := decodeHTTPContent(compressed.Bytes(), "unsupported, gzip", 1<<20)
	require.Error(t, err)
	require.False(t, truncated)
	require.Nil(t, decoded)
}

type eofWithDataReadCloser struct {
	data        []byte
	terminalErr error
	read        bool
}

func (r *eofWithDataReadCloser) Read(p []byte) (int, error) {
	if r.read {
		return 0, io.EOF
	}

	r.read = true
	return copy(p, r.data), r.terminalErr
}

func (*eofWithDataReadCloser) Close() error { return nil }

type closeUnblocksReadCloser struct {
	data    []byte
	started chan struct{}
	closed  chan struct{}
}

func (r *closeUnblocksReadCloser) Read(p []byte) (int, error) {
	close(r.started)
	<-r.closed
	return copy(p, r.data), io.EOF
}

func (r *closeUnblocksReadCloser) Close() error {
	close(r.closed)
	return nil
}
