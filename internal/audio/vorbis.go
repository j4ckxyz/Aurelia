package audio

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/jfreymuth/oggvorbis/vorbis"
)

// Ogg page flags.
const (
	oggContinued = 1 // the page's first packet began on the page before
	oggLast      = 4 // the last page of the stream
)

// oggPage is one page of an Ogg stream.
type oggPage struct {
	flags   byte
	granule int64 // -1 when no packet ends on the page
	serial  uint32
	lacing  []byte
	body    []byte
	size    int64 // of the whole page, header and all
	sum     bool  // whether its checksum is right
}

func readOggPage(r io.Reader, pg *oggPage) error {
	var h [27]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return err
	}
	if string(h[:4]) != "OggS" || h[4] != 0 {
		return errors.New("audio: Ogg: lost the stream's pages")
	}
	pg.flags = h[5]
	pg.granule = int64(binary.LittleEndian.Uint64(h[6:]))
	pg.serial = binary.LittleEndian.Uint32(h[14:])
	n := int(h[26])
	pg.lacing = resize(pg.lacing, n)
	if _, err := io.ReadFull(r, pg.lacing); err != nil {
		return noEOF(err)
	}
	size := 0
	for _, l := range pg.lacing {
		size += int(l)
	}
	pg.body = resize(pg.body, size)
	if _, err := io.ReadFull(r, pg.body); err != nil {
		return noEOF(err)
	}
	pg.size = int64(27 + n + size)
	crc := oggSum(oggSum(oggSum(0, zeroed(h)), pg.lacing), pg.body)
	pg.sum = crc == binary.LittleEndian.Uint32(h[22:])
	return nil
}

func resize(b []byte, n int) []byte {
	if cap(b) < n {
		return make([]byte, n)
	}
	return b[:n]
}

func noEOF(err error) error {
	if err == io.EOF {
		return io.ErrUnexpectedEOF
	}
	return err
}

var oggCRCTable = func() (t [256]uint32) {
	for i := range t {
		r := uint32(i) << 24
		for range 8 {
			if r&0x80000000 != 0 {
				r = r<<1 ^ 0x04c11db7
			} else {
				r <<= 1
			}
		}
		t[i] = r
	}
	return t
}()

// oggCRC is the checksum of a whole page, which its header carries.
func oggCRC(page []byte) uint32 {
	return oggSum(oggSum(0, zeroed([27]byte(page))), page[27:])
}

// zeroed is a page's header as its checksum is taken: without the
// checksum.
func zeroed(h [27]byte) []byte {
	clear(h[22:26])
	return h[:]
}

func oggSum(crc uint32, b []byte) uint32 {
	for _, c := range b {
		crc = crc<<8 ^ oggCRCTable[byte(crc>>24)^c]
	}
	return crc
}

// vorbisDecoder decodes Ogg Vorbis page by page. A file of Spotify's
// begins with a page of its own before the stream, which is passed over.
// It seeks as the FLAC decoder does, by searching the file for the page
// of a sample, which reads little of a file still downloading.
type vorbisDecoder struct {
	f  *File
	br *bufio.Reader

	dec            vorbis.Decoder
	rate, channels int
	serial         uint32
	sound          int64 // where the first page of sound is, after the headers
	seconds        float64

	pg      oggPage
	partial []byte    // a packet begun on a page before
	fresh   bool      // the next page is the first read since a seek
	drop    bool      // the packet ending next began before the seek
	block   []float32 // what a packet decodes to
	pend    []float32 // decoded, waiting for the page's sample number
	out     []float32 // decoded stereo frames, from outPos on not read
	outPos  int
	next    int64 // the frame pend begins at, once known
	known   bool
	target  int64 // frames before it are not read: those a seek passes
	eos     bool
}

func newVorbis(f *File, seconds float64) (*vorbisDecoder, error) {
	d := &vorbisDecoder{f: f, seconds: seconds}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	d.br = bufio.NewReaderSize(f, 64<<10)
	off := int64(0)
	if err := readOggPage(d.br, &d.pg); err != nil {
		return nil, fmt.Errorf("audio: Ogg: %w", err)
	}
	if len(d.pg.body) > 0 && d.pg.body[0] == 0x81 {
		// Spotify's page: what it holds, a seek table and a loudness, is
		// had elsewhere.
		off = d.pg.size
	}
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return nil, err
	}
	d.br.Reset(f)
	// The three headers, whose last ends its page.
	headers, first := 0, true
	for headers < 3 {
		if err := readOggPage(d.br, &d.pg); err != nil {
			return nil, fmt.Errorf("audio: Ogg Vorbis headers: %w", noEOF(err))
		}
		if first {
			d.serial, first = d.pg.serial, false
		}
		off += d.pg.size
		if d.pg.serial != d.serial {
			continue
		}
		if !d.pg.sum {
			// The tables all the sound is decoded with: a wrong one may
			// ask for any amount of memory.
			return nil, errors.New("audio: Ogg Vorbis: the file is damaged")
		}
		body := d.pg.body
		for _, l := range d.pg.lacing {
			d.partial = append(d.partial, body[:l]...)
			body = body[l:]
			if l == 255 {
				continue
			}
			if headers < 3 {
				if err := d.dec.ReadHeader(d.partial); err != nil {
					return nil, fmt.Errorf("audio: Ogg Vorbis: %w", err)
				}
				headers++
			}
			d.partial = d.partial[:0]
		}
	}
	d.rate, d.channels = d.dec.SampleRate(), d.dec.Channels()
	if d.rate <= 0 || d.channels <= 0 {
		return nil, errors.New("audio: Ogg Vorbis without a sample rate")
	}
	d.sound = off
	d.block = make([]float32, d.dec.BufferSize())
	d.reset(0)
	return d, nil
}

func (d *vorbisDecoder) SampleRate() int { return d.rate }

func (d *vorbisDecoder) Len() int64 { return int64(d.seconds * float64(d.rate)) }

func (d *vorbisDecoder) Read(dst []float32) (int, error) {
	for d.outPos >= len(d.out) {
		d.out, d.outPos = d.out[:0], 0
		if err := d.page(); err != nil {
			return 0, err
		}
	}
	n := copy(dst[:len(dst)/2*2], d.out[d.outPos:]) / 2
	d.outPos += 2 * n
	return n, nil
}

// page decodes the next page.
func (d *vorbisDecoder) page() error {
	if d.eos {
		return io.EOF
	}
	pg := &d.pg
	if err := readOggPage(d.br, pg); err != nil {
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			d.eos = true // a stream cut short ends where it was cut
			return io.EOF
		}
		return err
	}
	if pg.serial != d.serial {
		return nil
	}
	if d.fresh {
		d.fresh = false
		d.drop = pg.flags&oggContinued != 0
	}
	body := pg.body
	for _, l := range pg.lacing {
		d.partial = append(d.partial, body[:l]...)
		body = body[l:]
		if l == 255 {
			continue
		}
		pkt := d.partial
		d.partial = d.partial[:0]
		if d.drop {
			d.drop = false
			continue
		}
		out, err := d.packet(pkt)
		if err != nil {
			continue // a packet that does not decode is a moment lost
		}
		d.pend = append(d.pend, out...)
	}
	if pg.granule != -1 {
		n := int64(len(d.pend) / d.channels)
		if !d.known {
			// The page's number is of the sample after its last: the
			// first decoded after a seek is had from it.
			d.next, d.known = pg.granule-n, true
		}
		if pg.flags&oggLast != 0 && d.next+n > pg.granule {
			n = max(pg.granule-d.next, 0) // the last page ends where it says
		}
		d.emit(n)
	}
	if pg.flags&oggLast != 0 {
		d.eos = true
	}
	return nil
}

// packet decodes a packet. One that is damaged can end up anywhere in the
// decoder's tables: it is lost, and the next begins anew.
func (d *vorbisDecoder) packet(pkt []byte) (out []float32, err error) {
	defer func() {
		if r := recover(); r != nil {
			d.dec.Clear()
			out, err = nil, errors.New("audio: Ogg Vorbis: a damaged packet")
		}
	}()
	return d.dec.DecodeInto(pkt, d.block)
}

// emit moves n frames of pend, which begin at next, out to be read, as
// stereo, without those before the target.
func (d *vorbisDecoder) emit(n int64) {
	ch := d.channels
	skip := min(max(d.target-d.next, 0), n)
	for i := skip; i < n; i++ {
		l := clip(d.pend[int(i)*ch])
		r := l
		if ch > 1 {
			r = clip(d.pend[int(i)*ch+1])
		}
		d.out = append(d.out, l, r)
	}
	d.next += n
	d.pend = d.pend[:0]
}

func clip(v float32) float32 {
	return min(max(v, -1), 1)
}

// reset forgets what was decoded, for decoding to go on from a page and
// be read from the frame target.
func (d *vorbisDecoder) reset(target int64) {
	d.dec.Clear()
	d.partial, d.pend = d.partial[:0], d.pend[:0]
	d.out, d.outPos = d.out[:0], 0
	d.fresh, d.drop, d.known, d.eos = true, false, false, false
	d.target = max(target, 0)
}

func (d *vorbisDecoder) resume(off int64) error {
	if _, err := d.f.Seek(off, io.SeekStart); err != nil {
		return err
	}
	d.br.Reset(d.f)
	return nil
}

func (d *vorbisDecoder) SeekFrame(target int64) error {
	d.reset(target)
	if target <= 0 {
		return d.resume(d.sound)
	}
	size, err := d.f.Size()
	if err != nil {
		return err
	}
	total := d.Len()
	if total <= 0 {
		total = target * 2
	}
	// Between the page known at or before the target and the offset known
	// after it, as for FLAC.
	lo, loSample := d.sound, int64(0)
	hi, hiSample := size, max(total, target+1)
	for i := 0; i < 24 && hi-lo > 8<<10 && target-loSample > int64(d.rate)/4; i++ {
		var guess int64
		if i%3 == 2 {
			guess = lo + (hi-lo)/2
		} else {
			frac := float64(target-loSample) / float64(hiSample-loSample)
			guess = lo + int64(frac*float64(hi-lo)) - 4<<10
		}
		guess = min(max(guess, lo+1), hi-1)
		off, sample, ok, err := d.findPage(guess, hi)
		if err != nil {
			return err
		}
		switch {
		case !ok:
			hi = guess
		case sample <= target:
			lo, loSample = off, sample
		default:
			hi, hiSample = guess, sample
		}
	}
	return d.resume(lo)
}

// findPage finds the first page of the stream starting at or after from,
// before limit, that a packet ends on, and returns its offset and its
// sample number.
func (d *vorbisDecoder) findPage(from, limit int64) (off, sample int64, ok bool, err error) {
	if _, err := d.f.Seek(from, io.SeekStart); err != nil {
		return 0, 0, false, err
	}
	const chunk = 8 << 10 // two pages or so
	var buf []byte
	at := 0
	for len(buf) < 1<<20 && from+int64(len(buf)) < limit {
		n := int(min(chunk, limit-from-int64(len(buf))))
		start := len(buf)
		buf = append(buf, make([]byte, n)...)
		// What has come, not a whole chunk: a page found needs no more.
		got, rerr := d.f.Read(buf[start:])
		buf = buf[:start+got]
		for ; at+27 <= len(buf); at++ {
			h := buf[at:]
			if string(h[:4]) != "OggS" || h[4] != 0 || binary.LittleEndian.Uint32(h[14:]) != d.serial {
				continue
			}
			segs := int(h[26])
			if 27+segs > len(h) {
				break // its header is not all read yet
			}
			size := 27 + segs
			for _, l := range h[27 : 27+segs] {
				size += int(l)
			}
			if size > len(h) {
				break // nor its body
			}
			if oggCRC(h[:size]) != binary.LittleEndian.Uint32(h[22:]) {
				continue
			}
			if g := int64(binary.LittleEndian.Uint64(h[6:])); g != -1 {
				return from + int64(at), g, true, nil
			}
			at += size - 1
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return 0, 0, false, rerr
		}
	}
	return 0, 0, false, nil
}
