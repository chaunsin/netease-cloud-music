// Copyright (c) 2026 chaunsin
// SPDX-License-Identifier: MIT

package ncmctl

import (
	"bytes"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCopyWithSHA256(t *testing.T) {
	t.Parallel()

	var dst bytes.Buffer

	n, digest, err := copyWithSHA256(&dst, strings.NewReader("abc"))
	require.NoError(t, err)
	assert.Equal(t, int64(3), n)
	assert.Equal(t, "abc", dst.String())
	assert.Equal(t, "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad", digest)

	src := io.MultiReader(strings.NewReader("abc"), iotest.ErrReader(io.ErrUnexpectedEOF))
	n, digest, err = copyWithSHA256(io.Discard, src)
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
	assert.Equal(t, int64(3), n)
	assert.Empty(t, digest)
}

func TestRelativePathDepth(t *testing.T) {
	t.Parallel()

	tests := map[string]int{
		".":       0,
		"artist":  1,
		"a/b":     2,
		"a/b/c":   3,
		"a/b/c/d": 4,
	}

	for path, want := range tests {
		assert.Equal(t, want, relativePathDepth(path), path)
	}
}

func TestReserveOutputPath(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	first, err := reserveOutputPath(dir, "song", "mp3")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "song.mp3"), first)

	second, err := reserveOutputPath(dir, "song", "mp3")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "song(1).mp3"), second)

	third, err := reserveOutputPath(dir, "song", "mp3")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "song(2).mp3"), third)

	for _, path := range []string{first, second, third} {
		assert.FileExists(t, path)
	}
}

func TestConcurrentOutputReservations(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	type result struct {
		path string
		err  error
	}

	const workers = 12

	results := make(chan result, workers)
	start := make(chan struct{})

	for range workers {
		go func() {
			<-start

			path, err := reserveOutputPath(dir, "song", "flac")
			results <- result{path: path, err: err}
		}()
	}

	close(start)

	seen := make(map[string]bool)

	for range workers {
		r := <-results
		require.NoError(t, r.err)
		assert.False(t, seen[r.path], r.path)
		seen[r.path] = true
	}
}
