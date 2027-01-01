package media

import (
	"bytes"
	"encoding/binary"
	"image"

	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

func webpAnimated(data []byte) bool {
	return len(data) > 20 && string(data[12:16]) == "VP8X" && data[20]&0x02 != 0
}

type chunk struct {
	id   string
	data []byte
}

// chunks splits a RIFF body. It reports false when a chunk does not fit.
func chunks(b []byte) (out []chunk, ok bool) {
	for len(b) >= 8 {
		n := int(binary.LittleEndian.Uint32(b[4:]))
		if n < 0 || n > len(b)-8 {
			return nil, false
		}
		out = append(out, chunk{string(b[:4]), b[8 : 8+n]})
		b = b[min(len(b), 8+n+n&1):]
	}
	return out, len(b) == 0
}

func appendChunk(b []byte, c chunk) []byte {
	b = append(b, c.id...)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(c.data)))
	b = append(b, c.data...)
	if len(c.data)&1 != 0 {
		b = append(b, 0)
	}
	return b
}

func webpFile(cs ...chunk) []byte {
	body := []byte("WEBP")
	for _, c := range cs {
		body = appendChunk(body, c)
	}
	return append(binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(body))), body...)
}

func uint24(b []byte) int { return int(b[0]) | int(b[1])<<8 | int(b[2])<<16 }

func extended(w, h int, flags byte) chunk {
	w, h = w-1, h-1
	return chunk{"VP8X", []byte{flags, 0, 0, 0, byte(w), byte(w >> 8), byte(w >> 16), byte(h), byte(h >> 8), byte(h >> 16)}}
}

// processWebP checks an animation in WebP. There is no encoder for WebP here, so
// the frames are decoded one by one as a proof that they are images, and the
// file is put together again from nothing but them. Metadata does not get in.
func processWebP(data []byte) (*Image, error) {
	size := int(binary.LittleEndian.Uint32(data[4:])) + 8
	if size < 12 || size > len(data) {
		return nil, ErrBroken
	}
	top, ok := chunks(data[12:size])
	if !ok || len(top) == 0 || top[0].id != "VP8X" || len(top[0].data) < 10 {
		return nil, ErrBroken
	}
	head := top[0].data
	w, h := uint24(head[4:])+1, uint24(head[7:])+1
	if w > maxStickerSide || h > maxStickerSide {
		return nil, ErrPixels
	}
	out := []chunk{extended(w, h, head[0]&0x12)} // animation and transparency
	var canvas *image.RGBA
	frames, pixels := 0, 0
	for _, c := range top[1:] {
		switch {
		case c.id == "ANIM" && len(c.data) >= 6 && len(out) == 1:
			out = append(out, chunk{"ANIM", c.data[:6]})
		case c.id == "ANMF" && len(c.data) >= 16 && len(out) > 1:
			at := image.Pt(2*uint24(c.data), 2*uint24(c.data[3:]))
			fw, fh := uint24(c.data[6:])+1, uint24(c.data[9:])+1
			if at.X+fw > w || at.Y+fh > h {
				return nil, ErrBroken
			}
			if frames, pixels = frames+1, pixels+fw*fh; frames > maxGIFFrames || pixels > maxGIFPixels {
				return nil, ErrPixels
			}
			img, parts, err := webpFrame(c.data[16:], fw, fh)
			if err != nil {
				return nil, err
			}
			if canvas == nil {
				canvas = image.NewRGBA(image.Rect(0, 0, w, h))
				draw.Draw(canvas, image.Rectangle{Min: at, Max: at.Add(image.Pt(fw, fh))}, img, img.Bounds().Min, draw.Src)
			}
			frame := append(bytes.Clone(c.data[:15]), c.data[15]&3)
			for _, p := range parts {
				frame = appendChunk(frame, p)
			}
			out = append(out, chunk{"ANMF", frame})
		}
	}
	if canvas == nil {
		return nil, ErrBroken
	}
	thumb, err := encode(fit(canvas, thumbSide), true)
	if err != nil {
		return nil, err
	}
	return &Image{Full: File{webpFile(out...), "image/webp", w, h}, Thumb: thumb}, nil
}

// webpFrame decodes one frame and returns the chunks that belong to it.
func webpFrame(b []byte, w, h int) (image.Image, []chunk, error) {
	all, ok := chunks(b)
	if !ok {
		return nil, nil, ErrBroken
	}
	var alpha, picture *chunk
	for i, c := range all {
		switch {
		case c.id == "ALPH" && alpha == nil && picture == nil:
			alpha = &all[i]
		case (c.id == "VP8 " || c.id == "VP8L") && picture == nil:
			picture = &all[i]
		}
	}
	if picture == nil {
		return nil, nil, ErrBroken
	}
	// The size inside decides how much memory the decoder takes.
	file := webpFile(*picture)
	if cfg, err := webp.DecodeConfig(bytes.NewReader(file)); err != nil || cfg.Width != w || cfg.Height != h {
		return nil, nil, ErrBroken
	}
	parts := []chunk{*picture}
	if alpha != nil && picture.id == "VP8 " {
		parts = []chunk{*alpha, *picture}
		file = webpFile(extended(w, h, 0x10), *alpha, *picture)
	}
	img, err := webp.Decode(bytes.NewReader(file))
	if err != nil || img.Bounds().Dx() != w || img.Bounds().Dy() != h {
		return nil, nil, ErrBroken
	}
	return img, parts, nil
}
