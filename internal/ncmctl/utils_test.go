// Copyright (c) 2026 chaunsin
// SPDX-License-Identifier: MIT

package ncmctl

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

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
