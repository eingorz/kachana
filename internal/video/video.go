// Package video checks untrusted MP4 and WebM uploads without decoding them.
// It lets through only what current Chrome, Firefox and Safari (including
// iPhones) can all play, and blanks metadata in place: every kept byte stays
// at its offset, so the picture, the sound and the index are not touched.
//
// Files are judged by content. Structure is checked down to every frame's
// framing, but frames are not decoded, so damage inside one can go unnoticed.
package video

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"
)

const (
	// DefaultMaxBytes is used when Process gets no limit.
	DefaultMaxBytes = 100 << 20

	maxSide     = 4096
	maxPixels   = 4096 * 2304
	maxDuration = 12 * time.Hour
	// Bounds on what is held in memory for one file.
	maxMoov  = 32 << 20
	maxBoxes = 10_000
	maxEdits = 1 << 18
	maxSmall = 64 << 10
)

// Reason says why a file was refused. Its value is stable and can serve as a
// translation key.
type Reason string

const (
	NotVideo     Reason = "not_video"
	TooBig       Reason = "too_big"
	Broken       Reason = "broken"
	HEVC         Reason = "hevc"
	VideoCodec   Reason = "video_codec"
	VideoProfile Reason = "video_profile"
	AudioCodec   Reason = "audio_codec"
	NoPicture    Reason = "no_picture"
	Dimensions   Reason = "dimensions"
	Layout       Reason = "layout"
	Encrypted    Reason = "encrypted"
)

var texts = map[Reason][2]string{ // Czech, English
	NotVideo: {"Tohle není video MP4 ani WebM.",
		"This is not an MP4 or WebM video."},
	TooBig: {"Video je moc velké. Zkrať ho nebo zmenši kvalitu.",
		"The video is too large. Shorten it or lower its quality."},
	Broken: {"Video je poškozené nebo neúplné. Zkus ho nahrát znovu.",
		"The video is damaged or incomplete. Try uploading it again."},
	HEVC: {"Video je ve formátu HEVC (H.265), který všem v prohlížeči nepůjde přehrát. Na iPhonu zapni Nastavení > Fotoaparát > Formáty > Nejkompatibilnější a natoč ho znovu, nebo ho převeď na H.264.",
		"The video uses HEVC (H.265), which will not play in everyone's browser. On an iPhone, turn on Settings > Camera > Formats > Most Compatible and record it again, or convert it to H.264."},
	VideoCodec: {"Tenhle formát obrazu nepřehrají všechny prohlížeče. Převeď video na MP4 s H.264.",
		"Not every browser can play this video format. Convert the video to MP4 with H.264."},
	VideoProfile: {"Video má barevnou hloubku nebo profil, který nepřehrají všechny prohlížeče. Převeď ho na běžné 8bitové H.264.",
		"The video has a colour depth or profile that not every browser can play. Convert it to standard 8-bit H.264."},
	AudioCodec: {"Zvuk ve videu nepřehrají všechny prohlížeče. Převeď ho na AAC (u WebM na Opus).",
		"Not every browser can play the audio in this video. Convert it to AAC (Opus for WebM)."},
	NoPicture: {"V souboru není žádný obraz.",
		"The file has no picture."},
	Dimensions: {"Video má moc velké rozlišení. Nejvyšší povolené je 4K.",
		"The video resolution is too high. The limit is 4K."},
	Layout: {"Soubor je uložený způsobem, který nejde bezpečně zpracovat. Vyexportuj ho znovu jako běžné MP4.",
		"The file is stored in a way that cannot be processed safely. Export it again as a regular MP4."},
	Encrypted: {"Video je chráněné proti kopírování a nepůjde přehrát.",
		"The video is copy-protected and cannot be played."},
}

// Text is the explanation for the uploader; lang is "cs" or "en".
func (r Reason) Text(lang string) string {
	t, ok := texts[r]
	if !ok {
		t = texts[Broken]
	}
	if lang == "cs" {
		return t[0]
	}
	return t[1]
}

// Error is a refused file. Any other error from this package is an I/O error.
type Error struct {
	Reason Reason
	Detail string // for logs only
}

func (e *Error) Error() string { return "video refused: " + string(e.Reason) + ": " + e.Detail }

func refuse(r Reason, format string, args ...any) error {
	return &Error{r, fmt.Sprintf(format, args...)}
}

func broken(format string, args ...any) error { return refuse(Broken, format, args...) }

type Info struct {
	Mime          string // video/mp4 or video/webm
	Width, Height int    // as displayed, after rotation
	Duration      time.Duration
	VideoCodec    string // h264, vp8 or vp9
	AudioCodec    string // aac, opus, vorbis or "" for a silent video
}

// Video is an accepted file. It reads from the source given to Process.
type Video struct {
	Info
	src   io.ReaderAt
	size  int64
	edits []edit
}

// Size is the exact number of bytes WriteTo produces.
func (v *Video) Size() int64 { return v.size }

// HeadSize is how many bytes Is needs.
const HeadSize = 12

// Is tells from the beginning of a file whether to give it to Process. Photos
// in HEIC and AVIF use the same container as MP4 but are not videos.
func Is(head []byte) bool {
	if len(head) < HeadSize {
		return false
	}
	if string(head[4:8]) == "ftyp" {
		switch string(head[8:12]) {
		case "heic", "heix", "heim", "heis", "mif1", "avif":
			return false
		}
		return true
	}
	return bytes.HasPrefix(head, []byte{0x1A, 0x45, 0xDF, 0xA3})
}

// Process checks an upload of the given size. The source must not change until
// WriteTo is done. Nothing but WriteTo output may be stored or served.
func Process(src io.ReaderAt, size, maxBytes int64) (*Video, error) {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxBytes
	}
	if size > maxBytes {
		return nil, refuse(TooBig, "%d bytes", size)
	}
	if size < 12 {
		return nil, refuse(NotVideo, "%d bytes", size)
	}
	in := &window{src: src, size: size}
	head, err := in.at(0, 12)
	if err != nil {
		return nil, err
	}
	v := &Video{src: src, size: size}
	switch {
	case string(head[4:8]) == "ftyp":
		err = (&mp4{in: in, v: v}).parse()
	case bytes.HasPrefix(head, []byte{0x1A, 0x45, 0xDF, 0xA3}):
		err = (&webm{in: in, v: v}).parse()
	default:
		err = refuse(NotVideo, "unknown signature")
	}
	if err != nil {
		return nil, err
	}
	if err := checkSize(v.Width, v.Height); err != nil {
		return nil, err
	}
	if v.Duration <= 0 || v.Duration > maxDuration {
		return nil, broken("duration %v", v.Duration)
	}
	slices.SortFunc(v.edits, func(a, b edit) int {
		if a.off < b.off {
			return -1
		}
		return 1
	})
	var end int64
	for _, e := range v.edits {
		if e.off < end || e.off+e.n > size {
			return nil, broken("overlapping structures")
		}
		end = e.off + e.n
	}
	return v, nil
}

func checkSize(w, h int) error {
	if w < 1 || h < 1 {
		return broken("size %dx%d", w, h)
	}
	if w > maxSide || h > maxSide || w*h > maxPixels {
		return refuse(Dimensions, "%dx%d", w, h)
	}
	return nil
}

// edit replaces n bytes at off: with data, with a scrubbed SEI unit, or with
// zeros.
type edit struct {
	off, n int64
	data   []byte
	sei    bool
}

func (v *Video) edit(e edit) error {
	if e.n == 0 {
		return nil
	}
	if len(v.edits) >= maxEdits {
		return refuse(Layout, "too many edits")
	}
	v.edits = append(v.edits, e)
	return nil
}

var zeros [32 << 10]byte

// WriteTo writes the cleaned file.
func (v *Video) WriteTo(w io.Writer) (int64, error) {
	var done int64
	buf := make([]byte, 256<<10)
	keep := func(to int64) error {
		n, err := io.CopyBuffer(struct{ io.Writer }{w}, struct{ io.Reader }{io.NewSectionReader(v.src, done, to-done)}, buf)
		if err == nil && n != to-done {
			err = io.ErrUnexpectedEOF
		}
		done += n
		return err
	}
	put := func(b []byte) error {
		n, err := w.Write(b)
		done += int64(n)
		return err
	}
	for _, e := range v.edits {
		if err := keep(e.off); err != nil {
			return done, err
		}
		switch {
		case e.sei:
			nal := make([]byte, e.n) // at most maxSmall
			if err := readFull(v.src, nal, e.off); err != nil {
				return done, err
			}
			if _, err := scrubSEI(nal); err != nil {
				return done, err
			}
			if err := put(nal); err != nil {
				return done, err
			}
		case e.data != nil:
			if err := put(e.data); err != nil {
				return done, err
			}
		default:
			for end := e.off + e.n; done < end; {
				if err := put(zeros[:min(end-done, int64(len(zeros)))]); err != nil {
					return done, err
				}
			}
		}
	}
	err := keep(v.size)
	return done, err
}

func readFull(r io.ReaderAt, b []byte, off int64) error {
	n, err := r.ReadAt(b, off)
	if n == len(b) {
		return nil
	}
	if err == nil || errors.Is(err, io.EOF) {
		return io.ErrUnexpectedEOF
	}
	return err
}

// window reads small pieces through one reused buffer.
type window struct {
	src  io.ReaderAt
	size int64
	buf  [maxSmall]byte
	off  int64
	n    int
}

// at returns n <= maxSmall bytes, valid until the next call.
func (w *window) at(off int64, n int) ([]byte, error) {
	if off < 0 || n < 0 || n > maxSmall || off > w.size-int64(n) {
		return nil, broken("read past the end")
	}
	if off < w.off || off+int64(n) > w.off+int64(w.n) {
		w.off, w.n = off, 0
		m := int(min(int64(len(w.buf)), w.size-off))
		if err := readFull(w.src, w.buf[:m], off); err != nil {
			return nil, err
		}
		w.n = m
	}
	i := int(off - w.off)
	return w.buf[i : i+n], nil
}

// upTo is at for a prefix that may be cut short by end.
func (w *window) upTo(off, end int64, n int) ([]byte, error) {
	return w.at(off, int(max(0, min(int64(n), end-off))))
}
