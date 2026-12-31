// Package bordimport moves a BORD instance into Kachana from an SQL dump and,
// optionally, its uploads folder.
//
// The dump is parsed here, never run. It is read and checked to the end before
// the first write, and all writes happen inside one Target.Update.
// Passwords and e-mails are dropped while reading, see wanted in dump.go.
//
// To connect it, the core
//
//  1. adds the import_log table from sqlite_test.go as its next migration,
//  2. implements Target in internal/store; sqlite_test.go has every query and
//     only the files differ: decode them with media (Square for an avatar),
//     return ErrBadFile when that fails, and delete the files already written
//     when Update fails,
//  3. moves threads over the board limit to the archive at the end of Update,
//  4. calls Run, first with DryRun, and prints Summary.Text(lang) or
//     Message(err, lang).
package bordimport

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // the server may have no time zone files
)

// Kind says what a key given to Lookup and Remember belongs to.
type Kind string

const (
	KindCategory Kind = "category"
	KindBoard    Kind = "board"
	KindUser     Kind = "user"
	KindPost     Kind = "post"
	KindFile     Kind = "file"
	KindMissing  Kind = "missing" // a file row waiting for its file
)

// ErrBadFile is what AddFile and FillFile return (wrapped or not) for a file
// they cannot use. The import goes on and marks the file as missing. They must
// not leave anything behind in that case.
var ErrBadFile = errors.New("unusable file")

// Reader is the part a dry run needs.
type Reader interface {
	// Lookup returns the ID stored by Remember. A category or board that has
	// been deleted since counts as not found; a deleted post is still found,
	// so that a repeated import does not bring it back.
	Lookup(ctx context.Context, kind Kind, key string) (id int64, ok bool, err error)
	CategoryByName(ctx context.Context, name string) (id int64, ok bool, err error)
	BoardBySlug(ctx context.Context, slug string) (id int64, ok bool, err error)
	// UserByName ignores case, the same way as logging in does.
	UserByName(ctx context.Context, name string) (id int64, ok bool, err error)
	PostExists(ctx context.Context, number int64) (bool, error)
}

// Tx writes one import. IDs passed in come from the same Tx; 0 means none.
type Tx interface {
	Reader
	Remember(ctx context.Context, kind Kind, key string, id int64) error
	AddCategory(ctx context.Context, c Category) (id int64, err error)
	AddBoard(ctx context.Context, b Board, category int64) (id int64, err error)
	// AddUser creates an account without a password.
	AddUser(ctx context.Context, u User, avatar int64) (id int64, err error)
	// AddThread is called before the posts of the thread, first one included.
	AddThread(ctx context.Context, t Thread, board int64) error
	// AddPost stores the post under its number together with p.Refs, and moves
	// the bump of the thread forward if the post is newer. The author is 0
	// exactly when p.Anonymous: nobody knows who wrote it.
	AddPost(ctx context.Context, p Post, author, file int64) error
	AddFile(ctx context.Context, f File) (id int64, err error)
	// FillFile supplies the file of a row that was missing. It does nothing
	// when the row is gone.
	FillFile(ctx context.Context, id int64, f File) error
	// ReservePosts makes sure new posts get at least this number.
	ReservePosts(ctx context.Context, next int64) error
}

// Target is the instance that receives the import.
type Target interface {
	View(ctx context.Context, fn func(Reader) error) error
	// Update commits when fn returns nil. Otherwise nothing may remain, files
	// on disk included.
	Update(ctx context.Context, fn func(Tx) error) error
}

// File is an attachment or an avatar.
type File struct {
	Name   string // only for messages, do not build a path from it
	Avatar bool
	// Open is nil when the file is missing.
	Open func() (io.ReadCloser, error)
}

type Options struct {
	Uploads  string         // folder, may be empty
	Location *time.Location // of the times in the dump; nil = Europe/Prague, as in BORD
	Lang     string         // "cs" or "en", for the category of stray boards
	DryRun   bool

	// Decisions about colliding names, by the name in BORD or by "#" and the
	// user number there. Rename gives the
	// imported account a new name, Link signs the old posts to an account that
	// already exists here. Nothing is ever linked just because names match.
	Rename map[string]string
	Link   map[string]string
}

// Prague is the zone hard-coded in BORD.
func Prague() *time.Location {
	loc, err := time.LoadLocation("Europe/Prague")
	if err != nil {
		panic(err) // embedded above
	}
	return loc
}

// Run imports the dump, or only inspects it when opt.DryRun is set. A dry run
// works without a target too, it just cannot see collisions with it. With name
// or number collisions the summary comes along with the error.
func Run(ctx context.Context, dump io.Reader, target Target, opt Options) (*Summary, error) {
	files, err := openUploads(opt.Uploads)
	if err != nil {
		return nil, err
	}
	defer files.close()
	data, err := Read(ctxReader{ctx, dump}, opt)
	if err != nil {
		return nil, err
	}
	var p *plan
	if opt.DryRun {
		look := func(r Reader) (err error) {
			p, err = newPlan(ctx, r, data, files, opt)
			return err
		}
		if target == nil {
			err = look(empty{})
		} else {
			err = target.View(ctx, look)
		}
		if err != nil {
			return nil, err
		}
		return p.sum, nil
	}
	if target == nil {
		return nil, errors.New("bordimport: no target")
	}
	err = target.Update(ctx, func(tx Tx) (err error) {
		if p, err = newPlan(ctx, tx, data, files, opt); err != nil {
			return err
		}
		if len(p.sum.NameCollisions) > 0 {
			return newError("name_conflict", p.sum.NameCollisions)
		}
		if len(p.sum.PostCollisions) > 0 {
			return newError("post_conflict", p.sum.PostCollisions)
		}
		return p.write(ctx, tx)
	})
	if err != nil {
		var e *Error
		if !errors.As(err, &e) {
			return nil, wrapError(err, "write")
		}
		if p != nil && p.sum.Blocked() {
			p.sum.DryRun = true // nothing was written
			return p.sum, err
		}
		return nil, err
	}
	return p.sum, nil
}

type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c ctxReader) Read(b []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(b)
}

// empty stands for an instance with nothing in it.
type empty struct{}

func (empty) Lookup(context.Context, Kind, string) (int64, bool, error)   { return 0, false, nil }
func (empty) CategoryByName(context.Context, string) (int64, bool, error) { return 0, false, nil }
func (empty) BoardBySlug(context.Context, string) (int64, bool, error)    { return 0, false, nil }
func (empty) UserByName(context.Context, string) (int64, bool, error)     { return 0, false, nil }
func (empty) PostExists(context.Context, int64) (bool, error)             { return false, nil }

// Keys carry something that never changed in BORD besides the number, so the
// dump of another BORD cannot be mistaken for a repeated import.
func (c Category) key() string { return strconv.FormatInt(c.OldID, 10) + ":" + c.Name }
func (b Board) key() string    { return strconv.FormatInt(b.OldID, 10) + ":" + b.OldSlug }
func (u User) key() string     { return strconv.FormatInt(u.OldID, 10) + ":" + u.oldName }
func (p Post) key() string     { return strconv.FormatInt(p.Number, 10) + "@" + p.stamp }

// fileRef is a file mentioned by a post or a user.
type fileRef struct {
	name, key string
	avatar    bool
	ok        bool
}

func (u User) file() fileRef { return fileRef{name: u.Avatar, key: "user:" + u.key(), avatar: true} }
func (p Post) file() fileRef { return fileRef{name: p.File, key: "post:" + p.key()} }

type fill struct {
	ref fileRef
	id  int64
}

// plan decides what to do with every record using reads only.
type plan struct {
	data  *Data
	files *uploads
	sum   *Summary

	// IDs here by old ID; what is not in them has to be added.
	categories, boards, users map[int64]int64
	names                     map[int64]string // new names of renamed users
	linked                    map[int64]bool   // matched to something that was here before
	known                     map[int64]bool   // posts of an earlier import
	skip                      map[int64]bool
	checked                   map[string]error
	fills                     []fill
}

var goodName = regexp.MustCompile(`^[\p{Latin}0-9][\p{Latin}0-9_.-]{1,23}$`)

func newPlan(ctx context.Context, r Reader, data *Data, files *uploads, opt Options) (*plan, error) {
	p := &plan{data: data, files: files, sum: newSummary(data, opt),
		categories: map[int64]int64{}, boards: map[int64]int64{}, users: map[int64]int64{},
		names: map[int64]string{}, linked: map[int64]bool{}, known: map[int64]bool{}, skip: map[int64]bool{}, checked: map[string]error{}}
	for _, step := range []func(context.Context, Reader, Options) error{p.planBoards, p.planUsers, p.planPosts} {
		if err := step(ctx, r, opt); err != nil {
			return nil, err
		}
	}
	return p, nil
}

func (p *plan) planBoards(ctx context.Context, r Reader, _ Options) error {
	for _, c := range p.data.Categories {
		id, ok, err := r.Lookup(ctx, KindCategory, c.key())
		if err == nil && !ok {
			id, ok, err = r.CategoryByName(ctx, c.Name)
		}
		if err != nil {
			return err
		}
		if ok {
			p.categories[c.OldID] = id
		}
		p.sum.Categories.add(ok)
	}
	for _, b := range p.data.Boards {
		id, ok, err := r.Lookup(ctx, KindBoard, b.key())
		if err == nil && !ok {
			if id, ok, err = r.BoardBySlug(ctx, b.Slug); ok {
				p.sum.MergedBoards = append(p.sum.MergedBoards, "/"+b.Slug+"/")
			}
		}
		if err != nil {
			return err
		}
		if ok {
			p.boards[b.OldID] = id
		}
		p.sum.Boards.add(ok)
	}
	return nil
}

func (p *plan) planUsers(ctx context.Context, r Reader, opt Options) error {
	old := map[string]bool{}
	for _, u := range p.data.Users {
		old[u.oldName], old[u.number()] = true, true
	}
	for _, m := range []map[string]string{opt.Rename, opt.Link} {
		for name := range m {
			if !old[name] {
				return newError("choice", printable(name))
			}
		}
	}
	taken := map[string]bool{}
	for _, u := range p.data.Users {
		id, ok, err := r.Lookup(ctx, KindUser, u.key())
		if err != nil {
			return err
		}
		if ok {
			p.users[u.OldID] = id
			p.sum.Users.add(true)
			if err := p.planFill(ctx, r, u.file()); err != nil {
				return err
			}
			continue
		}
		account, link := u.choice(opt.Link)
		name, rename := u.choice(opt.Rename)
		if link {
			if rename {
				return newError("choice_twice", u.label())
			}
			if id, ok, err = r.UserByName(ctx, account); err != nil {
				return err
			}
			if !ok {
				return newError("link", u.label(), printable(account))
			}
			p.users[u.OldID] = id
			p.linked[u.OldID] = true
			p.sum.Users.add(true)
			continue
		}
		label := u.label()
		if rename {
			if name = strings.TrimSpace(name); name == "" {
				return newError("choice_empty", label)
			}
			p.names[u.OldID] = name
			label += " → " + printable(name)
		} else {
			name = u.Name
		}
		if _, ok, err = r.UserByName(ctx, name); err != nil {
			return err
		}
		if key := strings.ToLower(name); ok || taken[key] {
			p.sum.NameCollisions = append(p.sum.NameCollisions, label)
		} else {
			taken[key] = true
		}
		if !goodName.MatchString(name) {
			p.sum.OddNames = append(p.sum.OddNames, u.OldID)
		}
		p.sum.Users.add(false)
		if _, err := p.check(u.file()); err != nil {
			return err
		}
	}
	return nil
}

func (p *plan) planPosts(ctx context.Context, r Reader, _ Options) error {
	for _, n := range p.data.Posts {
		_, ok, err := r.Lookup(ctx, KindPost, n.key())
		if err != nil {
			return err
		}
		if ok {
			p.known[n.Number] = true
		}
	}
	exists := map[int64]bool{}
	for _, t := range p.data.Threads {
		if p.known[t.Number] {
			ok, err := r.PostExists(ctx, t.Number)
			if err != nil {
				return err
			}
			exists[t.Number] = ok
		}
		p.sum.Threads.add(p.known[t.Number])
	}
	for _, n := range p.data.Posts {
		if p.known[n.Number] {
			p.sum.Posts.add(true)
			if err := p.planFill(ctx, r, n.file()); err != nil {
				return err
			}
			continue
		}
		if p.known[n.Thread] && !exists[n.Thread] {
			p.skip[n.Number] = true
			p.sum.Gone = append(p.sum.Gone, n.Number)
			p.sum.Posts.Total++
			continue
		}
		ok, err := r.PostExists(ctx, n.Number)
		if err != nil {
			return err
		}
		if ok {
			p.sum.PostCollisions = append(p.sum.PostCollisions, n.Number)
		}
		p.sum.Posts.add(false)
		if _, err := p.check(n.file()); err != nil {
			return err
		}
	}
	return nil
}

// look inspects a file at most once per run.
func (p *plan) look(name string) error {
	err, ok := p.checked[name]
	if !ok {
		err = p.files.check(name)
		p.checked[name] = err
	}
	return err
}

// check counts a file and reports whether it can be used.
func (p *plan) check(f fileRef) (bool, error) {
	if f.name == "" {
		return false, nil
	}
	err := p.look(f.name)
	switch {
	case err == nil:
	case errors.Is(err, fs.ErrNotExist):
		p.sum.Missing = append(p.sum.Missing, printable(f.name))
	case errors.Is(err, errRefused):
		p.sum.Refused = append(p.sum.Refused, printable(f.name))
	default:
		return false, wrapError(err, "uploads")
	}
	p.sum.Files.add(false)
	return err == nil, nil
}

// planFill finds files that were missing last time and are here now.
func (p *plan) planFill(ctx context.Context, r Reader, f fileRef) error {
	if f.name == "" {
		return nil
	}
	_, done, err := r.Lookup(ctx, KindFile, f.key)
	if err != nil {
		return err
	}
	if done {
		p.sum.Files.add(true)
		return nil
	}
	id, ok, err := r.Lookup(ctx, KindMissing, f.key)
	if err != nil || !ok {
		return err
	}
	usable, err := p.check(f)
	if usable {
		p.fills = append(p.fills, fill{f, id})
	}
	p.sum.Filled = len(p.fills)
	return err
}

func (p *plan) open(f fileRef) File {
	return File{Name: f.name, Avatar: f.avatar, Open: func() (io.ReadCloser, error) { return p.files.open(f.name) }}
}

func (p *plan) refuse(f fileRef) { p.sum.Refused = append(p.sum.Refused, printable(f.name)) }

func (p *plan) addFile(ctx context.Context, tx Tx, f fileRef) (int64, error) {
	if f.name == "" {
		return 0, nil
	}
	file, kind := p.open(f), KindFile
	if p.look(f.name) != nil {
		file.Open, kind = nil, KindMissing
	}
	id, err := tx.AddFile(ctx, file)
	if kind == KindFile && errors.Is(err, ErrBadFile) {
		p.refuse(f)
		file.Open, kind = nil, KindMissing
		id, err = tx.AddFile(ctx, file)
	}
	if err != nil {
		return 0, err
	}
	return id, tx.Remember(ctx, kind, f.key, id)
}

func (p *plan) write(ctx context.Context, tx Tx) error {
	// remember writes the pair down unless an earlier import already did.
	remember := func(kind Kind, key string, id int64) error {
		if _, ok, err := tx.Lookup(ctx, kind, key); ok || err != nil {
			return err
		}
		return tx.Remember(ctx, kind, key, id)
	}
	for _, c := range p.data.Categories {
		id, ok := p.categories[c.OldID]
		if !ok {
			var err error
			if id, err = tx.AddCategory(ctx, c); err != nil {
				return err
			}
			p.categories[c.OldID] = id
		}
		if err := remember(KindCategory, c.key(), id); err != nil {
			return err
		}
	}
	for _, b := range p.data.Boards {
		id, ok := p.boards[b.OldID]
		if !ok {
			var err error
			if id, err = tx.AddBoard(ctx, b, p.categories[b.category]); err != nil {
				return err
			}
			p.boards[b.OldID] = id
		}
		if err := remember(KindBoard, b.key(), id); err != nil {
			return err
		}
	}
	for _, u := range p.data.Users {
		id, ok := p.users[u.OldID]
		if !ok {
			key := u.key()
			avatar, err := p.addFile(ctx, tx, u.file())
			if err != nil {
				return err
			}
			if name, ok := p.names[u.OldID]; ok {
				u.Name = name
			}
			if id, err = tx.AddUser(ctx, u, avatar); err != nil {
				return err
			}
			p.users[u.OldID] = id
			if err := tx.Remember(ctx, KindUser, key, id); err != nil {
				return err
			}
		} else if p.linked[u.OldID] {
			if err := tx.Remember(ctx, KindUser, u.key(), id); err != nil {
				return err
			}
		}
	}
	for _, t := range p.data.Threads {
		if !p.known[t.Number] {
			if err := tx.AddThread(ctx, t, p.boards[t.board]); err != nil {
				return err
			}
		}
	}
	for _, n := range p.data.Posts {
		if p.known[n.Number] || p.skip[n.Number] {
			continue
		}
		file, err := p.addFile(ctx, tx, n.file())
		if err != nil {
			return err
		}
		var author int64
		if !n.Anonymous {
			author = p.users[n.user]
		}
		if err := tx.AddPost(ctx, n, author, file); err != nil {
			return err
		}
		if err := tx.Remember(ctx, KindPost, n.key(), n.Number); err != nil {
			return err
		}
	}
	for _, f := range p.fills {
		err := tx.FillFile(ctx, f.id, p.open(f.ref))
		if errors.Is(err, ErrBadFile) {
			p.refuse(f.ref)
			p.sum.Filled--
			continue
		}
		if err != nil {
			return err
		}
		if err := tx.Remember(ctx, KindFile, f.ref.key, f.id); err != nil {
			return err
		}
	}
	return tx.ReservePosts(ctx, p.data.NextPost)
}
