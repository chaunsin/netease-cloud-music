// Copyright (c) 2024-2026 chaunsin
// SPDX-License-Identifier: MIT

package ncm

import (
	"bytes"
	"crypto/aes"
	"encoding/binary"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPKCS7UnPaddingRejectsMalformedInput(t *testing.T) {
	t.Parallel()

	cases := map[string][]byte{
		"empty":            nil,
		"zero padding":     {0x00},
		"padding too big":  {0x05},
		"padding mismatch": {0x01, 0x01, 0x02},
	}

	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := pkcs7UnPadding(src)
			require.Error(t, err)
		})
	}

	plain, err := pkcs7UnPadding([]byte{0x01, 0x02, 0x02, 0x02})
	require.NoError(t, err)
	require.Equal(t, []byte{0x01, 0x02}, plain)
}

func TestReadUint32RejectsShortRead(t *testing.T) {
	t.Parallel()

	_, err := readUint32(make([]byte, 4), bytes.NewReader([]byte{0x01, 0x02, 0x03}))
	require.Error(t, err)

	value, err := readUint32(make([]byte, 4), bytes.NewReader([]byte{0x01, 0x02, 0x03, 0x04}))
	require.NoError(t, err)
	require.Equal(t, uint32(0x04030201), value)
}

// TestDecodeKeyRejectsTruncatedKeyMaterial feeds a key block that decrypts to
// fewer than 17 bytes, i.e. shorter than the "neteasecloudmusic" prefix that
// decodeKey strips before building the key box.
func TestDecodeKeyRejectsTruncatedKeyMaterial(t *testing.T) {
	t.Parallel()

	block, err := aes.NewCipher(aesCoreKey)
	require.NoError(t, err)

	plain := make([]byte, aes.BlockSize)
	plain[aes.BlockSize-1] = 0x01 // decrypts to a 15-byte payload

	cipherText := make([]byte, aes.BlockSize)
	block.Encrypt(cipherText, plain)

	for i := range cipherText {
		cipherText[i] ^= 0x64
	}

	var buf []byte

	buf = append(buf, "CTENFDAM"...)
	buf = append(buf, 0x00, 0x00)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(cipherText)))
	buf = append(buf, cipherText...)

	_, err = DecodeKey(bytes.NewReader(buf))
	require.ErrorContains(t, err, "invalid ncm key length")
}

// TestDecodeKeyRejectsPrefixOnlyKeyMaterial covers a key that decrypts to
// exactly the 17-byte prefix, leaving no key bytes for buildKeyBox.
func TestDecodeKeyRejectsPrefixOnlyKeyMaterial(t *testing.T) {
	t.Parallel()

	block, err := aes.NewCipher(aesCoreKey)
	require.NoError(t, err)

	// 17 payload bytes + 15 bytes of PKCS#7 padding (0x0f) = two blocks.
	plain := append([]byte("neteasecloudmusic"), bytes.Repeat([]byte{0x0f}, 15)...)
	cipherText := make([]byte, len(plain))

	for i := 0; i < len(plain); i += aes.BlockSize {
		block.Encrypt(cipherText[i:i+aes.BlockSize], plain[i:i+aes.BlockSize])
	}

	for i := range cipherText {
		cipherText[i] ^= 0x64
	}

	var buf []byte

	buf = append(buf, "CTENFDAM"...)
	buf = append(buf, 0x00, 0x00)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(cipherText)))
	buf = append(buf, cipherText...)

	_, err = DecodeKey(bytes.NewReader(buf))
	require.ErrorContains(t, err, "invalid ncm key length")
}

func TestDecodeMetaRejectsShortMetadata(t *testing.T) {
	t.Parallel()

	var buf []byte

	buf = append(buf, "CTENFDAM"...)
	buf = append(buf, 0x00, 0x00)
	buf = binary.LittleEndian.AppendUint32(buf, 0)  // key length
	buf = binary.LittleEndian.AppendUint32(buf, 10) // metadata length
	buf = append(buf, "1234567890"...)

	_, err := DecodeMeta(bytes.NewReader(buf))
	require.ErrorContains(t, err, "invalid ncm metadata length")
}
