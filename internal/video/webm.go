package video

import (
	"encoding/binary"
	"math"
	"slices"
	"strings"
	"time"
)

// webm walks the EBML tree in the file. Tags, attachments, names and unknown
// elements are turned into Void elements of the same length.
type webm struct {
	in *window
	v  *Video

	scale    uint64 // nanoseconds per tick
	declared float64
	durAt    span // payload of the Duration element
	info     bool
	video    *stream
	audio    *stream
	inTracks bool
}

type stream struct {
	number      uint64
	codec       string
	last, delta int64
	end         int64
	frames      int64
}

const (
	idEBML     = 0x1A45DFA3
	idDocType  = 0x4282
	idSegment  = 0x18538067
	idSeekHead = 0x114D9B74
	idInfo     = 0x1549A966
	idTracks   = 0x1654AE6B
	idCluster  = 0x1F43B675
	idCues     = 0x1C53BB6B
	idVoid     = 0xEC
	idCRC      = 0xBF
	idSeek     = 0x4DBB
	idTrack    = 0xAE
	idTime     = 0xE7
	idSimple   = 0xA3
	idGroup    = 0xA0
	idBlock    = 0xA1
)

// element spans off..end with its payload at body. open means the size is not
// known, as in live recordings; end is then the end of the parent.
type element struct {
	id             uint32
	off, body, end int64
	open           bool
}

func (w *webm) next(off, end int64) (element, error) {
	b, err := w.in.upTo(off, end, 12)
	if err != nil {
		return element{}, err
	}
	n := 1
	for n <= 4 && len(b) > 0 && b[0]&(0x80>>(n-1)) == 0 {
		n++
	}
	if n > 4 || len(b) <= n {
		return element{}, broken("bad element id")
	}
	e := element{off: off}
	for _, c := range b[:n] {
		e.id = e.id<<8 | uint32(c)
	}
	size, m, ok := vint(b[n:])
	if !ok {
		return element{}, broken("bad element size")
	}
	e.body = off + int64(n+m)
	switch {
	case size == 1<<(7*m)-1:
		if e.id != idSegment && e.id != idCluster {
			return element{}, broken("element %#x without a size", e.id)
		}
		e.open, e.end = true, end
	case size > uint64(end-e.body):
		return element{}, broken("element %#x does not fit", e.id)
	default:
		e.end = e.body + int64(size)
	}
	return e, nil
}

// vint reads a variable-length number without its marker bit.
func vint(b []byte) (v uint64, n int, ok bool) {
	if len(b) == 0 || b[0] == 0 {
		return 0, 0, false
	}
	n = 1
	for b[0]&(0x80>>(n-1)) == 0 {
		n++
	}
	if len(b) < n {
		return 0, 0, false
	}
	v = uint64(b[0]) & (0x7F >> (n - 1))
	for _, c := range b[1:n] {
		v = v<<8 | uint64(c)
	}
	return v, n, true
}

// each visits the children of e. Checksums go, since contents may change.
func (w *webm) each(e element, fn func(element) error) error {
	for off := e.body; off < e.end; {
		c, err := w.next(off, e.end)
		if err != nil {
			return err
		}
		if c.id == idVoid || c.id == idCRC {
			err = w.void(c)
		} else {
			err = fn(c)
		}
		if err != nil {
			return err
		}
		off = c.end
	}
	return nil
}

func (w *webm) void(e element) error {
	head := []byte{idVoid, 0}
	if n := e.end - e.off; n-2 <= 126 {
		head[1] = 0x80 | byte(n-2)
	} else {
		head = binary.BigEndian.AppendUint64(head[:1], 1<<56|uint64(n-9))
	}
	if err := w.v.edit(edit{off: e.off, n: int64(len(head)), data: head}); err != nil {
		return err
	}
	at := e.off + int64(len(head))
	return w.v.edit(edit{off: at, n: e.end - at})
}

func (w *webm) uint(e element) (uint64, error) {
	if e.end-e.body > 8 {
		return 0, broken("long number")
	}
	b, err := w.in.at(e.body, int(e.end-e.body))
	var v uint64
	for _, c := range b {
		v = v<<8 | uint64(c)
	}
	return v, err
}

func (w *webm) bytes(e element) ([]byte, error) {
	if e.end-e.body > maxSmall {
		return nil, refuse(Layout, "element %#x has %d bytes", e.id, e.end-e.body)
	}
	b, err := w.in.at(e.body, int(e.end-e.body))
	return slices.Clone(b), err
}

func (w *webm) parse() error {
	w.scale, w.declared = 1_000_000, math.NaN()
	head, err := w.next(0, w.in.size)
	if err != nil {
		return err
	}
	docType := ""
	err = w.each(head, func(e element) error {
		if e.id != idDocType {
			return nil
		}
		b, err := w.bytes(e)
		docType = strings.TrimRight(string(b), "\x00")
		return err
	})
	if err != nil {
		return err
	}
	if docType != "webm" {
		return refuse(NotVideo, "EBML document type %.20q", docType)
	}
	seg, err := w.next(head.end, w.in.size)
	if err != nil {
		return err
	}
	if seg.id != idSegment || seg.end != w.in.size {
		return broken("bad segment")
	}
	if err := w.segment(seg); err != nil {
		return err
	}
	return w.finish()
}

func (w *webm) segment(seg element) error {
	// A cluster without a size ends where the next top-level element starts,
	// so its children are visited by this same loop.
	open := false
	var base int64
	for off := seg.body; off < seg.end; {
		e, err := w.next(off, seg.end)
		if err != nil {
			return err
		}
		off = e.end
		switch e.id {
		case idSimple, idGroup, idTime, 0xA7, 0xAB:
			if !open {
				return broken("block outside of a cluster")
			}
			err = w.clusterChild(e, &base)
		case idCluster:
			if w.video == nil {
				if !w.inTracks {
					return broken("cluster before tracks")
				}
				return refuse(NoPicture, "no video track")
			}
			base = 0
			if open = e.open; open {
				off = e.body
			} else {
				err = w.each(e, func(c element) error { return w.clusterChild(c, &base) })
			}
		case idInfo:
			if w.info {
				return broken("two Info elements")
			}
			w.info, open = true, false
			err = w.parseInfo(e)
		case idTracks:
			if w.inTracks {
				return broken("two Tracks elements")
			}
			w.inTracks, open = true, false
			err = w.each(e, w.track)
		case idSeekHead:
			open = false
			err = w.each(e, w.seek)
		case idCues:
			open = false
			err = w.each(e, func(element) error { return nil })
		default: // Tags, Chapters, Attachments, Void, CRC and the unknown
			err = w.void(e)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// seek drops index entries that would point at removed elements.
func (w *webm) seek(e element) error {
	mark := len(w.v.edits)
	if e.id == idSeek {
		keep := false
		err := w.each(e, func(c element) error {
			if c.id != 0x53AB {
				return nil
			}
			id, err := w.uint(c)
			keep = id == idInfo || id == idTracks || id == idCues || id == idCluster || id == idSeekHead
			return err
		})
		if err != nil || keep {
			return err
		}
		// Edits made inside the entry would overlap the new Void.
		w.v.edits = w.v.edits[:mark]
	}
	return w.void(e)
}

func (w *webm) parseInfo(e element) error {
	return w.each(e, func(c element) (err error) {
		switch c.id {
		case 0x2AD7B1:
			w.scale, err = w.uint(c)
			if err == nil && (w.scale == 0 || w.scale > 1e9) {
				err = broken("timestamp scale %d", w.scale)
			}
		case 0x4489:
			var b []byte
			if b, err = w.bytes(c); err != nil {
				return err
			}
			switch len(b) {
			case 4:
				w.declared = float64(math.Float32frombits(be.Uint32(b)))
			case 8:
				w.declared = math.Float64frombits(be.Uint64(b))
			default:
				return broken("bad duration")
			}
			w.durAt = span{c.body, c.end}
		case 0x4D80, 0x5741: // names of the writing programs are mandatory
		default:
			err = w.void(c)
		}
		return err
	})
}

func (w *webm) track(e element) error {
	if e.id != idTrack {
		return w.void(e)
	}
	var s stream
	var kind uint64
	var private []byte
	var privateAt int64
	var picture *element
	seen := map[uint32]bool{}
	err := w.each(e, func(c element) (err error) {
		if seen[c.id] { // players may disagree on which one counts
			return broken("repeated track element %#x", c.id)
		}
		seen[c.id] = true
		switch c.id {
		case 0xD7:
			s.number, err = w.uint(c)
		case 0x83:
			kind, err = w.uint(c)
		case 0x86:
			var b []byte
			b, err = w.bytes(c)
			s.codec = strings.TrimRight(string(b), "\x00")
		case 0x63A2:
			private, err = w.bytes(c)
			privateAt = c.body
		case 0x6D80:
			err = refuse(Encrypted, "content encoding")
		case 0xE0:
			picture = &c
		case 0xE1, 0x73C5, 0xB9, 0x88, 0x55AA, 0x9C, 0x22B59C, 0x22B59D, 0x56AA,
			0x56BB, 0x23E383, 0x6DE7, 0x6DF8, 0x55EE:
		default:
			err = w.void(c)
		}
		return err
	})
	if err != nil {
		return err
	}
	if s.number == 0 {
		return broken("track without a number")
	}
	switch kind {
	case 1:
		if w.video != nil {
			return refuse(Layout, "several video tracks")
		}
		switch s.codec {
		case "V_VP8", "V_VP9":
		case "V_MPEGH/ISO/HEVC":
			return refuse(HEVC, "%s", s.codec)
		default:
			return refuse(VideoCodec, "%.40q", s.codec)
		}
		if picture == nil {
			return broken("track without a size")
		}
		w.video = &s
		w.v.VideoCodec = strings.ToLower(s.codec[2:])
		err = w.pictureSize(*picture)
	case 2:
		if w.audio != nil {
			return refuse(Layout, "several audio tracks")
		}
		switch s.codec {
		case "A_OPUS":
			if len(private) < 19 || string(private[:8]) != "OpusHead" {
				return broken("bad Opus header")
			}
			if private[9] < 1 || private[9] > 2 {
				return refuse(AudioCodec, "%d Opus channels", private[9])
			}
		case "A_VORBIS":
			if private == nil {
				return broken("no Vorbis header")
			}
			if err := blankVorbis(private); err != nil {
				return err
			}
			err = w.v.edit(edit{off: privateAt, n: int64(len(private)), data: private})
		default:
			return refuse(AudioCodec, "%.40q", s.codec)
		}
		w.audio = &s
		w.v.AudioCodec = strings.ToLower(s.codec[2:])
	default:
		return refuse(Layout, "track type %d", kind)
	}
	if w.video != nil && w.audio != nil && w.video.number == w.audio.number {
		return broken("two tracks with one number")
	}
	return err
}

func (w *webm) pictureSize(e element) error {
	val := map[uint32]int64{}
	err := w.each(e, func(c element) error {
		switch c.id {
		case 0xB0, 0xBA, 0x54B0, 0x54BA, 0x54B2, 0x54AA, 0x54BB, 0x54CC, 0x54DD:
			n, err := w.uint(c)
			if n > 1<<20 {
				return refuse(Dimensions, "%d", n)
			}
			val[c.id] = int64(n)
			return err
		case 0x9A, 0x9D, 0x53C0, 0x53B8, 0x55B0:
			return nil
		}
		return w.void(c)
	})
	if err != nil {
		return err
	}
	if err := checkSize(int(val[0xB0]), int(val[0xBA])); err != nil {
		return err
	}
	width := val[0xB0] - val[0x54CC] - val[0x54DD]
	height := val[0xBA] - val[0x54AA] - val[0x54BB]
	if val[0x54B0] > 0 && val[0x54BA] > 0 {
		if val[0x54B2] == 0 {
			width, height = val[0x54B0], val[0x54BA]
		} else {
			width = height * val[0x54B0] / val[0x54BA]
		}
	}
	w.v.Width, w.v.Height = int(width), int(height)
	return nil
}

// blankVorbis blanks the comments in a Vorbis CodecPrivate, keeping lengths.
func blankVorbis(b []byte) error {
	bad := broken("bad Vorbis header")
	if len(b) < 3 || b[0] != 2 {
		return bad
	}
	var size [2]int
	at := 1
	for i := range size {
		for {
			if at >= len(b) {
				return bad
			}
			c := b[at]
			at++
			size[i] += int(c)
			if c != 0xFF {
				break
			}
		}
	}
	if size[0]+size[1] > len(b)-at || size[0] < 7 || string(b[at:at+7]) != "\x01vorbis" {
		return bad
	}
	c := b[at+size[0]:][:size[1]]
	if len(c) < 7 || string(c[:7]) != "\x03vorbis" {
		return bad
	}
	c = c[7:]
	// text blanks one length-prefixed string.
	text := func(prefix string) bool {
		if len(c) < 4 {
			return false
		}
		n := uint64(binary.LittleEndian.Uint32(c))
		if n > uint64(len(c)-4) {
			return false
		}
		s := c[4 : 4+n]
		for i := range s {
			s[i] = ' '
		}
		copy(s, prefix)
		c = c[4+n:]
		return true
	}
	if !text("") || len(c) < 4 {
		return bad
	}
	n := binary.LittleEndian.Uint32(c)
	c = c[4:]
	for range n {
		if !text("X=") {
			return bad
		}
	}
	return nil
}

func (w *webm) clusterChild(e element, base *int64) error {
	switch e.id {
	case idTime:
		n, err := w.uint(e)
		if n > 1<<48 {
			return broken("cluster time")
		}
		*base = int64(n)
		return err
	case idSimple:
		return w.block(e, *base, 0)
	case idGroup:
		var block *element
		var length uint64
		err := w.each(e, func(c element) (err error) {
			switch c.id {
			case idBlock:
				if block != nil {
					return broken("two blocks in a group")
				}
				block = &c
			case 0x9B:
				if length, err = w.uint(c); length > 1<<48 {
					return broken("block duration")
				}
			case 0xFB, 0x75A1, 0x75A2: // reference, additions (alpha), padding
			default:
				err = w.void(c)
			}
			return err
		})
		if err != nil {
			return err
		}
		if block == nil {
			return broken("group without a block")
		}
		return w.block(*block, *base, int64(length))
	case 0xA7, 0xAB: // position, previous size
		return nil
	}
	return w.void(e)
}

func (w *webm) block(e element, base, length int64) error {
	b, err := w.in.upTo(e.body, e.end, 8+3+16)
	if err != nil {
		return err
	}
	number, n, ok := vint(b)
	if !ok || len(b) < n+4 {
		return broken("short block")
	}
	var s *stream
	switch {
	case w.video != nil && number == w.video.number:
		s = w.video
	case w.audio != nil && number == w.audio.number:
		s = w.audio
	default:
		return broken("block of unknown track %d", number)
	}
	at := base + int64(int16(be.Uint16(b[n:])))
	if s == w.video {
		if b[n+2]&0x06 != 0 {
			return refuse(Layout, "laced video")
		}
		if err := w.frame(b[n+3:], s.frames == 0); err != nil {
			return err
		}
	}
	if s.frames > 0 && at > s.last {
		s.delta = at - s.last
	}
	s.frames++
	s.last = at
	s.end = max(s.end, at+length)
	return nil
}

// frame checks the start of a coded frame.
func (w *webm) frame(b []byte, first bool) error {
	r := &bits{b: b}
	var key bool
	var fw, fh int
	if w.video.codec == "V_VP9" {
		if r.u(2) != 2 {
			return broken("not a VP9 frame")
		}
		if profile := r.u(1) | r.u(1)<<1; profile != 0 {
			return refuse(VideoProfile, "VP9 profile %d", profile)
		}
		if r.u(1) == 0 { // not a repeat of an older frame
			key = r.u(1) == 0
			r.u(2)
		}
		if key {
			if r.u(24) != 0x498342 {
				return broken("bad VP9 sync code")
			}
			if r.u(3) == 7 {
				return broken("RGB in VP9 profile 0")
			}
			r.u(1)
			fw, fh = int(r.u(16))+1, int(r.u(16))+1
		}
	} else {
		if len(b) < 3 || b[0]>>1&7 > 3 {
			return broken("not a VP8 frame")
		}
		if key = b[0]&1 == 0; key {
			if len(b) < 10 || string(b[3:6]) != "\x9D\x01\x2A" {
				return broken("bad VP8 start code")
			}
			fw = int(binary.LittleEndian.Uint16(b[6:]) & 0x3FFF)
			fh = int(binary.LittleEndian.Uint16(b[8:]) & 0x3FFF)
		}
	}
	if r.bad {
		return broken("cut frame")
	}
	if key {
		return checkSize(fw, fh)
	}
	if first {
		return broken("does not start with a key frame")
	}
	return nil
}

func (w *webm) finish() error {
	if !w.inTracks {
		return broken("no tracks")
	}
	if w.video == nil {
		return refuse(NoPicture, "no video track")
	}
	if w.video.frames == 0 {
		return broken("no frames")
	}
	ticks := max(w.video.end, w.video.last+w.video.delta)
	if w.audio != nil {
		ticks = max(ticks, w.audio.end, w.audio.last+w.audio.delta)
	}
	found := float64(ticks) * float64(w.scale) / 1e9
	length := w.declared * float64(w.scale) / 1e9
	if !(math.Abs(length-found) <= 1) {
		// Missing (live recordings) or wrong: trust the blocks.
		length = found
		if n := w.durAt.end - w.durAt.off; n > 0 {
			b := be.AppendUint64(nil, math.Float64bits(float64(ticks)))
			if n == 4 {
				b = be.AppendUint32(nil, math.Float32bits(float32(ticks)))
			}
			if err := w.v.edit(edit{off: w.durAt.off, n: n, data: b}); err != nil {
				return err
			}
		}
	}
	if !(length < maxDuration.Seconds()) {
		return broken("duration %f s", length)
	}
	w.v.Mime, w.v.Duration = "video/webm", time.Duration(length*float64(time.Second))
	return nil
}
