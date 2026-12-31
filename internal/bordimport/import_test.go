package bordimport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The dumps in testdata were made by the real tools from invented data.
var dumps = []string{"mysqldump.sql", "phpmyadmin.sql", "mysqldump-compact.sql"}

const png = "\x89PNG\r\n\x1a\n invented"

func load(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func run(t *testing.T, dump string, m *memory, opt Options) *Summary {
	t.Helper()
	s, err := Run(context.Background(), strings.NewReader(dump), m, opt)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func post(t *testing.T, d *Data, n int64) Post {
	t.Helper()
	for _, p := range d.Posts {
		if p.Number == n {
			return p
		}
	}
	t.Fatalf("post %d is missing", n)
	return Post{}
}

func equal(t *testing.T, what string, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\n got %#v\nwant %#v", what, got, want)
	}
}

func TestReadBothFormats(t *testing.T) {
	var first *Data
	for _, name := range dumps {
		t.Run(name, func(t *testing.T) {
			d, err := Read(strings.NewReader(load(t, name)), Options{})
			if err != nil {
				t.Fatal(err)
			}
			if first == nil {
				first = d
			}
			same := *d
			same.noEnd = first.noEnd
			equal(t, "same as the first dump", &same, first)

			equal(t, "categories", d.Categories, []Category{{1, "Obecné", 0}, {2, `Věci & "věci"`, 1}})
			equal(t, "boards", d.Boards, []Board{{1, "b", "b", "Náhodné", 1}, {2, "Tě", "te", `Technika \ elektro`, 2}})
			equal(t, "next number", d.NextPost, int64(12))
			equal(t, "orphans", d.orphans, []int64{6})
			equal(t, "nested", d.nested, []int64{5})

			u := d.Users
			if len(u) != 4 {
				t.Fatalf("%d users", len(u))
			}
			if u[0].Name != "Kačer" || u[0].Role != RoleAdmin || !u[0].PostAnon || u[0].Banned || u[0].Avatar != "111111111111.png" {
				t.Errorf("first user: %+v", u[0])
			}
			if u[1].Name != "O'Brien" || u[1].Role != RoleUser || !u[1].Banned || u[1].Bio != "Řekl: \"kvák\"\na odešel; navždy" {
				t.Errorf("second user: %+v", u[1])
			}

			p := post(t, d, 1)
			if p.Body != "Příliš žluťoučký kůň úpěl ďábelské ódy" || p.File != "0a1b2c3d4e5f.png" || p.Thread != 1 {
				t.Errorf("post 1: %+v", p)
			}
			// postasanon never hid anyone in BORD, so the post stays signed.
			if p.Anonymous || p.user != 1 {
				t.Error("post 1 lost its author")
			}
			if want := time.Date(2026, 1, 10, 19, 15, 0, 0, time.UTC); !p.CreatedAt.Equal(want) {
				t.Errorf("winter time: %v", p.CreatedAt.UTC())
			}
			p = post(t, d, 2)
			equal(t, "quotes and greentext", p.Body, ">>1\n>zelený text\n'jednoduché' \"dvojité\" „české“ \\zpětné\\ `b`; -- nic /* nic */ # nic")
			if !p.Anonymous || p.user != 0 {
				t.Error("post 2 should be anonymous")
			}
			equal(t, "refs", post(t, d, 3).Refs, []int64{1, 999})
			equal(t, "nested reply", post(t, d, 5).Thread, int64(1))
			p = post(t, d, 7)
			equal(t, "escapes", p.Body, "🦆 日本 doslova \\n a \\' a 100\\%\ttab")
			if want := time.Date(2026, 7, 1, 10, 0, 0, 0, time.UTC); !p.CreatedAt.Equal(want) {
				t.Errorf("summer time: %v", p.CreatedAt.UTC())
			}
			if len(d.Threads) != 2 || d.Threads[0].BumpedAt.Sub(d.Threads[0].CreatedAt) != 45*time.Minute {
				t.Errorf("threads: %+v", d.Threads)
			}
		})
	}
}

func TestImport(t *testing.T) {
	for _, name := range dumps {
		m := newMemory()
		s := run(t, load(t, name), m, Options{})
		if len(m.categories) != 2 || len(m.boards) != 2 || len(m.users) != 4 || len(m.threads) != 2 || len(m.posts) != 6 || m.reserved != 12 {
			t.Errorf("%s: %+v", name, m.state)
		}
		if got := m.users[m.posts[3].author].Name; got != "O'Brien" {
			t.Errorf("post 3 is signed by %q", got)
		}
		if m.posts[2].author != 0 {
			t.Error("an anonymous post has an author")
		}
		if got := m.boards[m.threadIn[7]].Slug; got != "te" {
			t.Errorf("thread 7 is on %q", got)
		}
		equal(t, "posts", s.Posts, Count{7, 6, 0})
		equal(t, "files", s.Files, Count{4, 4, 0})
		equal(t, "missing", s.Missing, []string{"111111111111.png", "0a1b2c3d4e5f.png", "aabbccddeeff.webm"})
		equal(t, "refused", s.Refused, []string{"../../etc/passwd"})
	}
}

func TestRepeatedImport(t *testing.T) {
	m := newMemory()
	run(t, load(t, dumps[0]), m, Options{})
	delete(m.posts, 3) // removed here since
	before := m.state.clone()

	s := run(t, load(t, dumps[1]), m, Options{})
	equal(t, "state", m.state, before)
	if s.Posts.New+s.Users.New+s.Boards.New+s.Categories.New+s.Threads.New != 0 || s.Posts.Here != 6 {
		t.Errorf("summary: %+v", s)
	}

	// A later dump of the same BORD adds only what is new.
	later := strings.Replace(load(t, dumps[1]), "(8, 2, 3, '>>7'", "(11, 2, 3, 'novější', NULL, '2026-08-01 12:00:00', 7, NULL),\n(8, 2, 3, '>>7'", 1)
	s = run(t, later, m, Options{})
	if s.Posts.New != 1 || m.posts[11].Body != "novější" || len(m.posts) != 6 {
		t.Errorf("later dump: %+v", s.Posts)
	}

	// A new reply to a thread that was deleted here is left out.
	delete(m.posts, 7)
	delete(m.threads, 7)
	s = run(t, strings.Replace(later, "(11, 2, 3, 'novější'", "(10, 2, 3, 'ještě', NULL, '2026-08-02 12:00:00', 7, NULL),\n(11, 2, 3, 'novější'", 1), m, Options{})
	equal(t, "gone", s.Gone, []int64{10})
}

func TestOtherBordIsNotARepeat(t *testing.T) {
	m := newMemory()
	run(t, load(t, dumps[0]), m, Options{})
	before := m.state.clone()
	other := strings.NewReplacer("2026-01-10", "2025-01-10", "'Kačer'", "'Jiný'", "O\\'Brien", "Další", "žlutý kůň", "Třetí", "'kvak@", "'kvik@").Replace(load(t, dumps[0]))
	s, err := Run(context.Background(), strings.NewReader(other), m, Options{})
	if err == nil || s == nil || !slices.Contains(s.PostCollisions, 1) {
		t.Fatalf("err = %v, summary = %+v", err, s)
	}
	equal(t, "state", m.state, before)
}

func TestNameCollisions(t *testing.T) {
	dump := load(t, dumps[0])
	ctx := context.Background()
	fresh := func() *memory {
		m := newMemory()
		m.users[7] = User{Name: "KAČER"}
		return m
	}
	m := fresh()
	before := m.state.clone()
	s, err := Run(ctx, strings.NewReader(dump), m, Options{})
	if err == nil || !strings.Contains(Message(err, "cs"), "Kačer") {
		t.Fatalf("err = %v", err)
	}
	equal(t, "collisions", s.NameCollisions, []string{"Kačer"})
	equal(t, "state", m.state, before)

	s, err = Run(ctx, strings.NewReader(dump), m, Options{DryRun: true})
	if err != nil || !s.Blocked() {
		t.Fatalf("dry run: %v", err)
	}

	run(t, dump, m, Options{Rename: map[string]string{"Kačer": "Kačer2"}})
	if got := m.users[m.posts[1].author].Name; got != "Kačer2" {
		t.Errorf("renamed author: %q", got)
	}
	run(t, dump, m, Options{}) // the decision is remembered

	m = fresh()
	run(t, dump, m, Options{Link: map[string]string{"#1": "kačer"}})
	if m.posts[1].author != 7 || len(m.users) != 4 {
		t.Errorf("linked author: %d", m.posts[1].author)
	}
	run(t, dump, m, Options{})

	for _, o := range []Options{
		{Rename: map[string]string{"nikdo": "x"}},
		{Rename: map[string]string{"Kačer": " "}},
		{Rename: map[string]string{"Kačer": "o'brien"}},
		{Link: map[string]string{"Kačer": "nikdo"}},
		{Link: map[string]string{"Kačer": "KAČER"}, Rename: map[string]string{"Kačer": "x"}},
	} {
		m := fresh()
		if _, err := Run(ctx, strings.NewReader(dump), m, o); err == nil || m.updates != 0 {
			t.Errorf("%+v: err = %v", o, err)
		}
	}
}

func TestExistingPostsBlock(t *testing.T) {
	m := newMemory()
	m.posts[5] = memPost{}
	s, err := Run(context.Background(), strings.NewReader(load(t, dumps[0])), m, Options{})
	if err == nil || m.updates != 0 {
		t.Fatal("import went over a foreign post")
	}
	equal(t, "collisions", s.PostCollisions, []int64{5})
}

func TestExistingBoardIsReused(t *testing.T) {
	m := newMemory()
	m.categories[1], m.boards[2] = "Obecné", Board{Slug: "b"}
	s := run(t, load(t, dumps[0]), m, Options{})
	if m.threadIn[1] != 2 || len(m.boards) != 2 || len(m.categories) != 2 {
		t.Errorf("boards: %+v", m.boards)
	}
	equal(t, "merged", s.MergedBoards, []string{"/b/"})
}

func TestDryRunWritesNothing(t *testing.T) {
	m := newMemory()
	before := m.state.clone()
	s := run(t, load(t, dumps[1]), m, Options{DryRun: true})
	equal(t, "state", m.state, before)
	if m.updates != 0 {
		t.Error("dry run opened a write transaction")
	}
	cs, en := s.Text("cs"), s.Text("en")
	for _, want := range []string{"nanečisto", "7 / 6 / 0", "1 (6)", "../../etc/passwd", "0a1b2c3d4e5f.png", "/Tě/ → /te/"} {
		if !strings.Contains(cs, want) {
			t.Errorf("no %q in\n%s", want, cs)
		}
	}
	if !strings.Contains(en, "Dry run") {
		t.Error(en)
	}
	s2, err := Run(context.Background(), strings.NewReader(load(t, dumps[1])), nil, Options{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "without a target", s2, s)
}

// Every prefix of a dump has to fail without touching the target. The compact
// one has no end mark, the summary warns about that instead.
func TestCutDump(t *testing.T) {
	for i, name := range dumps {
		s := run(t, load(t, name), newMemory(), Options{})
		equal(t, name+" without an end mark", s.NoEndMark, i == 2)
	}
	for _, name := range dumps[:2] {
		dump := load(t, name)
		// What follows the last statement that matters may be cut unnoticed
		// only if it is whitespace or a comment after COMMIT.
		end := strings.LastIndex(dump, "COMMIT;") + len("COMMIT;")
		if !strings.Contains(dump, "phpMyAdmin") {
			end = strings.LastIndex(dump, "-- Dump completed")
		}
		m := newMemory()
		step := max(1, end/400)
		for i := 0; i < end; i += step {
			_, err := Run(context.Background(), strings.NewReader(dump[:i]), m, Options{})
			var e *Error
			if !errors.As(err, &e) {
				t.Fatalf("%s cut at %d: err = %v", name, i, err)
			}
		}
		if m.updates != 0 {
			t.Errorf("%s: a cut dump was written", name)
		}
	}
}

func TestDamagedDump(t *testing.T) {
	good := load(t, dumps[1])
	for name, c := range map[string]struct{ dump, want string }{
		"empty":          {"", "chybí tabulka"},
		"html":           {"<html>Fatal error</html>", "není příkaz"},
		"gzip":           {"\x1f\x8b\x08\x00", "zabalený"},
		"utf-16":         {"\xff\xfe-\x00", "UTF-8"},
		"latin2":         {strings.Replace(good, "SET NAMES utf8mb4", "SET NAMES latin2", 1), "UTF-8"},
		"bad utf-8":      {strings.Replace(good, "Příliš", "P\xf8\xedli\xb9", 1), "sloupec content"},
		"missing value":  {strings.Replace(good, "(1, 1, 1, 'Př", "(1, 1, 'Př", 1), "počet hodnot"},
		"extra value":    {strings.Replace(good, "(1, 1, 1, 'Př", "(1, 1, 1, 1, 'Př", 1), "tabulce posts"},
		"bad number":     {strings.Replace(good, "(1, 1, 1, 'Př", "(1, 1, 'x', 'Př", 1), "sloupec userid"},
		"bad time":       {strings.Replace(good, "2026-01-10 20:15:00", "2026-13-10 20:15:00", 1), "sloupec timestamp"},
		"twice":          {good + good, "dvakrát"},
		"no users":       {strings.ReplaceAll(good, "`users`", "`usrs`"), "chybí tabulka users"},
		"no column":      {strings.ReplaceAll(good, "`parentid`", "`parent`"), "chybí sloupec parentid"},
		"backslash mode": {strings.Replace(good, "NO_AUTO_VALUE_ON_ZERO", "NO_BACKSLASH_ESCAPES", 1), "NO_BACKSLASH_ESCAPES"},
		"update":         {strings.Replace(good, "COMMIT;", "UPDATE `users` SET `role` = 2;COMMIT;", 1), "UPDATE"},
		"two databases":  {strings.Replace(good, "COMMIT;", "USE `jina`; INSERT INTO `users` (`id`) VALUES (1);COMMIT;", 1), "víc databází"},
	} {
		m := newMemory()
		_, err := Run(context.Background(), strings.NewReader(c.dump), m, Options{})
		if err == nil || !strings.Contains(Message(err, "cs"), c.want) {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if m.updates != 0 {
			t.Errorf("%s: something was written", name)
		}
	}
}

func TestDataWithoutStructure(t *testing.T) {
	_, err := Read(strings.NewReader("INSERT INTO `users` VALUES (1,'a','b');"), Options{})
	if err == nil || !strings.Contains(err.Error(), "structure") {
		t.Fatalf("err = %v", err)
	}
}

const mini = `
CREATE TABLE boardcategories (id int, categoryname text); CREATE TABLE boards (id int, shortname text, longname text, categoryid int);
CREATE TABLE users (id int, username text, passwordhash text, role int);
CREATE TABLE posts (id int, boardid int, userid int, content text, timestamp datetime, parentid int);
INSERT INTO boards VALUES (1,'b','B',9);
`

func TestOddSyntax(t *testing.T) {
	d, err := Read(strings.NewReader("\xef\xbb\xbf"+mini+`
# hash comment ' ; "
/* block ' ; */
DELIMITER $$
CREATE TRIGGER x BEFORE INSERT ON posts FOR EACH ROW BEGIN SET @a = 'x;'; INSERT INTO users VALUES (99); END$$
DELIMITER ;
insert ignore into BORD_x.pma values (now(), 'x');
INSERT INTO `+"`posts`"+` (parentid, content, `+"`timestamp`"+`, id, userid, boardid) VALUES
  (NULL, 'it''s ''''ok''''', '2026-01-01 00:00:00', 1, 77, 1) , (1,_utf8mb4'\Z\q\0\%', '2026-01-01 00:00:01', 0x32, NULL, 1);
INSERT INTO posts VALUES (3,1,NULL,"dvojité ""uvozovky"" 'a'",'2026-01-01 00:00:02',3);
INSERT INTO users (username, id, role, passwordhash) VALUES ('mod', 5, 3, concat('a', (1)));
`), Options{Lang: "en"})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, "body 1", post(t, d, 1).Body, "it's ''ok''")
	equal(t, "body 2", post(t, d, 2).Body, "\x1aq\\%")
	equal(t, "own parent", d.orphans, []int64{3})
	equal(t, "author deleted", d.unknown, []int64{1})
	equal(t, "odd role", d.oddRoles, []string{"mod"})
	equal(t, "role", d.Users[0].Role, RoleUser)
	equal(t, "stray board", d.Categories, []Category{{0, "Uncategorized", 0}})
	equal(t, "bump without the column", d.Threads[0].BumpedAt, post(t, d, 2).CreatedAt)
}

func TestAnsiQuotes(t *testing.T) {
	_, err := Read(strings.NewReader(`CREATE TABLE "boardcategories" ("id" int); CREATE TABLE "boards" ("id" int);
CREATE TABLE "BORD"."posts" ("id" int); USE "BORD";
CREATE TABLE "users" ("id" int, "passwordhash" text DEFAULT "x", "role" int, "username" text, PRIMARY KEY ("id"));
INSERT INTO "users" VALUES (1,"y",2,"Kačer");`), Options{})
	if err == nil || !strings.Contains(err.Error(), "more than one database") {
		t.Fatalf("databases: %v", err)
	}
	d, err := Read(strings.NewReader(`CREATE TABLE "boardcategories" ("id" int); CREATE TABLE "boards" ("id" int);
CREATE TABLE "posts" ("id" int);
CREATE TABLE "users" ("id" int, "passwordhash" text DEFAULT "x", "role" int, "username" text, PRIMARY KEY ("id"));
INSERT INTO "users" VALUES (1,"y",2,"Kačer");`), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Users) != 1 || d.Users[0].Name != "Kačer" || d.Users[0].Role != RoleAdmin {
		t.Errorf("users: %+v", d.Users)
	}
}

func TestSlugs(t *testing.T) {
	d := &Data{Boards: []Board{{OldID: 1, OldSlug: "B"}, {OldID: 2, OldSlug: "b"}, {OldID: 3, OldSlug: "b"}, {OldID: 4, OldSlug: "日"}, {OldID: 5, OldSlug: "řž"}}}
	d.fixBoards(nil, "cs")
	var got []string
	for _, b := range d.Boards {
		got = append(got, b.Slug)
	}
	equal(t, "slugs", got, []string{"b2", "b", "b3", "board", "rz"})
}

// A value longer than any buffer must survive, and be dropped when unwanted.
func TestLongValues(t *testing.T) {
	long := strings.Repeat("kvák ", 60000)
	d, err := Read(strings.NewReader(mini+"INSERT INTO posts VALUES (1,1,NULL,'"+long+"','2026-01-01 00:00:00',NULL);"+
		"INSERT INTO users VALUES (1,'a','"+long+"',1);"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if d.Posts[0].Body != long {
		t.Error("long post changed")
	}
}

func TestFailedWriteLeavesNothing(t *testing.T) {
	dump := load(t, dumps[0])
	n := 1
	for ; ; n++ {
		m := newMemory()
		m.failAt = n
		before := m.state.clone()
		_, err := Run(context.Background(), strings.NewReader(dump), m, Options{})
		if err == nil {
			break
		}
		if !errors.Is(err, errDisk) || !reflect.DeepEqual(m.state, before) {
			t.Fatalf("write %d: err = %v", n, err)
		}
	}
	if n < 20 {
		t.Errorf("only %d writes were tried", n)
	}
}

func TestUploads(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "uploads")
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(base, "secret.png"), png)
	write(filepath.Join(dir, "ok.png"), png)
	write(filepath.Join(dir, "page.png"), "<html>")
	write(filepath.Join(dir, ".hidden"), png)
	os.Mkdir(filepath.Join(dir, "sub"), 0o700)
	write(filepath.Join(dir, "sub", "in.png"), png)
	os.Symlink("../secret.png", filepath.Join(dir, "out.png"))
	os.Symlink("ok.png", filepath.Join(dir, "in.png"))
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe.png"), 0o600); err != nil {
		t.Fatal(err)
	}
	u, err := openUploads(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer u.close()
	if err := u.check("ok.png"); err != nil {
		t.Error(err)
	}
	if err := u.check("nic.png"); !errors.Is(err, os.ErrNotExist) {
		t.Error(err)
	}
	for _, name := range []string{"../secret.png", filepath.Join(base, "secret.png"), "sub/in.png", "sub", "out.png", "in.png", "pipe.png",
		"page.png", ".hidden", ".", "..", `..\secret.png`, "a\x00b", "c:x"} {
		if err := u.check(name); !errors.Is(err, errRefused) {
			t.Errorf("%q: %v", name, err)
		}
	}
	if _, err := openUploads(filepath.Join(base, "nic")); err == nil {
		t.Error("a missing folder passed")
	}
}

func TestFilesArriveLater(t *testing.T) {
	dump := load(t, dumps[0])
	m := newMemory()
	run(t, dump, m, Options{})

	dir := t.TempDir()
	for _, f := range []string{"0a1b2c3d4e5f.png", "111111111111.png"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(png), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s := run(t, dump, m, Options{Uploads: dir})
	if f := m.files[m.posts[1].file]; f.missing || f.data != png || s.Filled != 2 || len(m.files) != 4 {
		t.Errorf("filled: %+v, summary %+v", m.files, s)
	}
	if s = run(t, dump, m, Options{Uploads: dir}); s.Filled != 0 || s.Files.Here != 2 {
		t.Errorf("third run: %+v", s)
	}

	m = newMemory()
	m.badFile = "0a1b2c3d4e5f.png"
	s = run(t, dump, m, Options{Uploads: dir})
	if f := m.files[m.posts[1].file]; !f.missing || !slices.Contains(s.Refused, m.badFile) {
		t.Errorf("undecodable file: %+v", f)
	}
}

// Hashes and e-mails must not reach the target, the reports or any error.
func TestNoSecretsLeak(t *testing.T) {
	secrets := []string{"c0ffee", "tajny", "kvak@", "example.invalid"}
	for _, name := range dumps {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			leakCheck(t, load(t, name), secrets)
		})
	}
}

func leakCheck(t *testing.T, dump string, secrets []string) {
	var out strings.Builder
	show := func(v any) {
		fmt.Fprintf(&out, "%v %+v %#v\n", v, v, v)
		if b, err := json.Marshal(v); err == nil {
			out.Write(b)
		}
	}
	report := func(s *Summary, err error) {
		if s != nil {
			show(s)
			out.WriteString(s.Text("cs") + s.Text("en"))
		}
		for e := err; e != nil; e = errors.Unwrap(e) {
			show(e)
			out.WriteString(Message(e, "cs") + Message(e, "en"))
		}
	}
	ctx := context.Background()
	// One account is named by its e-mail. BORD showed that name in public
	// and it is kept, so only the reports are checked for that one.
	m := newMemory()
	m.users[7] = User{Name: "KVAK@example.invalid"}
	report(Run(ctx, strings.NewReader(dump), m, Options{DryRun: true}))
	report(Run(ctx, strings.NewReader(dump), m, Options{}))
	if out.Len() == 0 {
		t.Fatal("nothing was reported")
	}

	plain := strings.Replace(dump, "'kvak@example.invalid'", "'kvak'", 1)
	m = newMemory()
	report(Run(ctx, strings.NewReader(plain), m, Options{}))
	if m.updates != 1 {
		t.Fatal("not imported")
	}
	show(m.state)
	d, err := Read(strings.NewReader(plain), Options{})
	if err != nil {
		t.Fatal(err)
	}
	show(*d)

	// Damage the users table everywhere and look at the errors.
	from := max(0, strings.Index(dump, "c0ffee")-200)
	to := strings.LastIndex(dump, "example.invalid") + 100
	to = min(to, len(dump))
	told := map[string]bool{}
	for i := from; i < to; i += 3 {
		for _, bad := range []string{dump[:i], dump[:i] + "'" + dump[i:], dump[:i] + dump[i+1:], dump[:i] + ",\xff(" + dump[i:]} {
			d, err := Read(strings.NewReader(bad), Options{})
			if err != nil {
				if s := err.Error(); !told[s] {
					told[s] = true
					report(nil, err)
				}
				continue
			}
			// Damage that still parses must not shift a secret elsewhere.
			for _, u := range d.Users {
				if u.OldID != 4 {
					out.WriteString(u.Name + "|" + u.Bio + "|" + u.Avatar + "\n")
				}
			}
		}
	}
	for _, s := range secrets {
		if i := strings.Index(out.String(), s); i >= 0 {
			t.Errorf("%q leaked: …%s…", s, out.String()[max(0, i-80):min(out.Len(), i+80)])
		}
	}
}

func TestTexts(t *testing.T) {
	for key, s := range texts {
		if s[0] == "" || s[1] == "" || strings.Count(s[0], "%") != strings.Count(s[1], "%") {
			t.Errorf("%s: %q", key, s)
		}
	}
}

func FuzzRead(f *testing.F) {
	f.Add(mini)
	f.Add("INSERT INTO `users` VALUES ('\\")
	f.Fuzz(func(t *testing.T, s string) {
		d, err := Read(strings.NewReader(s), Options{})
		if (d == nil) == (err == nil) {
			t.Fatal("neither data nor error")
		}
	})
}
