package bordimport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"
)

type memPost struct {
	Post
	author, file int64
}

type memFile struct {
	name    string
	data    string
	missing bool
}

type state struct {
	log        map[string]int64
	next       int64
	categories map[int64]string
	boards     map[int64]Board
	boardIn    map[int64]int64
	users      map[int64]User
	avatars    map[int64]int64
	threads    map[int64]Thread
	threadIn   map[int64]int64
	posts      map[int64]memPost
	files      map[int64]memFile
	reserved   int64
}

func (s state) clone() state {
	s.log, s.categories, s.boards, s.boardIn = maps.Clone(s.log), maps.Clone(s.categories), maps.Clone(s.boards), maps.Clone(s.boardIn)
	s.users, s.avatars, s.threads, s.threadIn = maps.Clone(s.users), maps.Clone(s.avatars), maps.Clone(s.threads), maps.Clone(s.threadIn)
	s.posts, s.files = maps.Clone(s.posts), maps.Clone(s.files)
	return s
}

// memory is a Target whose Update really is a transaction.
type memory struct {
	state
	updates int
	failAt  int // fail on this write, 0 = never
	badFile string
}

func newMemory() *memory {
	return &memory{state: state{log: map[string]int64{}, next: 1000, categories: map[int64]string{}, boards: map[int64]Board{},
		boardIn: map[int64]int64{}, users: map[int64]User{}, avatars: map[int64]int64{}, threads: map[int64]Thread{},
		threadIn: map[int64]int64{}, posts: map[int64]memPost{}, files: map[int64]memFile{}}}
}

func (m *memory) View(_ context.Context, fn func(Reader) error) error {
	return fn(struct{ Reader }{&memTx{state: m.state.clone(), m: m}})
}

func (m *memory) Update(_ context.Context, fn func(Tx) error) error {
	tx := &memTx{state: m.state.clone(), m: m}
	if err := fn(tx); err != nil {
		return err
	}
	m.state = tx.state
	m.updates++
	return nil
}

type memTx struct {
	state
	m      *memory
	writes int
}

var errDisk = errors.New("disk full")

func (t *memTx) id() (int64, error) {
	t.next++
	return t.next, t.wrote()
}

func (t *memTx) wrote() error {
	if t.writes++; t.writes == t.m.failAt {
		return errDisk
	}
	return nil
}

func (t *memTx) Lookup(_ context.Context, k Kind, key string) (int64, bool, error) {
	id, ok := t.log[string(k)+" "+key]
	return id, ok, nil
}

func (t *memTx) Remember(_ context.Context, k Kind, key string, id int64) error {
	if _, ok := t.log[string(k)+" "+key]; ok {
		return fmt.Errorf("remembered twice: %s", k)
	}
	t.log[string(k)+" "+key] = id
	return t.wrote()
}

func (t *memTx) CategoryByName(_ context.Context, name string) (int64, bool, error) {
	for id, n := range t.categories {
		if n == name {
			return id, true, nil
		}
	}
	return 0, false, nil
}

func (t *memTx) BoardBySlug(_ context.Context, slug string) (int64, bool, error) {
	for id, b := range t.boards {
		if b.Slug == slug {
			return id, true, nil
		}
	}
	return 0, false, nil
}

func (t *memTx) UserByName(_ context.Context, name string) (int64, bool, error) {
	for id, u := range t.users {
		if strings.EqualFold(u.Name, name) {
			return id, true, nil
		}
	}
	return 0, false, nil
}

func (t *memTx) PostExists(_ context.Context, n int64) (bool, error) {
	_, ok := t.posts[n]
	return ok, nil
}

func (t *memTx) AddCategory(_ context.Context, c Category) (int64, error) {
	id, err := t.id()
	t.categories[id] = c.Name
	return id, err
}

func (t *memTx) AddBoard(_ context.Context, b Board, category int64) (int64, error) {
	if _, ok := t.categories[category]; !ok {
		return 0, errors.New("no such category")
	}
	id, err := t.id()
	t.boards[id], t.boardIn[id] = b, category
	return id, err
}

func (t *memTx) AddUser(ctx context.Context, u User, avatar int64) (int64, error) {
	if _, ok, _ := t.UserByName(ctx, u.Name); ok {
		return 0, errors.New("name taken")
	}
	id, err := t.id()
	t.users[id], t.avatars[id] = u, avatar
	return id, err
}

func (t *memTx) AddThread(_ context.Context, th Thread, board int64) error {
	if _, ok := t.boards[board]; !ok {
		return errors.New("no such board")
	}
	t.threads[th.Number], t.threadIn[th.Number] = th, board
	return t.wrote()
}

func (t *memTx) AddPost(_ context.Context, p Post, author, file int64) error {
	if _, ok := t.posts[p.Number]; ok {
		return errors.New("post number taken")
	}
	if _, ok := t.threads[p.Thread]; !ok {
		return errors.New("no such thread")
	}
	if _, ok := t.users[author]; ok == p.Anonymous {
		return errors.New("author does not match")
	}
	t.posts[p.Number] = memPost{p, author, file}
	return t.wrote()
}

func (t *memTx) load(f File) (memFile, error) {
	if f.Open == nil {
		return memFile{name: f.Name, missing: true}, nil
	}
	if f.Name == t.m.badFile {
		return memFile{}, fmt.Errorf("decode: %w", ErrBadFile)
	}
	r, err := f.Open()
	if err != nil {
		return memFile{}, err
	}
	defer r.Close()
	b, err := io.ReadAll(r)
	return memFile{name: f.Name, data: string(b)}, err
}

func (t *memTx) AddFile(_ context.Context, f File) (int64, error) {
	m, err := t.load(f)
	if err != nil {
		return 0, err
	}
	id, err := t.id()
	t.files[id] = m
	return id, err
}

func (t *memTx) FillFile(_ context.Context, id int64, f File) error {
	m, err := t.load(f)
	if err != nil {
		return err
	}
	if _, ok := t.files[id]; ok {
		t.files[id] = m
	}
	return t.wrote()
}

func (t *memTx) ReservePosts(_ context.Context, next int64) error {
	t.reserved = max(t.reserved, next)
	return t.wrote()
}
