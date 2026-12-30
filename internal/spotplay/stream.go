package spotplay

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"strings"

	librespot "github.com/devgianlu/go-librespot"
	librespotaudio "github.com/devgianlu/go-librespot/audio"
	downloadpb "github.com/devgianlu/go-librespot/proto/spotify/download"
	extmetadatapb "github.com/devgianlu/go-librespot/proto/spotify/extendedmetadata"
	audiofilespb "github.com/devgianlu/go-librespot/proto/spotify/extendedmetadata/audiofiles"
	metadatapb "github.com/devgianlu/go-librespot/proto/spotify/metadata"
)

// Stream is where a song's file is and what it takes to play it.
type Stream struct {
	// FileID names the file, which is the same for every account.
	FileID string
	// Key decrypts the file: see Decrypt.
	Key []byte
	// LoudnessDB is the song's loudness, in LUFS, 0 when not known.
	LoudnessDB float64
}

// ErrUnavailable is returned for a song Spotify does not play in the
// account's country, or has no file of that Aurelia plays.
var ErrUnavailable = errors.New("spotplay: Spotify has no file of this song to play here")

// ErrRefused is returned when Spotify does not give the key of a song.
// It is ending this way of playing: only accounts that have used it within
// the last year are still given keys.
var ErrRefused = errors.New("Spotify no longer lets this account play this way: set up Spotify's player, in Play Spotify in Aurelia, in Settings")

// Song finds the file of the song of a Spotify ID (base 62, as in its
// URI) and its key.
func (p *Player) Song(ctx context.Context, id string) (*Stream, error) {
	sid, err := librespot.SpotifyIdFromBase62(librespot.SpotifyIdTypeTrack, id)
	if err != nil {
		return nil, fmt.Errorf("spotplay: %w", err)
	}
	var track metadatapb.Track
	if err := p.sp.ExtendedMetadataSimple(ctx, *sid, extmetadatapb.ExtensionKind_TRACK_V4, &track); err != nil {
		return nil, fmt.Errorf("spotplay: %w", err)
	}
	// A song not played in the country may be, as another of its
	// releases.
	gid := track.Gid
	if p.restricted(&track) {
		gid = nil
		for _, alt := range track.Alternative {
			if !p.restricted(alt) {
				gid = alt.Gid
				break
			}
		}
		if gid == nil {
			return nil, ErrUnavailable
		}
	}
	playID := librespot.SpotifyIdFromGid(librespot.SpotifyIdTypeTrack, gid)
	var files audiofilespb.AudioFilesExtensionResponse
	if err := p.sp.ExtendedMetadataSimple(ctx, playID, extmetadatapb.ExtensionKind_AUDIO_FILES, &files); err != nil {
		return nil, fmt.Errorf("spotplay: %w", err)
	}
	file := bestFile(files.Files)
	if file == nil {
		return nil, ErrUnavailable
	}
	key, err := p.keys.Request(ctx, playID.Id(), file.FileId)
	var refused *librespotaudio.KeyProviderError
	if errors.As(err, &refused) {
		return nil, ErrRefused
	}
	if err != nil {
		return nil, fmt.Errorf("spotplay: the song's key: %w", err)
	}
	s := &Stream{FileID: hex.EncodeToString(file.FileId), Key: key}
	if n := files.DefaultFileNormalizationParams; n != nil {
		s.LoudnessDB = float64(n.LoudnessDb)
	}
	return s, nil
}

// bestFile is the file of the best Ogg Vorbis there is, which is what
// Aurelia decodes of Spotify's.
func bestFile(files []*audiofilespb.ExtendedAudioFile) *metadatapb.AudioFile {
	rank := map[metadatapb.AudioFile_Format]int{
		metadatapb.AudioFile_OGG_VORBIS_96:  1,
		metadatapb.AudioFile_OGG_VORBIS_160: 2,
		metadatapb.AudioFile_OGG_VORBIS_320: 3,
	}
	var best *metadatapb.AudioFile
	for _, f := range files {
		if f.File == nil || f.File.Format == nil || len(f.File.FileId) == 0 {
			continue
		}
		if rank[*f.File.Format] > 0 && (best == nil || rank[*f.File.Format] > rank[*best.Format]) {
			best = f.File
		}
	}
	return best
}

func (p *Player) restricted(t *metadatapb.Track) bool {
	cc := p.country.Load()
	if cc == nil || len(*cc) != 2 {
		return false
	}
	has := func(list string) bool {
		for i := 0; i+2 <= len(list); i += 2 {
			if strings.EqualFold(list[i:i+2], *cc) {
				return true
			}
		}
		return false
	}
	for _, r := range t.Restriction {
		switch c := r.CountryRestriction.(type) {
		case *metadatapb.Restriction_CountriesAllowed:
			return !has(c.CountriesAllowed)
		case *metadatapb.Restriction_CountriesForbidden:
			return has(c.CountriesForbidden)
		}
	}
	return false
}

// URLs are the addresses the file of fileID downloads from, which last a
// while: they are asked for again for a download that starts later.
func (p *Player) URLs(ctx context.Context, fileID string) ([]string, error) {
	id, err := hex.DecodeString(fileID)
	if err != nil {
		return nil, fmt.Errorf("spotplay: %w", err)
	}
	format := metadatapb.AudioFile_OGG_VORBIS_320 // the storage does not mind
	res, err := p.sp.ResolveStorageInteractive(ctx, id, &format, false)
	if err != nil {
		return nil, fmt.Errorf("spotplay: %w", err)
	}
	if res.Result != downloadpb.StorageResolveResponse_CDN || len(res.Cdnurl) == 0 {
		return nil, ErrUnavailable
	}
	return res.Cdnurl, nil
}

// GainDB is the gain that brings a song of the loudness to target, in
// LUFS.
func GainDB(loudness, target float64) float64 {
	if loudness == 0 || math.IsNaN(loudness) {
		return 0
	}
	return target - loudness
}

// iv is the counter Spotify's files are encrypted from.
var iv = []byte{0x72, 0xe0, 0x67, 0xfb, 0xdd, 0xcb, 0xcf, 0x77, 0xeb, 0xe8, 0xbc, 0x64, 0x3f, 0x63, 0x0d, 0x93}

// Decrypt returns what decrypts the bytes of a file read from where they
// begin in it: AES in counter mode, as go-librespot does.
func Decrypt(key []byte) (func(p []byte, off int64), error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("spotplay: %w", err)
	}
	return func(p []byte, off int64) {
		ctr := bytes.Clone(iv)
		binary.BigEndian.PutUint64(ctr[8:], binary.BigEndian.Uint64(iv[8:])+uint64(off/aes.BlockSize))
		s := cipher.NewCTR(block, ctr)
		if skip := off % aes.BlockSize; skip > 0 {
			var b [aes.BlockSize]byte
			s.XORKeyStream(b[:skip], b[:skip])
		}
		s.XORKeyStream(p, p)
	}, nil
}
