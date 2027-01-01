package media

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"io"
	"runtime/debug"
	"runtime/metrics"
)

// maxDecoded is how many bytes the decoder may need for one image. A 48 Mpx
// photo takes 73 MB, or 366 MB when it is progressive. Only one image is
// processed at a time, so this is about the peak of the whole server.
const maxDecoded = 384_000_000

// Source is an upload that stays on disk until its turn comes.
type Source interface {
	io.ReaderAt
	Size() int64
}

var turn = make(chan struct{}, 1)

// inTurn reads the file and calls fn when no other image is being processed.
func inTurn[T any](src Source, limit int64, fn func([]byte) (T, error)) (T, error) {
	var none T
	if src.Size() > limit {
		return none, ErrBytes
	}
	turn <- struct{}{}
	defer func() { <-turn }()
	data := make([]byte, src.Size())
	if _, err := io.ReadFull(io.NewSectionReader(src, 0, src.Size()), data); err != nil {
		return none, err
	}
	// The next image must not wait for the garbage collector to notice that
	// this one is gone. It stops the whole program, so not for small ones.
	before := allocatedBytes()
	defer func() {
		if allocatedBytes()-before > 32<<20 {
			debug.FreeOSMemory()
		}
	}()
	return fn(data)
}

// tidy gives back what decoding a large image left behind. Until the returned
// function is called, garbage is collected early: encoders make a lot of it for
// some kinds of pixels, and by default it may grow as large as the image itself.
// Only one image is in work, so nobody else changes the setting.
func tidy(img image.Image) (done func()) {
	if b := img.Bounds(); b.Dx()*b.Dy() < 8_000_000 {
		return func() {}
	}
	was := debug.SetGCPercent(10)
	debug.FreeOSMemory()
	return func() { debug.SetGCPercent(was) }
}

// allocatedBytes is everything allocated since the start.
func allocatedBytes() uint64 {
	s := []metrics.Sample{{Name: "/gc/heap/allocs:bytes"}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}

// decodedBytes estimates what the decoder allocates, including what it only
// needs on the way. It errs on the high side.
func decodedBytes(kind string, data []byte, cfg image.Config) int64 {
	pixels := int64(cfg.Width) * int64(cfg.Height)
	switch kind {
	case "image/jpeg":
		tenths, progressive := jpegSamples(data)
		n := pixels * tenths / 10
		if progressive {
			n += pixels * tenths / 10 * 4 // coefficients of the whole image, int32 each
		}
		if cfg.ColorModel == color.RGBAModel || cfg.ColorModel == color.CMYKModel {
			n += pixels * 4 // converted into another image
		}
		return n
	case "image/png":
		if len(data) < 29 {
			return 0 // refused by the decoder
		}
		depth, colour, interlaced := data[24], data[25], data[28] != 0
		n := pixels * 4
		if depth == 16 {
			n = pixels * 8
		} else if colour == 3 {
			n = pixels
		}
		if interlaced {
			n *= 2 // every pass is an image of its own
		}
		return n
	case "image/webp":
		if bytes.Contains(data[:min(len(data), 64)], []byte("VP8L")) {
			return pixels * 8 // transforms work on a copy
		}
		if len(data) > 20 && string(data[12:16]) == "VP8X" && data[20]&0x10 != 0 {
			return pixels * 11 // the alpha channel is a lossless image
		}
		return pixels * 3 / 2
	}
	return pixels
}

// jpegSamples returns ten times the number of samples per pixel and whether the
// file is progressive. An unusual layout counts as the worst one. It has to
// walk the segments exactly like image/jpeg, or a file could show each of them
// a different header.
func jpegSamples(data []byte) (tenths int64, progressive bool) {
	for p := 2; p+4 <= len(data); {
		if data[p] != 0xFF {
			p++ // the decoder skips junk between segments too
			continue
		}
		marker := data[p+1]
		if marker == 0xFF || marker == 0 || marker >= 0xD0 && marker <= 0xD7 {
			p++
			continue
		}
		n := int(binary.BigEndian.Uint16(data[p+2:]))
		if marker < 0xC0 || marker > 0xC2 {
			p += 2 + n
			continue
		}
		progressive = marker == 0xC2
		seg := data[p+4 : min(len(data), p+2+max(n, 2))]
		if len(seg) < 6 || len(seg) < 6+3*int(seg[5]) {
			break
		}
		comps := int(seg[5])
		if comps == 1 {
			return 10, progressive
		}
		if comps == 3 {
			y, cb, cr := seg[7], seg[10], seg[13]
			if cb == 0x11 && cr == 0x11 {
				switch y {
				case 0x12, 0x21:
					return 20, progressive
				case 0x22, 0x41:
					return 15, progressive
				case 0x42:
					return 13, progressive
				}
			}
			return 30, progressive
		}
		return 40, progressive
	}
	return 40, true
}
