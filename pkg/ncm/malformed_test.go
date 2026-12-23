// Copyright (c) 2024-2026 chaunsin
// SPDX-License-Identifier: MIT

package ncm

import (
	"bytes"
	"crypto/aes"
	"encoding/base64"
	"encoding/binary"
	"io"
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

func TestDecodeKeyRejectsShortKeyRead(t *testing.T) {
	t.Parallel()

	var buf []byte

	buf = append(buf, "CTENFDAM"...)
	buf = append(buf, 0x00, 0x00)
	buf = binary.LittleEndian.AppendUint32(buf, 32) // key length larger than data
	buf = append(buf, bytes.Repeat([]byte{0x01}, 8)...)

	reader := &shortReadSeeker{ReadSeeker: bytes.NewReader(buf), max: 3}

	_, err := DecodeKey(reader)
	require.ErrorContains(t, err, "read key")
}

func TestDecodeMetaRejectsShortMetadataRead(t *testing.T) {
	t.Parallel()

	var buf []byte

	buf = append(buf, "CTENFDAM"...)
	buf = append(buf, 0x00, 0x00)
	buf = binary.LittleEndian.AppendUint32(buf, 0)  // key length
	buf = binary.LittleEndian.AppendUint32(buf, 64) // metadata length larger than data
	buf = append(buf, "1234567890"...)

	reader := &shortReadSeeker{ReadSeeker: bytes.NewReader(buf), max: 4}

	_, err := DecodeMeta(reader)
	require.ErrorContains(t, err, "read.metadata")
}

func TestFromReadSeekerRejectsShortMetadataRead(t *testing.T) {
	t.Parallel()

	buf := encryptTestNCMKey(t)
	buf = binary.LittleEndian.AppendUint32(buf, 64) // metadata length larger than data
	buf = append(buf, "1234567890"...)

	reader := &shortReadSeeker{ReadSeeker: bytes.NewReader(buf), max: 4}

	_, err := FromReadSeeker(reader)
	require.ErrorContains(t, err, "metadata")
	require.ErrorContains(t, err, "unexpected EOF")
}

func TestDecodeMetaRejectsEmptyMetadataObject(t *testing.T) {
	t.Parallel()

	for _, mt := range []string{"music", "dj"} {
		t.Run(mt, func(t *testing.T) {
			t.Parallel()

			var buf []byte

			buf = append(buf, "CTENFDAM"...)
			buf = append(buf, 0x00, 0x00)
			buf = binary.LittleEndian.AppendUint32(buf, 0) // key length
			buf = append(buf, encryptTestMetadata(t, mt, "{}")...)

			_, err := DecodeMeta(bytes.NewReader(buf))
			require.ErrorContains(t, err, "empty ncm metadata")
		})
	}
}

func TestFromReadSeekerRejectsEmptyMetadataObject(t *testing.T) {
	t.Parallel()

	for _, mt := range []string{"music", "dj"} {
		t.Run(mt, func(t *testing.T) {
			t.Parallel()

			buf := encryptTestNCMKey(t)
			buf = append(buf, encryptTestMetadata(t, mt, "{}")...)
			buf = append(buf, make([]byte, 13)...) // 9 bytes gap/crc + 4 bytes zero image length

			_, err := FromReadSeeker(bytes.NewReader(buf))
			require.ErrorContains(t, err, "empty ncm metadata")
		})
	}
}

func TestAudioFormat(t *testing.T) {
	t.Parallel()

	var meta *Metadata
	require.Equal(t, "mp3", meta.AudioFormat())

	meta = new(Metadata)
	meta.mt = MetadataTypeDJ
	meta.dj = new(MetadataDJ)
	meta.dj.MainMusic.Format = " FLAC "
	require.Equal(t, "flac", meta.AudioFormat())

	meta.mt = MetadataTypeMusic
	meta.music = new(MetadataMusic)

	for format, want := range map[string]string{"": "mp3", "../mp3": "mp3", "abcdefghi": "mp3"} {
		meta.music.Format = format
		require.Equal(t, want, meta.AudioFormat(), format)
	}
}

func TestDeclaredLengthLimits(t *testing.T) {
	t.Parallel()

	key := binary.LittleEndian.AppendUint32([]byte("CTENFDAM\x00\x00"), maxKeyLen+1)
	_, err := DecodeKey(bytes.NewReader(key))
	require.ErrorContains(t, err, "invalid ncm key length")

	meta := binary.LittleEndian.AppendUint32(encryptTestNCMKey(t), maxMetaLen+1)
	_, err = DecodeMeta(bytes.NewReader(meta))
	require.ErrorContains(t, err, "invalid ncm metadata length")
	_, err = FromReadSeeker(bytes.NewReader(meta))
	require.ErrorContains(t, err, "invalid ncm metadata length")
}

func TestTruncatedCover(t *testing.T) {
	t.Parallel()

	header := append(encryptTestNCMKey(t), make([]byte, 13)...)
	for _, size := range []uint32{1, 9} {
		data := binary.LittleEndian.AppendUint32(header, size)
		data = append(data, pngPrefix...)
		require.Error(t, DecodeCover(bytes.NewReader(data), io.Discard))

		_, err := FromReadSeeker(bytes.NewReader(data))
		require.Error(t, err)
	}
}

func TestCoverShortReadsPreserveAudioOffset(t *testing.T) {
	t.Parallel()

	header := append(encryptTestNCMKey(t), make([]byte, 13)...)
	data := binary.LittleEndian.AppendUint32(header, 8)
	data = append(data, pngPrefix...)
	data = append(data, 0x42)
	reader := &shortReadSeeker{ReadSeeker: bytes.NewReader(data), max: 2}

	n, err := FromReadSeeker(reader)
	require.NoError(t, err)
	require.Equal(t, int64(len(data)-1), n.musicOffset)

	var buf bytes.Buffer
	require.NoError(t, n.DecodeCover(&buf))
	require.Equal(t, pngPrefix, buf.Bytes())
	buf.Reset()
	require.NoError(t, DecodeCover(reader, &buf))
	require.Equal(t, pngPrefix, buf.Bytes())
}

// encryptTestNCMKey builds an NCM header whose key block decrypts to a valid
// key box, so tests can drive FromReadSeeker past key decoding.
func encryptTestNCMKey(t *testing.T) []byte {
	t.Helper()

	block, err := aes.NewCipher(aesCoreKey)
	require.NoError(t, err)

	// 17-byte prefix + 15 key bytes + 16 bytes of PKCS#7 padding.
	plain := append([]byte("neteasecloudmusic"), bytes.Repeat([]byte{0x01}, 15)...)
	plain = append(plain, bytes.Repeat([]byte{aes.BlockSize}, aes.BlockSize)...)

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
	return append(buf, cipherText...)
}

// encryptTestMetadata encodes mt:payload the same way real NCM files store it.
func encryptTestMetadata(t *testing.T, mt, payload string) []byte {
	t.Helper()

	block, err := aes.NewCipher(aesModifyKey)
	require.NoError(t, err)

	plain := []byte(mt + ":" + payload)
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	plain = append(plain, bytes.Repeat([]byte{byte(pad)}, pad)...)

	cipherText := make([]byte, len(plain))

	for i := 0; i < len(plain); i += aes.BlockSize {
		block.Encrypt(cipherText[i:i+aes.BlockSize], plain[i:i+aes.BlockSize])
	}

	meta := []byte("163 key(Don't modify):" + base64.StdEncoding.EncodeToString(cipherText))
	for i := range meta {
		meta[i] ^= 0x63
	}

	var buf []byte

	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(meta)))
	return append(buf, meta...)
}
