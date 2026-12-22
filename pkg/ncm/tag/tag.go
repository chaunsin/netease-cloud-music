// Copyright (c) 2024-2026 chaunsin
// SPDX-License-Identifier: MIT

package tag

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/chaunsin/netease-cloud-music/pkg/ncm"
)

const (
	audioFormatMp3  = "mp3"
	audioFormatFlac = "flac"
	audioFormatWav  = "wav"
)

// Tagger interface for both mp3 and flac.
type Tagger interface {
	SetCover(buf []byte, mime string) error
	SetCoverUrl(coverUrl string) error
	SetTitle(string) error
	SetAlbum(string) error
	SetArtist([]string) error
	SetComment(string) error
	SetLyrics(string) error
	Save() error // must be called
}

func New(filename, format string) (Tagger, error) {
	var (
		tagger Tagger
		err    error
	)

	switch strings.ToLower(format) {
	case audioFormatMp3:
		tagger, err = NewMp3(filename)
	case audioFormatFlac:
		tagger, err = NewFlac(filename)
	case audioFormatWav:
		// tagger, err = NewWAV(filename)
		err = fmt.Errorf("format: %s is not supportted", format)
	default:
		err = fmt.Errorf("format: %s is not supportted", format)
	}
	return tagger, err
}

func NewFromNCM(n *ncm.NCM, filename string) error {
	mata := n.Metadata()
	if mata == nil {
		return errors.New("ncm.Metadata() is nil")
	}

	var data *ncm.MetadataMusic

	switch mata.GetType() {
	case ncm.MetadataTypeMusic:
		data = mata.GetMusic()
		if data == nil {
			return errors.New("ncm metadata music is nil")
		}
	case ncm.MetadataTypeDJ:
		dj := mata.GetDJ()
		if dj == nil {
			return errors.New("ncm metadata dj is nil")
		}
		data = &dj.MainMusic
	default:
		return fmt.Errorf("cover type %s is not supportted", mata.GetType())
	}

	tagger, err := New(filename, mata.AudioFormat())
	if err != nil {
		return err
	}

	closeOnError := func() {
		if closer, ok := tagger.(io.Closer); ok {
			_ = closer.Close()
		}
	}

	img := new(bytes.Buffer)
	if err := n.DecodeCover(img); err != nil {
		closeOnError()
		return fmt.Errorf("DecodeCover: %w", err)
	}

	if err := SetMetadata(tagger, img.Bytes(), data); err != nil {
		closeOnError()
		return fmt.Errorf("SetMetadata: %w", err)
	}
	return nil
}

func SetMetadata(tag Tagger, imgData []byte, meta *ncm.MetadataMusic) error {
	if imgData == nil && meta.AlbumPic != "" {
		coverData, err := fetchUrl(meta.AlbumPic)
		if err != nil {
			log.Printf("[ncm] fetch %s err:%s", meta.AlbumPic, err)
		} else {
			imgData = coverData
		}
	}

	if len(imgData) > 0 {
		mime := ncm.DetectCoverType(imgData).MIME()
		if err := tag.SetCover(imgData, mime); err != nil {
			return fmt.Errorf("SetCover(%v): %w", mime, err)
		}
	}

	if meta.AlbumPic != "" {
		if err := tag.SetCoverUrl(meta.AlbumPic); err != nil {
			return fmt.Errorf("SetCoverUrl: %w", err)
		}
	}

	if meta.Name != "" {
		if err := tag.SetTitle(meta.Name); err != nil {
			return fmt.Errorf("SetTitle: %w", err)
		}
	}

	if meta.Album != "" {
		if err := tag.SetAlbum(meta.Album); err != nil {
			return fmt.Errorf("SetAlbum: %w", err)
		}
	}

	if meta.Comment != "" {
		if err := tag.SetComment(meta.Comment); err != nil {
			return fmt.Errorf("SetComment: %w", err)
		}
	}

	artists := make([]string, 0)
	for _, artist := range meta.Artists {
		artists = append(artists, artist.Name)
	}

	if len(artists) > 0 {
		if err := tag.SetArtist(artists); err != nil {
			return fmt.Errorf("SetArtist: %w", err)
		}
	}
	return tag.Save()
}

func fetchUrl(url string) ([]byte, error) {
	req, err := http.NewRequest(http.MethodGet, url, http.NoBody)
	if err != nil {
		return nil, err
	}

	client := http.Client{
		Timeout: 30 * time.Second,
	}

	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}

	if res.StatusCode != http.StatusOK {
		if err := res.Body.Close(); err != nil {
			return nil, fmt.Errorf("close album pic response: %w", err)
		}
		return nil, fmt.Errorf("failed to download album pic: remote returned %d", res.StatusCode)
	}

	data, readErr := io.ReadAll(res.Body)
	closeErr := res.Body.Close()

	if readErr != nil {
		return nil, readErr
	}

	if closeErr != nil {
		return nil, fmt.Errorf("close album pic response: %w", closeErr)
	}
	return data, nil
}
