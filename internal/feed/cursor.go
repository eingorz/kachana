package feed

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
)

// ErrCursor means the cursor is damaged or from another version.
var ErrCursor = errors.New("feed: bad cursor")

// Version 1 is from when the feed had replies too.
const cursorVersion = 2

// encode packs the state into URL-safe text, usually 50 to 350 characters. The
// cursor is not secret and grants nothing: it holds post numbers only, and
// the user always comes from the session.
func (st *state) encode() string {
	b := []byte{cursorVersion}
	u := func(v uint64) { b = binary.AppendUvarint(b, v) }
	i := func(v int64) { b = binary.AppendVarint(b, v) }
	i(st.Newest)
	i(st.Floor)
	i(st.Seen)
	u(st.seed)
	u(st.slot)
	for _, p := range st.pos {
		i(p.after)
		i(p.end)
		u(uint64(len(p.taken)))
		last := p.after
		for _, t := range p.taken {
			u(uint64(t) - uint64(last))
			last = t
		}
	}
	u(uint64(len(st.recent)))
	for _, r := range st.recent {
		i(r.Post)
		i(r.Thread)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func decode(s string) (st state, err error) {
	if len(s) > 8192 {
		return st, ErrCursor
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(b) == 0 || b[0] != cursorVersion {
		return st, ErrCursor
	}
	b = b[1:]
	ok := true
	u := func() uint64 {
		v, n := binary.Uvarint(b)
		if n <= 0 {
			ok = false
			return 0
		}
		b = b[n:]
		return v
	}
	i := func() int64 {
		v, n := binary.Varint(b)
		if n <= 0 {
			ok = false
			return 0
		}
		b = b[n:]
		return v
	}
	st.Newest, st.Floor, st.Seen = i(), i(), i()
	st.seed, st.slot = u(), u()
	if st.Newest < 0 || st.Floor < 0 || st.Seen < 0 || st.Floor > st.Newest {
		return st, ErrCursor
	}
	for k := range st.pos {
		p := &st.pos[k]
		p.after, p.end = i(), i()
		n := u()
		if n > 4*lookahead { // deletions can push it over one lookahead
			return st, ErrCursor
		}
		last := p.after
		for range n {
			t := int64(uint64(last) + u())
			if t <= last {
				return st, ErrCursor
			}
			p.taken = append(p.taken, t)
			last = t
		}
	}
	n := u()
	if n > Gap {
		return st, ErrCursor
	}
	for range n {
		st.recent = append(st.recent, Item{i(), i()})
	}
	if !ok || len(b) > 0 {
		return st, ErrCursor
	}
	return st, nil
}
