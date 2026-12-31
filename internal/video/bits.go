package video

// bits reads big-endian bit fields. Reading past the end sets bad.
type bits struct {
	b   []byte
	pos int
	bad bool
}

func (r *bits) u(n int) uint32 {
	var v uint32
	for range n {
		if r.pos >= len(r.b)*8 {
			r.bad = true
			return 0
		}
		v = v<<1 | uint32(r.b[r.pos/8]>>(7-r.pos%8)&1)
		r.pos++
	}
	return v
}

// ue reads an unsigned Exp-Golomb number.
func (r *bits) ue() uint32 {
	n := 0
	for r.u(1) == 0 {
		if n++; r.bad || n > 31 {
			r.bad = true
			return 0
		}
	}
	return 1<<n - 1 + r.u(n)
}

func (r *bits) se() int {
	v := int(r.ue())
	if v&1 == 1 {
		return (v + 1) / 2
	}
	return -v / 2
}
