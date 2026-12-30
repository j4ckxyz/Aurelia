package audio

import (
	"errors"
	"io"
	"time"
)

// quiet is the sound of a track another program plays (Track.Elsewhere):
// none, for as long as the track is.
type quiet struct {
	rate      int
	len, read int64
}

func newQuiet(rate int, d time.Duration) (*quiet, error) {
	if d <= 0 {
		return nil, errors.New("audio: how long the song is is not known")
	}
	return &quiet{rate: rate, len: int64(d.Seconds() * float64(rate))}, nil
}

func (s *quiet) SampleRate() int { return s.rate }

func (s *quiet) Len() int64 { return s.len }

func (s *quiet) Read(dst []float32) (int, error) {
	n := min(int64(len(dst)/2), s.len-s.read)
	if n <= 0 {
		return 0, io.EOF
	}
	clear(dst[:2*n])
	s.read += n
	return int(n), nil
}

func (s *quiet) SeekFrame(frame int64) error {
	s.read = max(0, min(frame, s.len))
	return nil
}
