package video

import "encoding/binary"

// unescape drops emulation prevention bytes.
func unescape(b []byte) []byte {
	out := make([]byte, 0, len(b))
	run := 0
	for _, c := range b {
		if run >= 2 && c == 3 {
			run = 0
			continue
		}
		if c == 0 {
			run++
		} else {
			run = 0
		}
		out = append(out, c)
	}
	return out
}

// parseSPS checks a sequence parameter set and returns the cropped size.
func parseSPS(nal []byte) (w, h int, err error) {
	if len(nal) < 5 || nal[0]&0x9F != 7 {
		return 0, 0, broken("bad SPS")
	}
	r := &bits{b: unescape(nal[1:])}
	profile := r.u(8)
	r.u(8)
	level := r.u(8)
	r.ue()
	switch profile {
	case 66, 77:
	case 100:
		if chroma := r.ue(); chroma != 1 {
			return 0, 0, refuse(VideoProfile, "chroma format %d", chroma)
		}
		if r.ue() != 0 || r.ue() != 0 {
			return 0, 0, refuse(VideoProfile, "more than 8 bits")
		}
		r.u(1)
		if r.u(1) == 1 {
			for i := range 8 {
				if r.u(1) == 0 {
					continue
				}
				last, next := 8, 8
				for range map[bool]int{true: 16, false: 64}[i < 6] {
					if next != 0 {
						next = (last + r.se()) & 255
					}
					if next != 0 {
						last = next
					}
				}
			}
		}
	default:
		return 0, 0, refuse(VideoProfile, "H.264 profile %d", profile)
	}
	if level > 52 {
		return 0, 0, refuse(VideoProfile, "H.264 level %d", level)
	}
	r.ue()
	switch r.ue() {
	case 0:
		r.ue()
	case 1:
		r.u(1)
		r.ue()
		r.ue()
		n := r.ue()
		if n > 255 {
			return 0, 0, broken("bad SPS")
		}
		for range n {
			r.ue()
		}
	case 2:
	default:
		return 0, 0, broken("bad SPS")
	}
	r.ue()
	r.u(1)
	mbW, mapH := int64(r.ue())+1, int64(r.ue())+1
	frame := int64(r.u(1)) // 0 means interlaced
	if frame == 0 {
		r.u(1)
	}
	r.u(1)
	pw, ph := mbW*16, mapH*16*(2-frame)
	if r.u(1) == 1 {
		pw -= 2 * (int64(r.ue()) + int64(r.ue()))
		ph -= 2 * (2 - frame) * (int64(r.ue()) + int64(r.ue()))
	}
	if r.bad || pw < 1 || ph < 1 {
		return 0, 0, broken("bad SPS")
	}
	if pw > maxSide || ph > maxSide {
		return 0, 0, refuse(Dimensions, "%dx%d", pw, ph)
	}
	return int(pw), int(ph), nil
}

// parseAVCC checks an avcC record and returns the picture size and the number
// of bytes in front of each NAL unit.
func parseAVCC(b []byte) (w, h, lenSize int, err error) {
	if len(b) < 7 || b[0] != 1 {
		return 0, 0, 0, broken("bad avcC")
	}
	if lenSize = int(b[4]&3) + 1; lenSize == 3 {
		return 0, 0, 0, broken("bad NAL length size")
	}
	// next cuts off one length-prefixed parameter set.
	next := func() []byte {
		if len(b) < 2 {
			return nil
		}
		n := int(binary.BigEndian.Uint16(b))
		if n == 0 || len(b) < 2+n {
			return nil
		}
		nal := b[2 : 2+n]
		b = b[2+n:]
		return nal
	}
	count := int(b[5] & 31)
	b = b[6:]
	if count == 0 {
		return 0, 0, 0, broken("no SPS")
	}
	for i := range count {
		sw, sh, err := parseSPS(next())
		if err != nil {
			return 0, 0, 0, err
		}
		if i > 0 && (sw != w || sh != h) {
			return 0, 0, 0, refuse(Layout, "several picture sizes")
		}
		w, h = sw, sh
	}
	if len(b) < 1 || b[0] == 0 {
		return 0, 0, 0, broken("no PPS")
	}
	count = int(b[0])
	b = b[1:]
	for range count {
		if nal := next(); nal == nil || nal[0]&0x9F != 8 {
			return 0, 0, 0, broken("bad PPS")
		}
	}
	return w, h, lenSize, nil
}

// scrubSEI overwrites "user data unregistered" messages in an SEI NAL unit.
// Cameras and dashcams store GPS there. The length stays the same and no
// decoder needs the content.
func scrubSEI(nal []byte) (changed bool, err error) {
	// at maps payload bytes to their place in nal; pinned zeros belong to a
	// 00 00 03 escape and have to stay.
	at := make([]int32, 0, len(nal))
	pinned := map[int32]bool{}
	run := 0
	for i := 1; i < len(nal); i++ {
		if run >= 2 && nal[i] == 3 {
			pinned[int32(i-1)], pinned[int32(i-2)] = true, true
			run = 0
			continue
		}
		if nal[i] == 0 {
			run++
		} else {
			run = 0
		}
		at = append(at, int32(i))
	}
	for len(at) > 0 && nal[at[len(at)-1]] == 0 {
		at = at[:len(at)-1]
	}
	if len(at) > 0 && nal[at[len(at)-1]] == 0x80 {
		at = at[:len(at)-1]
	}
	number := func() (int, bool) {
		for v := 0; len(at) > 0; {
			c := nal[at[0]]
			at = at[1:]
			v += int(c)
			if c != 0xFF {
				return v, true
			}
		}
		return 0, false
	}
	for len(at) > 0 {
		kind, ok1 := number()
		size, ok2 := number()
		if !ok1 || !ok2 || size > len(at) {
			return false, broken("bad SEI")
		}
		if kind == 5 {
			for _, i := range at[:size] {
				if !pinned[i] && nal[i] != 0xFF {
					nal[i] = 0xFF
					changed = true
				}
			}
		}
		at = at[size:]
	}
	return changed, nil
}
