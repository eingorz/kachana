package media

import "errors"

// maxOutput is the largest file made from one image. An upload has at most 20 MB,
// but a photo with transparency can grow several times when it becomes a PNG.
const maxOutput = 64 << 20

var errOutput = errors.New("the encoded image is too large")

// output collects what an encoder writes, up to max bytes. Unlike bytes.Buffer it
// never copies itself to grow while the decoded image is still in memory.
type output struct {
	parts [][]byte
	n     int
	max   int
}

func (o *output) Write(p []byte) (int, error) {
	if o.n+len(p) > o.max {
		return 0, errOutput
	}
	o.n += len(p)
	all := len(p)
	for len(p) > 0 {
		last := len(o.parts) - 1
		if last < 0 || len(o.parts[last]) == cap(o.parts[last]) {
			o.parts = append(o.parts, make([]byte, 0, min(max(4<<10, o.n), 1<<20)))
			last++
		}
		b := o.parts[last]
		n := min(len(p), cap(b)-len(b))
		o.parts[last] = append(b, p[:n]...)
		p = p[n:]
	}
	return all, nil
}

func (o *output) bytes() []byte {
	out := make([]byte, 0, o.n)
	for _, p := range o.parts {
		out = append(out, p...)
	}
	return out
}
