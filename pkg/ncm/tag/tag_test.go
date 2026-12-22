// Copyright (c) 2024-2026 chaunsin
// SPDX-License-Identifier: MIT

package tag

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTagClose(t *testing.T) {
	t.Parallel()
	require.NoError(t, new(Mp3).Close())
	require.NoError(t, new(Flac).Close())

	dir := t.TempDir()
	path := filepath.Join(dir, "audio.mp3")
	require.NoError(t, os.WriteFile(path, make([]byte, 32), 0o600))

	m, err := NewMp3(path)
	require.NoError(t, err)
	require.NoError(t, m.SetTitle("title"))
	require.NoError(t, m.Save())
	require.ErrorIs(t, m.tag.Close(), os.ErrClosed)
	require.NoError(t, m.Close())
	require.NoError(t, m.Close())
}

func TestFlacSaveClosesFile(t *testing.T) {
	t.Parallel()

	for _, collision := range []bool{false, true} {
		path := filepath.Join(t.TempDir(), "audio.flac")
		// Last metadata block: 34 bytes of STREAMINFO, then a frame sync code.
		data := append([]byte("fLaC\x80\x00\x00\x22"), make([]byte, 34)...)
		data = append(data, 0xff, 0xf8)
		require.NoError(t, os.WriteFile(path, data, 0o600))

		f, err := NewFlac(path)
		require.NoError(t, err)

		if collision {
			require.NoError(t, os.WriteFile(path+"-tmp", []byte("existing"), 0o600))
			require.ErrorIs(t, f.Save(), os.ErrExist)

			got, readErr := os.ReadFile(path + "-tmp")
			require.NoError(t, readErr)
			require.Equal(t, "existing", string(got))
		} else {
			require.NoError(t, f.Save())
		}

		require.ErrorIs(t, f.file.Close(), os.ErrClosed)
		require.NoError(t, f.Close())
		require.NoError(t, f.Close())
	}
}

func TestMp3SaveFailureClosesFile(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "audio.mp3")
	require.NoError(t, os.WriteFile(path, make([]byte, 32), 0o600))
	// Block id3v2's temporary output without changing the original file.
	require.NoError(t, os.Mkdir(path+"-id3v2", 0o700))

	m, err := NewMp3(path)
	require.NoError(t, err)
	require.Error(t, m.Save())
	require.ErrorIs(t, m.tag.Close(), os.ErrClosed)
	require.NoError(t, m.Close())
}
