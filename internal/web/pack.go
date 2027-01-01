package web

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/eingorz/kachana/internal/auth"
	"github.com/eingorz/kachana/internal/emotes"
	"github.com/eingorz/kachana/internal/media"
	"github.com/eingorz/kachana/internal/store"
)

const packWaits = 30 * time.Minute

// pack is an import of reactions that waits for the admin to confirm it.
type pack struct {
	token string
	user  int64
	items []packItem
}

type packItem struct {
	emotes.Emote
	image *media.Image // checked and processed
}

// packs holds the last one. It is in memory and never in the uploads, so an
// import nobody confirms leaves nothing behind.
type packs struct {
	mu    sync.Mutex
	last  *pack
	timer *time.Timer
}

func (p *packs) put(x *pack) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.timer != nil {
		p.timer.Stop()
	}
	p.last = x
	p.timer = time.AfterFunc(packWaits, func() { p.drop(x) })
}

func (p *packs) drop(x *pack) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.last == x {
		p.last = nil
	}
}

func (q *request) pack() (*pack, error) {
	p := &q.s.packs
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.last == nil || p.last.user != q.user.ID || p.last.token != q.PathValue("token") {
		return nil, httpError{http.StatusNotFound, "error.pack_gone"}
	}
	return p.last, nil
}

func (s *Server) exportReactions(q *request) error {
	all, err := s.store.Reactions(q.Context())
	if err != nil {
		return err
	}
	list := make([]emotes.Emote, len(all))
	for i, r := range all {
		list[i] = emotes.Emote{Name: r.Name, Position: r.Position, Retired: r.Retired}
	}
	h := q.w.Header()
	h.Set("Content-Type", "application/zip")
	h.Set("Content-Disposition", `attachment; filename="emotes.zip"`)
	if err := emotes.Write(q.w, list, func(i int) (io.ReadCloser, string, error) {
		return s.store.OpenFile(q.Context(), all[i].Key, false)
	}); err != nil {
		s.log.Printf("export of reactions: %v", err)
		panic(http.ErrAbortHandler) // a part of a zip must not look finished
	}
	return nil
}

func packError(err error) error {
	var bad *emotes.Error
	if errors.As(err, &bad) {
		return invalid(bad.Key, bad.Args...)
	}
	return err
}

// readPack checks an uploaded package and keeps it for the overview.
func (s *Server) readPack(q *request) error {
	f, size, err := q.file("pack")
	if err != nil {
		return err
	}
	if f == nil {
		return q.showReactions(invalid("error.pack_pick"))
	}
	list, err := emotes.Read(f, size)
	if err != nil {
		if err = packError(err); isFormError(err) {
			return q.showReactions(err)
		}
		return err
	}
	p := &pack{token: auth.Token(), user: q.user.ID, items: make([]packItem, len(list))}
	for i, e := range list {
		p.items[i].Emote = e
		if e.Problem != nil {
			continue
		}
		im, err := media.PackedSticker(bytes.NewReader(e.Image))
		p.items[i].Image = nil
		if err != nil {
			// The same words as for a single upload.
			if p.items[i].Problem = imageError(err); !isFormError(p.items[i].Problem) {
				return err
			}
			if errors.Is(err, media.ErrType) || errors.Is(err, media.ErrBytes) || errors.Is(err, media.ErrPixels) {
				p.items[i].Problem = invalid("error.reaction_image")
			}
		}
		p.items[i].image = im
	}
	if err := q.recheck(); err != nil {
		return err
	}
	s.packs.put(p)
	return q.redirect("/admin/reactions/import/" + p.token)
}

// packRow is a line of the overview. State is new, same, clash or bad.
type packRow struct {
	N        int
	Name     string
	State    string
	Problem  string
	Position int
	Retired  bool
	Old      store.Reaction
	Differs  bool   // the image, not only the order
	Choice   string // keep, replace or rename
	NewName  string
}

type packData struct {
	Token                 string
	Rows                  []packRow
	New, Same, Clash, Bad int
}

// rows compares the package with the reactions as they are now.
func (q *request) packRows(p *pack) (packData, error) {
	d := packData{Token: p.token}
	all, err := q.s.store.Reactions(q.Context())
	if err != nil {
		return d, err
	}
	have, used := map[string]store.Reaction{}, map[string]bool{}
	for _, r := range all {
		have[r.Name], used[r.Name] = r, true
	}
	for _, it := range p.items {
		used[it.Name] = true
	}
	for i, it := range p.items {
		row := packRow{N: i, Name: it.Name, Position: it.Position, Retired: it.Retired, State: "new"}
		old, exists := have[it.Name]
		switch {
		case it.Problem != nil:
			row.State = "bad"
			d.Bad++
			row.Problem = q.explain(it.Problem)
		case !exists:
			d.New++
		default:
			same, err := q.sameImage(old, it.image)
			if err != nil {
				return d, err
			}
			row.Old, row.Differs = old, !same
			if same && old.Position == it.Position && old.Retired == it.Retired {
				row.State = "same"
				d.Same++
				break
			}
			row.State, row.Choice = "clash", "keep"
			d.Clash++
			for n := 2; row.NewName == "" || used[row.NewName]; n++ {
				end := "_" + strconv.Itoa(n)
				row.NewName = it.Name[:min(len(it.Name), 24-len(end))] + end
			}
			used[row.NewName] = true
		}
		d.Rows = append(d.Rows, row)
	}
	return d, nil
}

func (q *request) explain(err error) string {
	err = packError(err)
	var fe formError
	if errors.As(err, &fe) {
		return q.T(fe.key, fe.args...)
	}
	return err.Error()
}

// sameImage compares pictures after the same processing: a stored one may come
// from an older version that encoded it in another way.
func (q *request) sameImage(old store.Reaction, im *media.Image) (bool, error) {
	f, _, err := q.s.store.OpenFile(q.Context(), old.Key, false)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		return false, err
	}
	if bytes.Equal(data, im.Full.Data) {
		return true, nil
	}
	again, err := media.PackedSticker(bytes.NewReader(data))
	return err == nil && bytes.Equal(again.Full.Data, im.Full.Data), nil
}

func (q *request) showPack(d packData, formErr error) error {
	status := http.StatusOK
	if formErr != nil {
		status = http.StatusUnprocessableEntity
	}
	return q.renderErr(status, "reactions-import", q.T("pack.title"), d, formErr)
}

func (s *Server) packPage(q *request) error {
	p, err := q.pack()
	if err != nil {
		return err
	}
	d, err := q.packRows(p)
	if err != nil {
		return err
	}
	return q.showPack(d, nil)
}

// packImage shows a picture that is not saved yet.
func (s *Server) packImage(q *request) error {
	p, err := q.pack()
	if err != nil {
		return err
	}
	n, err := strconv.Atoi(q.PathValue("n"))
	if err != nil || n < 0 || n >= len(p.items) || p.items[n].image == nil {
		return errNotFound
	}
	h := q.w.Header()
	h.Set("Content-Type", p.items[n].image.Full.Mime)
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	_, _ = q.w.Write(p.items[n].image.Full.Data)
	return nil
}

// savePack does what was chosen, all of it or nothing.
func (s *Server) savePack(q *request) error {
	p, err := q.pack()
	if err != nil {
		return err
	}
	d, err := q.packRows(p)
	if err != nil {
		return err
	}
	if d.Bad > 0 {
		return q.showPack(d, invalid("pack.has_bad"))
	}
	var changes []store.ReactionChange
	var wrong error
	for i := range d.Rows {
		row := &d.Rows[i]
		c := store.ReactionChange{Reaction: store.Reaction{Name: row.Name, Position: row.Position, Retired: row.Retired}, Image: p.items[row.N].image}
		if row.State == "same" {
			continue
		}
		if row.State == "clash" {
			n := strconv.Itoa(row.N)
			if v := q.PostFormValue("choice" + n); v != "" {
				row.Choice = v
			}
			switch row.Choice {
			case "keep":
				continue
			case "replace":
				c.ID = row.Old.ID
				if !row.Differs {
					c.Image = nil
				}
			case "rename":
				row.NewName = strings.ToLower(strings.Trim(q.text("name"+n), ": "))
				if c.Name = row.NewName; !emotes.ValidName(c.Name) {
					wrong = invalid("error.reaction_name")
				}
			default:
				return errBadInput
			}
		}
		changes = append(changes, c)
	}
	if wrong == nil && len(changes) > 0 {
		err = s.store.ChangeReactions(q.Context(), changes)
		if errors.Is(err, store.ErrNameTaken) {
			wrong, err = invalid("error.reaction_taken"), nil
		}
	}
	if wrong != nil {
		return q.showPack(d, wrong)
	}
	if err != nil {
		return err
	}
	s.packs.drop(p)
	return q.redirect("/admin/reactions?ok=imported")
}
