// Copyright (c) 2024-2026 chaunsin
// SPDX-License-Identifier: MIT

package tag

import (
	"bufio"
	"errors"
	"fmt"
	"os"

	"github.com/go-flac/flacpicture/v2"
	"github.com/go-flac/flacvorbis/v2"
	"github.com/go-flac/go-flac/v2"
)

type Flac struct {
	filename string
	file     *os.File
	flac     *flac.File
	comment  *flacvorbis.MetaDataBlockVorbisComment
}

func NewFlac(filename string) (*Flac, error) {
	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}

	_flac, err := flac.ParseBytes(bufio.NewReader(file))
	if err != nil {
		_ = file.Close()
		return nil, fmt.Errorf("ParseBytes: %w", err)
	}

	// find the vorbisComment
	var block *flac.MetaDataBlock

	for _, m := range _flac.Meta {
		if m.Type == flac.VorbisComment {
			block = m
			break
		}
	}

	var comment *flacvorbis.MetaDataBlockVorbisComment
	if block != nil {
		comment, err = flacvorbis.ParseFromMetaDataBlock(*block)
		if err != nil {
			_ = file.Close()
			return nil, fmt.Errorf("ParseFromMetaDataBlock: %w", err)
		}
	} else {
		comment = flacvorbis.New()
	}

	f := Flac{
		filename: filename,
		file:     file,
		flac:     _flac,
		comment:  comment,
	}
	return &f, nil
}

func (f *Flac) SetCover(data []byte, mime string) error {
	picture, err := flacpicture.NewFromImageData(flacpicture.PictureTypeFrontCover, "Front cover", data, mime)
	if err != nil {
		return err
	}

	binary := picture.Marshal()
	f.flac.Meta = append(f.flac.Meta, &binary)
	return nil
}

func (f *Flac) SetCoverUrl(coverUrl string) error {
	// flacpicture.NewFromImageData()
	picture := &flacpicture.MetadataBlockPicture{
		PictureType: flacpicture.PictureTypeFrontCover,
		MIME:        "-->",
		Description: "Front cover",
		ImageData:   []byte(coverUrl),
	}
	data := picture.Marshal()
	f.flac.Meta = append(f.flac.Meta, &data)
	return nil
}

func (f *Flac) SetTitle(title string) error {
	return f.addTag(flacvorbis.FIELD_TITLE, title)
}

func (f *Flac) SetAlbum(album string) error {
	return f.addTag(flacvorbis.FIELD_ALBUM, album)
}

func (f *Flac) SetArtist(artists []string) error {
	return f.addTag(flacvorbis.FIELD_ARTIST, artists...)
}

func (f *Flac) SetComment(comment string) error {
	return f.addTag(flacvorbis.FIELD_DESCRIPTION, comment)
}

// SetLyrics set lyrics
// Compatibility: LYRICS is not standard tag，de facto standard。
// see: https://datatracker.ietf.org/doc/html/rfc9639.html#name-security-considerations
func (f *Flac) SetLyrics(lyrics string) error {
	return f.addTag("LYRICS", lyrics)
}

func (f *Flac) Save() error {
	defer func() { _ = f.Close() }()

	block := f.comment.Marshal()
	f.setVorbisCommentMeta(&block)

	stat, err := f.file.Stat()
	if err != nil {
		return err
	}

	tmpName := f.filename + "-tmp"

	temp, err := os.OpenFile(tmpName, os.O_RDWR|os.O_CREATE|os.O_EXCL, stat.Mode())
	if err != nil {
		return err
	}

	// 写入到临时文件中
	if _, err := f.flac.WriteTo(temp); err != nil {
		_ = temp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("WriteTo: %w", err)
	}

	// 显式关闭临时文件, 避免 Windows 上无法重命名.
	if err := temp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}

	// 关闭打开的源文件
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}

	// 替换掉源文件
	if err := os.Rename(tmpName, f.filename); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("rename: %w", err)
	}
	return nil
}

func (f *Flac) Close() error {
	if f.file == nil {
		return nil
	}

	if err := f.file.Close(); err != nil && !errors.Is(err, os.ErrClosed) {
		return err
	}
	return nil
}

func (f *Flac) addTag(key string, values ...string) error {
	old, err := f.comment.Get(key)
	if err != nil {
		return err
	}

	if len(old) == 0 {
		for _, val := range values {
			if err := f.comment.Add(key, val); err != nil {
				return err
			}
		}
	}
	return nil
}

func (f *Flac) setVorbisCommentMeta(block *flac.MetaDataBlock) {
	idx := -1

	for i, metadata := range f.flac.Meta {
		if metadata.Type == flac.VorbisComment {
			idx = i
			break
		}
	}

	if idx == -1 {
		f.flac.Meta = append(f.flac.Meta, block)
	} else {
		f.flac.Meta[idx] = block
	}
}
