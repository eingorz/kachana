// Package emotes reads and writes packages of reactions: a zip with emotes.json
// and the images next to it. A package is an untrusted file. What is refused
// here never gets to the images or the database.
package emotes

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path"
	"regexp"
	"strings"
)

const (
	MaxZip      = 32 << 20
	MaxUnpacked = 48 << 20 // really unpacked, whatever the headers say
	MaxEmotes   = 300
	MaxImage    = 2 << 20
	maxJSON     = 1 << 20
	maxEntries  = 2000
	maxPosition = 1000

	index   = "emotes.json"
	format  = "kachana-emotes"
	version = 1
)

// Error is why a package or one emote is refused. Key names a text in
// internal/i18n.
type Error struct {
	Key  string
	Args []any
}

func (e *Error) Error() string { return e.Key }

func refuse(key string, args ...any) error { return &Error{key, args} }

// Emote is one line of emotes.json with its image.
type Emote struct {
	Name     string
	Position int
	Retired  bool
	Image    []byte
	Problem  error // an *Error, nil when this one is fine so far
}

type file struct {
	Format  string  `json:"format"`
	Version int     `json:"version"`
	Emotes  []entry `json:"emotes"`
}

type entry struct {
	Name     string `json:"name"`
	File     string `json:"file"`
	Position *int   `json:"position"`
	Retired  bool   `json:"retired"`
}

var (
	validName = regexp.MustCompile(`^[a-z0-9_]{2,24}$`)
	hasLetter = regexp.MustCompile(`[a-z]`)
	drive     = regexp.MustCompile(`^[A-Za-z]:`)
)

// ValidName reports whether a reaction can have this name.
func ValidName(s string) bool { return validName.MatchString(s) && hasLetter.MatchString(s) }

var extensions = map[string]string{"image/png": ".png", "image/gif": ".gif", "image/webp": ".webp", "image/jpeg": ".jpg"}

// Write makes a package. open is called for each emote in turn.
func Write(w io.Writer, list []Emote, open func(i int) (r io.ReadCloser, mime string, err error)) error {
	z := zip.NewWriter(w)
	out := file{Format: format, Version: version, Emotes: []entry{}}
	for i, e := range list {
		r, mime, err := open(i)
		if err != nil {
			return err
		}
		name := "images/" + e.Name + extensions[mime]
		f, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store}) // images do not get smaller
		if err == nil {
			_, err = io.Copy(f, r)
		}
		if err := errors.Join(err, r.Close()); err != nil {
			return err
		}
		position := e.Position
		out.Emotes = append(out.Emotes, entry{Name: e.Name, File: name, Position: &position, Retired: e.Retired})
	}
	f, err := z.Create(index)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err := enc.Encode(out); err != nil {
		return err
	}
	return z.Close()
}

// safe reports whether a path stays inside the package.
func safe(name string) bool {
	return name != "" && !strings.ContainsAny(name, "\\\x00") && !strings.HasPrefix(name, "/") && !drive.MatchString(name) &&
		fs.ValidPath(strings.TrimSuffix(name, "/"))
}

// junk is what systems add to a zip on their own.
func junk(name string) bool {
	for _, part := range strings.Split(name, "/") {
		switch strings.ToLower(part) {
		case "__macosx", ".ds_store", "thumbs.db", "desktop.ini":
			return true
		}
		if strings.HasPrefix(part, "._") {
			return true
		}
	}
	return false
}

// countEntries looks for headers of files before the zip reader, which would
// take memory for every one of them.
func countEntries(r io.Reader) (int, error) {
	sign := []byte("PK\x01\x02")
	buf, keep, n := make([]byte, 64<<10), 0, 0
	for {
		got, err := io.ReadFull(r, buf[keep:])
		n += bytes.Count(buf[:keep+got], sign)
		if err == io.EOF || err == io.ErrUnexpectedEOF {
			return n, nil
		}
		if err != nil {
			return n, err
		}
		keep = copy(buf, buf[len(buf)-len(sign)+1:])
	}
}

type reader struct {
	files map[string]*zip.File
	left  int64 // bytes that may still be unpacked
}

// read unpacks a file with at most limit bytes. Nothing relies on the size in
// the header.
func (r *reader) read(f *zip.File, limit int64) ([]byte, error) {
	in, err := f.Open()
	if err != nil {
		return nil, refuse("error.pack_zip")
	}
	defer in.Close()
	limit = min(limit, r.left)
	b, err := io.ReadAll(io.LimitReader(in, limit+1))
	if int64(len(b)) > limit {
		return nil, refuse("error.pack_big", MaxZip>>20, MaxUnpacked>>20, MaxEmotes)
	}
	if err != nil {
		return nil, refuse("error.pack_zip")
	}
	r.left -= int64(len(b))
	return b, nil
}

// Read checks a package and returns its emotes. An error refuses it whole;
// what is wrong with a single emote is in its Problem.
func Read(src io.ReaderAt, size int64) ([]Emote, error) {
	if size > MaxZip {
		return nil, refuse("error.pack_big", MaxZip>>20, MaxUnpacked>>20, MaxEmotes)
	}
	n, err := countEntries(io.NewSectionReader(src, 0, size))
	if err != nil {
		return nil, err
	}
	if n > maxEntries {
		return nil, refuse("error.pack_big", MaxZip>>20, MaxUnpacked>>20, MaxEmotes)
	}
	z, err := zip.NewReader(src, size)
	if err != nil && !errors.Is(err, zip.ErrInsecurePath) {
		return nil, refuse("error.pack_zip")
	}
	r := &reader{files: map[string]*zip.File{}, left: MaxUnpacked}
	seen := map[string]bool{}
	root, found := "", 0
	for _, f := range z.File {
		if !safe(f.Name) {
			return nil, refuse("error.pack_path", short(f.Name))
		}
		if m := f.Mode(); !m.IsRegular() && !m.IsDir() {
			return nil, refuse("error.pack_special", short(f.Name))
		}
		if junk(f.Name) || f.Mode().IsDir() {
			continue
		}
		// Some systems do not tell apart names that differ only in case.
		if key := strings.ToLower(f.Name); seen[key] {
			return nil, refuse("error.pack_double", short(f.Name))
		} else {
			seen[key] = true
		}
		r.files[f.Name] = f
		if dir, name := path.Split(f.Name); name == index && strings.Count(dir, "/") <= 1 {
			root, found = dir, found+1
		}
	}
	if found != 1 {
		return nil, refuse("error.pack_index")
	}
	text, err := r.read(r.files[root+index], maxJSON)
	if err != nil {
		return nil, err
	}
	list, err := parse(text)
	if err != nil {
		return nil, err
	}

	out := make([]Emote, len(list))
	names := map[string]bool{}
	for i, e := range list {
		o := Emote{Name: strings.Trim(e.Name, ":"), Position: min(i, maxPosition), Retired: e.Retired}
		if e.Position != nil {
			o.Position = *e.Position
		}
		f := r.files[root+e.File]
		switch {
		case !safe(e.File):
			return nil, refuse("error.pack_path", short(e.File))
		case !ValidName(o.Name):
			o.Problem = refuse("error.reaction_name")
			o.Name = short(o.Name)
		case names[o.Name]:
			o.Problem = refuse("pack.twice")
		case o.Position < 0 || o.Position > maxPosition:
			o.Problem = refuse("error.number", 0, maxPosition)
		case f == nil:
			o.Problem = refuse("pack.no_image", short(e.File))
		default:
			if o.Image, err = r.read(f, MaxImage); err != nil {
				return nil, err
			}
		}
		names[o.Name] = true
		out[i] = o
	}
	return out, nil
}

func parse(text []byte) ([]entry, error) {
	text = bytes.TrimPrefix(text, []byte("\xef\xbb\xbf")) // some editors add it
	var in file
	if err := json.Unmarshal(text, &in); err != nil {
		at := int64(len(text))
		var syntax *json.SyntaxError
		var kind *json.UnmarshalTypeError
		if errors.As(err, &syntax) {
			at = syntax.Offset
		} else if errors.As(err, &kind) {
			at = kind.Offset
		}
		return nil, refuse("error.pack_json", 1+bytes.Count(text[:min(max(at, 0), int64(len(text)))], []byte("\n")))
	}
	if in.Format != format || in.Version != version {
		return nil, refuse("error.pack_version", format, version)
	}
	if len(in.Emotes) == 0 {
		return nil, refuse("error.pack_empty")
	}
	if len(in.Emotes) > MaxEmotes {
		return nil, refuse("error.pack_big", MaxZip>>20, MaxUnpacked>>20, MaxEmotes)
	}
	return in.Emotes, nil
}

// short keeps a name from the package readable in a message.
func short(s string) string {
	r := []rune(strings.ToValidUTF8(s, "?"))
	if len(r) > 60 {
		r = append(r[:60], '…')
	}
	return string(r)
}
