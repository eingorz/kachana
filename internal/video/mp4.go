package video

import (
	"encoding/binary"
	"io"
	"slices"
	"strings"
	"time"
)

var be = binary.BigEndian

// mp4 keeps an allowlist of boxes for one picture and one sound track. All
// other boxes become empty "free" boxes, and media bytes that the kept tracks
// do not use become zeros. That covers GPS in udta, meta, uuid, timed metadata
// tracks and vendor blocks alike.
type mp4 struct {
	in    *window
	v     *Video
	boxes int
}

type span struct{ off, end int64 }

// box is a box held in memory; whole and body share the same bytes.
type box struct {
	kind        string
	whole, body []byte
}

func (b box) blank() {
	copy(b.whole[4:8], "free")
	clear(b.body)
}

func (p *mp4) count() error {
	if p.boxes++; p.boxes > maxBoxes {
		return refuse(Layout, "too many boxes")
	}
	return nil
}

// children splits a container. QuickTime may end one with a few zero bytes.
func (p *mp4) children(b []byte) ([]box, error) {
	var out []box
	for len(b) > 0 {
		if len(b) < 8 {
			if strings.Trim(string(b), "\x00") != "" {
				return nil, broken("junk after boxes")
			}
			break
		}
		if err := p.count(); err != nil {
			return nil, err
		}
		n, head := uint64(be.Uint32(b)), 8
		if n == 1 && len(b) >= 16 {
			n, head = be.Uint64(b[8:]), 16
		}
		if n < uint64(head) || n > uint64(len(b)) {
			return nil, broken("bad box size")
		}
		out = append(out, box{string(b[4:8]), b[:n:n], b[head:n:n]})
		b = b[n:]
	}
	return out, nil
}

// pick returns the only box of a kind; body is nil when there is none. Two of
// them are refused, because a player might use the one that was not checked.
func pick(list []box, kind string) (box, error) {
	var found box
	for _, b := range list {
		if b.kind == kind {
			if found.whole != nil {
				return box{}, broken("two %q boxes", kind)
			}
			found = b
		}
	}
	return found, nil
}

func need(list []box, kind string, size int) (box, error) {
	b, err := pick(list, kind)
	if err == nil && (b.whole == nil || len(b.body) < size) {
		err = broken("missing or short %q", kind)
	}
	return b, err
}

func blankOthers(list []box, keep string) {
	for _, b := range list {
		if !strings.Contains(keep, b.kind+" ") {
			b.blank()
		}
	}
}

func (p *mp4) parse() error {
	var moov []byte
	var moovOff int64
	var mdats []span
	for off := int64(0); off < p.in.size; {
		if err := p.count(); err != nil {
			return err
		}
		h, err := p.in.upTo(off, p.in.size, 16)
		if err != nil {
			return err
		}
		if len(h) < 8 {
			return broken("junk at the end")
		}
		n, head := uint64(be.Uint32(h)), int64(8)
		switch {
		case n == 0:
			n = uint64(p.in.size - off)
		case n == 1 && len(h) == 16:
			n, head = be.Uint64(h[8:]), 16
		}
		if n < uint64(head) || n > uint64(p.in.size-off) {
			return broken("box %q does not fit in the file", h[4:8])
		}
		body, end := off+head, off+int64(n)
		switch kind := string(h[4:8]); kind {
		case "ftyp":
			if off != 0 || end-body < 8 || end-body > 1024 {
				return broken("bad ftyp")
			}
			if err := p.brands(body, int(end-body)); err != nil {
				return err
			}
		case "moov":
			if moov != nil {
				return broken("two moov boxes")
			}
			if int64(n) > maxMoov {
				return refuse(Layout, "moov has %d bytes", n)
			}
			// ReadAll grows with the data it really gets.
			if moov, err = io.ReadAll(io.NewSectionReader(p.in.src, off, int64(n))); err != nil {
				return err
			}
			if len(moov) != int(n) {
				return io.ErrUnexpectedEOF
			}
			moovOff = off
			moov = moov[:len(moov):len(moov)]
		case "mdat":
			mdats = append(mdats, span{body, end})
		case "moof", "styp":
			return refuse(Layout, "fragmented MP4")
		default:
			if err := p.v.edit(edit{off: off + 4, n: 4, data: []byte("free")}); err != nil {
				return err
			}
			if err := p.v.edit(edit{off: body, n: end - body}); err != nil {
				return err
			}
		}
		off = end
	}
	if moov == nil {
		if mdats == nil { // HEIC, AVIF and other relatives
			return refuse(NotVideo, "no moov")
		}
		return broken("no moov")
	}
	head := 8
	if be.Uint32(moov) == 1 {
		head = 16
	}
	used, err := p.movie(moov[head:])
	if err != nil {
		return err
	}
	if err := p.v.edit(edit{off: moovOff, n: int64(len(moov)), data: moov}); err != nil {
		return err
	}
	return p.blankUnused(mdats, used)
}

// brands turns a QuickTime file into MP4; the rest of the format is shared.
func (p *mp4) brands(off int64, n int) error {
	b, err := p.in.at(off, n)
	if err != nil {
		return err
	}
	b = slices.Clone(b)
	if string(b[:4]) == "qt  " {
		copy(b, "mp42")
	}
	for i := 8; i+4 <= n; i += 4 {
		if string(b[i:i+4]) == "qt  " {
			copy(b[i:], "isom")
		}
	}
	return p.v.edit(edit{off: off, n: int64(n), data: b})
}

// blankUnused zeroes everything in mdats outside the used spans.
func (p *mp4) blankUnused(mdats, used []span) error {
	slices.SortFunc(used, func(a, b span) int {
		if a.off < b.off {
			return -1
		}
		return 1
	})
	for _, m := range mdats {
		at := m.off
		for len(used) > 0 && used[0].off < m.end {
			u := used[0]
			used = used[1:]
			if u.off < at || u.end > m.end {
				return broken("samples overlap or leave mdat")
			}
			if err := p.v.edit(edit{off: at, n: u.off - at}); err != nil {
				return err
			}
			at = u.end
		}
		if err := p.v.edit(edit{off: at, n: m.end - at}); err != nil {
			return err
		}
	}
	if len(used) > 0 {
		return broken("samples outside mdat")
	}
	return nil
}

type track struct {
	box         box
	top, media  []box // children of trak and mdia
	info, table []box // children of minf and stbl
	video       bool
	entry       []box // children of the video sample entry
	w, h        int
	lenSize     int
	codec       string
}

func (p *mp4) movie(b []byte) ([]span, error) {
	moov, err := p.children(b)
	if err != nil {
		return nil, err
	}
	for _, x := range moov {
		if x.kind == "mvex" {
			return nil, refuse(Layout, "fragmented MP4")
		}
		if x.kind == "cmov" {
			return nil, refuse(Layout, "compressed moov")
		}
	}
	mvhd, err := need(moov, "mvhd", 100)
	if err != nil {
		return nil, err
	}
	times, err := parseTimes(mvhd.body, 112)
	if err != nil {
		return nil, err
	}

	// Take the first usable track of each kind, drop the others.
	var picture, sound *track
	var pictureErr, soundErr error
	for _, x := range moov {
		if x.kind != "trak" {
			continue
		}
		t, kind, err := p.track(x)
		switch {
		case kind == "vide" && picture == nil && err == nil:
			picture = t
		case kind == "vide" && pictureErr == nil:
			pictureErr = err
		case kind == "soun" && sound == nil && err == nil:
			sound = t
		case kind == "soun" && soundErr == nil:
			soundErr = err
		case kind == "" && err != nil:
			return nil, err
		}
	}
	if picture == nil {
		if pictureErr == nil {
			pictureErr = refuse(NoPicture, "no video track")
		}
		return nil, pictureErr
	}
	if sound == nil && soundErr != nil {
		return nil, soundErr
	}

	for _, x := range moov {
		kept := x.kind == "mvhd" ||
			x.kind == "trak" && (&x.body[0] == &picture.box.body[0] || sound != nil && &x.body[0] == &sound.box.body[0])
		if !kept {
			x.blank()
		}
	}
	used, longest, err := p.keepTrack(picture, times.scale)
	if err != nil {
		return nil, err
	}
	p.v.Mime, p.v.VideoCodec = "video/mp4", picture.codec
	if sound != nil {
		more, d, err := p.keepTrack(sound, times.scale)
		if err != nil {
			return nil, err
		}
		used = append(used, more...)
		longest = max(longest, d)
		p.v.AudioCodec = sound.codec
	}
	if longest > maxDuration.Seconds() {
		return nil, broken("duration %f s", longest)
	}
	p.v.Duration = time.Duration(longest * float64(time.Second))
	// The declared length may belong to a dropped track, or be a lie.
	if !times.setDuration(uint64(longest * float64(times.scale))) {
		return nil, broken("duration does not fit")
	}
	return used, nil
}

// header is the common start of mvhd, mdhd and (without a scale) tkhd.
type header struct {
	body  []byte
	long  bool
	scale uint32
}

func parseTimes(b []byte, longSize int) (header, error) {
	h := header{body: b, long: b[0] == 1}
	if b[0] > 1 || h.long && len(b) < longSize {
		return h, broken("bad header version")
	}
	if h.long {
		clear(b[4:20])
		h.scale = be.Uint32(b[20:])
	} else {
		clear(b[4:12])
		h.scale = be.Uint32(b[12:])
	}
	if h.scale == 0 {
		return h, broken("zero timescale")
	}
	return h, nil
}

func (h header) setDuration(d uint64) bool {
	if h.long {
		be.PutUint64(h.body[24:], d)
		return true
	}
	if d >= 1<<32-1 {
		return false
	}
	be.PutUint32(h.body[16:], uint32(d))
	return true
}

// track reads a trak and checks its codec. kind is empty until it is known.
func (p *mp4) track(b box) (t *track, kind string, err error) {
	t = &track{box: b}
	if t.top, err = p.children(b.body); err != nil {
		return nil, "", err
	}
	mdia, err := need(t.top, "mdia", 8)
	if err != nil {
		return nil, "", err
	}
	if t.media, err = p.children(mdia.body); err != nil {
		return nil, "", err
	}
	hdlr, err := need(t.media, "hdlr", 24)
	if err != nil {
		return nil, "", err
	}
	kind = string(hdlr.body[8:12])
	if kind != "vide" && kind != "soun" {
		return nil, kind, nil
	}
	t.video = kind == "vide"
	minf, err := need(t.media, "minf", 8)
	if err != nil {
		return nil, kind, err
	}
	if t.info, err = p.children(minf.body); err != nil {
		return nil, kind, err
	}
	stbl, err := need(t.info, "stbl", 8)
	if err != nil {
		return nil, kind, err
	}
	if t.table, err = p.children(stbl.body); err != nil {
		return nil, kind, err
	}
	stsd, err := need(t.table, "stsd", 8)
	if err != nil {
		return nil, kind, err
	}
	entries, err := p.children(stsd.body[8:])
	if err != nil {
		return nil, kind, err
	}
	if be.Uint32(stsd.body[4:]) != 1 || len(entries) != 1 {
		return nil, kind, refuse(Layout, "%d sample descriptions", len(entries))
	}
	if t.video {
		err = p.videoEntry(t, entries[0])
	} else {
		if be.Uint32(stsd.body) != 0 {
			return nil, kind, refuse(AudioCodec, "stsd version")
		}
		err = p.audioEntry(t, entries[0])
	}
	return t, kind, err
}

func (p *mp4) videoEntry(t *track, e box) (err error) {
	switch e.kind {
	case "avc1":
	case "hvc1", "hev1", "dvh1", "dvhe", "hvc2", "hev2", "lhv1":
		return refuse(HEVC, "%s", e.kind)
	case "encv", "drmi":
		return refuse(Encrypted, "%s", e.kind)
	default:
		return refuse(VideoCodec, "%q", e.kind)
	}
	if len(e.body) < 78 {
		return broken("short avc1")
	}
	if t.entry, err = p.children(e.body[78:]); err != nil {
		return err
	}
	avcc, err := need(t.entry, "avcC", 7)
	if err != nil {
		return err
	}
	if t.w, t.h, t.lenSize, err = parseAVCC(avcc.body); err != nil {
		return err
	}
	clear(e.body[42:74]) // compressor name
	pasp, err := pick(t.entry, "pasp")
	if err != nil {
		return err
	}
	if pasp.whole != nil {
		if len(pasp.body) < 8 {
			return broken("bad pasp")
		}
		if t.w, err = stretch(t.w, be.Uint32(pasp.body), be.Uint32(pasp.body[4:])); err != nil {
			return err
		}
	}
	t.codec = "h264"
	return nil
}

// stretch applies a pixel aspect ratio.
func stretch(w int, h, v uint32) (int, error) {
	if h == 0 || v == 0 || h == v {
		return w, nil
	}
	r := float64(h) / float64(v)
	if r < 1.0/16 || r > 16 {
		return 0, broken("pixel aspect ratio %d:%d", h, v)
	}
	return max(1, int(float64(w)*r+0.5)), nil
}

// audioEntry checks AAC and rewrites the entry to the plain MP4 form, which
// also covers the QuickTime one with the decoder setup inside a wave box.
func (p *mp4) audioEntry(t *track, e box) error {
	switch e.kind {
	case "mp4a":
	case "enca", "drms":
		return refuse(Encrypted, "%s", e.kind)
	default:
		return refuse(AudioCodec, "%q", e.kind)
	}
	if len(e.body) < 28 {
		return broken("short mp4a")
	}
	skip := 28
	switch v := be.Uint16(e.body[8:]); v {
	case 0:
	case 1:
		skip += 16
	default:
		return refuse(AudioCodec, "sound description version %d", v)
	}
	if len(e.body) < skip {
		return broken("short mp4a")
	}
	list, err := p.children(e.body[skip:])
	if err != nil {
		return err
	}
	esds, err := pick(list, "esds")
	if err != nil {
		return err
	}
	if esds.whole == nil {
		wave, err := need(list, "wave", 8)
		if err != nil {
			return err
		}
		if list, err = p.children(wave.body); err != nil {
			return err
		}
		if esds, err = need(list, "esds", 4); err != nil {
			return err
		}
	}
	if err := checkESDS(esds.body); err != nil {
		return err
	}
	clear(e.body[8:16]) // version, revision, vendor
	be.PutUint16(e.body[18:], 16)
	clear(e.body[20:24]) // compression id, packet size
	rest := e.body[28:]
	clear(rest[copy(rest, esds.whole):])
	if rest = rest[len(esds.whole):]; len(rest) >= 8 {
		be.PutUint32(rest, uint32(len(rest)))
		copy(rest[4:], "free")
	}
	t.codec = "aac"
	return nil
}

func checkESDS(b []byte) error {
	if len(b) < 4 {
		return broken("short esds")
	}
	b = b[4:]
	// next opens a descriptor and returns its content.
	next := func(b []byte, tag byte) []byte {
		if len(b) < 2 || b[0] != tag {
			return nil
		}
		n := 0
		for i := 1; i < len(b) && i <= 4; i++ {
			n = n<<7 | int(b[i]&0x7F)
			if b[i]&0x80 == 0 {
				if n > len(b)-i-1 {
					return nil
				}
				return b[i+1 : i+1+n]
			}
		}
		return nil
	}
	es := next(b, 3)
	if len(es) < 3 || es[2]&0xE0 != 0 {
		return broken("bad ES descriptor")
	}
	dec := next(es[3:], 4)
	if len(dec) < 13 {
		return broken("bad decoder descriptor")
	}
	if dec[0] != 0x40 && dec[0] != 0x67 {
		return refuse(AudioCodec, "object type %#x", dec[0])
	}
	r := &bits{b: next(dec[13:], 5)}
	kind := r.u(5)
	rate := r.u(4)
	if rate == 15 {
		r.u(24)
	}
	channels := r.u(4)
	if r.bad {
		return broken("bad AAC config")
	}
	if kind != 2 && kind != 5 && kind != 29 || rate == 13 || rate == 14 || channels < 1 || channels > 7 {
		return refuse(AudioCodec, "AAC type %d, rate %d, channels %d", kind, rate, channels)
	}
	return nil
}

// keepTrack validates the rest of a chosen track, blanks what is not needed
// and returns the media bytes it uses with its length in seconds.
func (p *mp4) keepTrack(t *track, movieScale uint32) ([]span, float64, error) {
	tkhd, err := need(t.top, "tkhd", 84)
	if err != nil {
		return nil, 0, err
	}
	matrix := tkhd.body[40:]
	if tkhd.body[0] == 1 {
		if len(tkhd.body) < 96 {
			return nil, 0, broken("short tkhd")
		}
		clear(tkhd.body[4:20])
		matrix = tkhd.body[52:]
	} else {
		clear(tkhd.body[4:12])
	}
	tkhd.body[3] |= 1 // enabled
	if t.video {
		if err := checkSize(t.w, t.h); err != nil {
			return nil, 0, err
		}
		p.v.Width, p.v.Height = t.w, t.h
		if be.Uint32(matrix) == 0 && be.Uint32(matrix[16:]) == 0 && be.Uint32(matrix[4:]) != 0 {
			p.v.Width, p.v.Height = t.h, t.w
		}
	}
	mdhd, err := need(t.media, "mdhd", 24)
	if err != nil {
		return nil, 0, err
	}
	times, err := parseTimes(mdhd.body, 36)
	if err != nil {
		return nil, 0, err
	}

	dinf, err := need(t.info, "dinf", 8)
	if err != nil {
		return nil, 0, err
	}
	if err := p.localData(dinf); err != nil {
		return nil, 0, err
	}
	for _, list := range [][]box{t.media, t.info} {
		hdlr, err := pick(list, "hdlr")
		if err != nil {
			return nil, 0, err
		}
		if len(hdlr.body) > 24 {
			clear(hdlr.body[24:]) // free text
		}
	}

	spans, ticks, err := p.samples(t)
	if err != nil {
		return nil, 0, err
	}
	length := float64(ticks) / float64(times.scale)
	if !times.setDuration(ticks) {
		return nil, 0, broken("duration does not fit")
	}
	edts, err := pick(t.top, "edts")
	if err != nil {
		return nil, 0, err
	}
	if edts.whole != nil {
		if length, err = p.edits(edts, length, movieScale); err != nil {
			return nil, 0, err
		}
	}

	blankOthers(t.top, "tkhd edts mdia ")
	blankOthers(t.media, "mdhd hdlr minf ")
	blankOthers(t.info, "vmhd smhd hdlr dinf stbl ")
	blankOthers(t.table, "stsd stts ctts cslg stsc stsz stco co64 stss sdtp sgpd sbgp ")
	blankOthers(t.entry, "avcC colr pasp clap btrt fiel ")
	return spans, length, nil
}

// localData refuses media stored outside of the file.
func (p *mp4) localData(dinf box) error {
	list, err := p.children(dinf.body)
	if err != nil {
		return err
	}
	dref, err := need(list, "dref", 8)
	if err != nil {
		return err
	}
	refs, err := p.children(dref.body[8:])
	if err != nil {
		return err
	}
	if len(refs) == 0 || uint64(be.Uint32(dref.body[4:])) != uint64(len(refs)) {
		return broken("bad dref")
	}
	for _, r := range refs {
		if len(r.body) < 4 || r.body[3]&1 == 0 {
			return refuse(Layout, "external media")
		}
		clear(r.body[4:])
	}
	blankOthers(list, "dref ")
	return nil
}

// edits returns the length of the track after its edit list.
func (p *mp4) edits(edts box, media float64, scale uint32) (float64, error) {
	list, err := p.children(edts.body)
	if err != nil {
		return 0, err
	}
	elst, err := need(list, "elst", 8)
	if err != nil {
		return 0, err
	}
	blankOthers(list, "elst ")
	size := 12
	if elst.body[0] == 1 {
		size = 20
	}
	rows, err := table(elst.body[4:], size)
	if err != nil {
		return 0, err
	}
	var shown, gaps float64
	for ; len(rows) > 0; rows = rows[size:] {
		var d float64
		var empty bool
		if size == 20 {
			d, empty = float64(be.Uint64(rows)), int64(be.Uint64(rows[8:])) == -1
		} else {
			d, empty = float64(be.Uint32(rows)), int32(be.Uint32(rows[4:])) == -1
		}
		if d /= float64(scale); empty {
			gaps += d
		} else {
			shown += d
		}
	}
	if shown > media+1 {
		return 0, broken("edit list longer than the media")
	}
	if shown == 0 {
		shown = media
	}
	return gaps + shown, nil
}

// table returns the rows of "count, rows" after checking they are all there.
func table(b []byte, row int) ([]byte, error) {
	if len(b) < 4 {
		return nil, broken("short table")
	}
	n := uint64(be.Uint32(b)) * uint64(row)
	if n > uint64(len(b)-4) {
		return nil, broken("table larger than its box")
	}
	clear(b[4+n:])
	return b[4 : 4+n], nil
}

// samples walks the sample tables. The work is bounded by the size of the
// tables and of the file, never by a count alone.
func (p *mp4) samples(t *track) (spans []span, ticks uint64, err error) {
	get := func(kind string, row int) []byte {
		if err != nil {
			return nil
		}
		var b box
		var rows []byte
		if b, err = need(t.table, kind, 8); err == nil {
			rows, err = table(b.body[4:], row)
		}
		return rows
	}
	stts, stsc := get("stts", 8), get("stsc", 12)
	offsets, wide := []byte(nil), 4
	if co64, e := pick(t.table, "co64"); e != nil {
		return nil, 0, e
	} else if co64.whole != nil {
		if stco, _ := pick(t.table, "stco"); stco.whole != nil {
			return nil, 0, broken("both stco and co64")
		}
		wide = 8
		offsets = get("co64", 8)
	} else {
		offsets = get("stco", 4)
	}
	if err != nil {
		return nil, 0, err
	}
	stsz, err := need(t.table, "stsz", 12)
	if err != nil {
		return nil, 0, err
	}
	same, total := be.Uint32(stsz.body[4:]), uint64(be.Uint32(stsz.body[8:]))
	var sizes []byte
	if same == 0 {
		if sizes, err = table(stsz.body[8:], 4); err != nil {
			return nil, 0, err
		}
	} else if total*uint64(same) > uint64(p.in.size) {
		return nil, 0, broken("more samples than data")
	}

	var timed uint64
	for ; len(stts) > 0; stts = stts[8:] {
		n, d := uint64(be.Uint32(stts)), uint64(be.Uint32(stts[4:]))
		timed += n
		if ticks += n * d; timed > total || n*d > 1<<52 || ticks > 1<<52 {
			return nil, 0, broken("bad stts")
		}
	}
	if timed != total || total == 0 {
		return nil, 0, broken("%d samples, %d timed", total, timed)
	}
	for _, x := range []struct {
		kind string
		row  int
	}{{"ctts", 8}, {"stss", 4}} {
		b, err := pick(t.table, x.kind)
		if err != nil {
			return nil, 0, err
		}
		if b.whole == nil {
			continue
		}
		if len(b.body) < 8 {
			return nil, 0, broken("short %s", x.kind)
		}
		rows, err := table(b.body[4:], x.row)
		if err != nil {
			return nil, 0, err
		}
		for last := uint32(0); x.kind == "stss" && len(rows) > 0; rows = rows[4:] {
			n := be.Uint32(rows)
			if n <= last || uint64(n) > total {
				return nil, 0, broken("bad stss")
			}
			last = n
		}
	}

	if len(stsc) == 0 || be.Uint32(stsc) != 1 {
		return nil, 0, broken("bad stsc")
	}
	left, picture := total, false
	budget := p.in.size // samples may not add up to more than the file
	for chunk := uint64(1); len(offsets) > 0; chunk++ {
		for len(stsc) >= 24 && uint64(be.Uint32(stsc[12:])) <= chunk {
			if be.Uint32(stsc[12:]) <= be.Uint32(stsc) {
				return nil, 0, broken("bad stsc")
			}
			stsc = stsc[12:]
		}
		if be.Uint32(stsc[8:]) != 1 {
			return nil, 0, broken("bad stsc")
		}
		start := uint64(be.Uint32(offsets))
		if wide == 8 {
			start = be.Uint64(offsets)
		}
		offsets = offsets[wide:]
		if start > uint64(p.in.size) {
			return nil, 0, broken("chunk past the end")
		}
		n := min(uint64(be.Uint32(stsc[4:])), left)
		left -= n
		at := int64(start)
		for range n {
			size := int64(same)
			if same == 0 {
				size = int64(be.Uint32(sizes))
				sizes = sizes[4:]
			}
			if size > p.in.size-at {
				return nil, 0, broken("sample past the end")
			}
			if budget -= size; budget < 0 {
				return nil, 0, broken("samples overlap")
			}
			if t.video {
				ok, err := p.nals(at, at+size, t.lenSize)
				if err != nil {
					return nil, 0, err
				}
				picture = picture || ok
			}
			at += size
		}
		if at == int64(start) {
			continue
		}
		if k := len(spans); k > 0 && spans[k-1].end == int64(start) {
			spans[k-1].end = at
		} else {
			spans = append(spans, span{int64(start), at})
		}
	}
	if left > 0 {
		return nil, 0, broken("%d samples without a chunk", left)
	}
	if t.video && !picture {
		return nil, 0, broken("no coded picture")
	}
	return spans, ticks, nil
}

// nals checks the framing of one H.264 sample and says whether it holds a
// coded picture.
func (p *mp4) nals(at, end int64, lenSize int) (picture bool, err error) {
	for at < end {
		h, err := p.in.upTo(at, end, lenSize+1)
		if err != nil {
			return false, err
		}
		if len(h) <= lenSize {
			return false, broken("cut NAL unit")
		}
		var n int64
		for _, c := range h[:lenSize] {
			n = n<<8 | int64(c)
		}
		kind := h[lenSize]
		at += int64(lenSize)
		if n < 1 || n > end-at || kind&0x80 != 0 {
			return false, broken("bad NAL unit")
		}
		switch kind & 31 {
		case 1, 2, 5:
			picture = true
		case 6:
			if n > maxSmall {
				return false, refuse(Layout, "SEI of %d bytes", n)
			}
			nal, err := p.in.at(at, int(n))
			if err != nil {
				return false, err
			}
			changed, err := scrubSEI(slices.Clone(nal))
			if err != nil {
				return false, err
			}
			if changed {
				if err := p.v.edit(edit{off: at, n: n, sei: true}); err != nil {
					return false, err
				}
			}
		}
		at += n
	}
	return picture, nil
}
