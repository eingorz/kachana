package emotes

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"testing"
)

type part struct {
	name string
	data string
	mode fs.FileMode
}

func pack(t *testing.T, parts ...part) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for _, p := range parts {
		h := &zip.FileHeader{Name: p.name, Method: zip.Deflate}
		if p.mode != 0 {
			h.SetMode(p.mode)
		}
		w, err := z.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, p.data)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func list(emotes string) string {
	return `{"format": "kachana-emotes", "version": 1, "emotes": [` + emotes + `]}`
}

const one = `{"name": "kvak", "file": "images/kvak.png"}`

func read(b []byte) ([]Emote, error) { return Read(bytes.NewReader(b), int64(len(b))) }

func TestReadGoodPackages(t *testing.T) {
	for name, parts := range map[string][]part{
		"plain":   {{name: "emotes.json", data: list(one)}, {name: "images/kvak.png", data: "obrázek"}},
		"wrapped": {{name: "moje/"}, {name: "moje/images/kvak.png", data: "obrázek"}, {name: "moje/emotes.json", data: "\xef\xbb\xbf" + list(one)}},
		"from a mac": {{name: "moje/emotes.json", data: list(one)}, {name: "moje/images/kvak.png", data: "obrázek"}, {name: "moje/.DS_Store", data: "x"},
			{name: "__MACOSX/moje/._emotes.json", data: "x"}, {name: "__MACOSX/emotes.json", data: "x"}, {name: "moje/images/Thumbs.db", data: "x"}},
	} {
		got, err := read(pack(t, parts...))
		if err != nil || len(got) != 1 || got[0].Problem != nil || got[0].Name != "kvak" || string(got[0].Image) != "obrázek" {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	got, err := read(pack(t, part{name: "emotes.json", data: list(one + `, {"name": ":dva:", "file": "b.gif", "position": 7, "retired": true}`)},
		part{name: "images/kvak.png"}, part{name: "b.gif", data: "gif"}))
	if err != nil || got[0].Position != 0 || got[1].Name != "dva" || got[1].Position != 7 || !got[1].Retired || string(got[1].Image) != "gif" {
		t.Errorf("%+v %v", got, err)
	}
}

func TestWriteThenRead(t *testing.T) {
	in := []Emote{{Name: "a1", Position: 3}, {Name: "b2", Position: 1, Retired: true}}
	var b bytes.Buffer
	if err := Write(&b, in, func(i int) (io.ReadCloser, string, error) {
		return io.NopCloser(strings.NewReader(in[i].Name + " data")), []string{"image/gif", "image/webp"}[i], nil
	}); err != nil {
		t.Fatal(err)
	}
	z, _ := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if z.File[0].Name != "images/a1.gif" || z.File[1].Name != "images/b2.webp" || z.File[2].Name != "emotes.json" {
		t.Error("names of files")
	}
	got, err := read(b.Bytes())
	if err != nil || len(got) != 2 {
		t.Fatal(got, err)
	}
	for i, e := range got {
		if e.Name != in[i].Name || e.Position != in[i].Position || e.Retired != in[i].Retired || string(e.Image) != in[i].Name+" data" || e.Problem != nil {
			t.Errorf("%+v", e)
		}
	}
}

func TestRefusedPackages(t *testing.T) {
	image := part{name: "images/kvak.png", data: "x"}
	good := part{name: "emotes.json", data: list(one)}
	many := make([]string, MaxEmotes+1)
	for i := range many {
		many[i] = fmt.Sprintf(`{"name": "e%d", "file": "images/kvak.png"}`, i)
	}
	crowd := []part{good, image}
	for i := range maxEntries {
		crowd = append(crowd, part{name: fmt.Sprintf("x/%d", i)})
	}
	big := strings.Repeat("\x00", MaxImage+1)
	// Each is under its own limit, together they are over.
	var heavy []part
	var lines []string
	for i := range MaxUnpacked/MaxImage + 2 {
		heavy = append(heavy, part{name: fmt.Sprintf("%d.png", i), data: big[:MaxImage]})
		lines = append(lines, fmt.Sprintf(`{"name": "e%d", "file": "%d.png"}`, i, i))
	}
	heavy = append(heavy, part{name: "emotes.json", data: list(strings.Join(lines, ","))})
	for name, c := range map[string]struct {
		data []byte
		key  string
	}{
		"not a zip":        {[]byte("ahoj"), "error.pack_zip"},
		"empty":            {nil, "error.pack_zip"},
		"cut":              {pack(t, good, image)[:150], "error.pack_zip"},
		"no index":         {pack(t, image), "error.pack_index"},
		"too deep":         {pack(t, part{name: "a/b/emotes.json", data: list(one)}), "error.pack_index"},
		"two indexes":      {pack(t, good, part{name: "a/emotes.json", data: list(one)}), "error.pack_index"},
		"bad JSON":         {pack(t, part{name: "emotes.json", data: "{\n\n\"emotes\": [,]}"}, image), "error.pack_json"},
		"wrong type":       {pack(t, part{name: "emotes.json", data: list(`{"name": 5}`)}, image), "error.pack_json"},
		"more after it":    {pack(t, part{name: "emotes.json", data: list(one) + "{}"}, image), "error.pack_json"},
		"other format":     {pack(t, part{name: "emotes.json", data: `{"emotes": []}`}), "error.pack_version"},
		"newer version":    {pack(t, part{name: "emotes.json", data: strings.Replace(list(one), "1", "2", 1)}, image), "error.pack_version"},
		"nothing":          {pack(t, part{name: "emotes.json", data: list("")}), "error.pack_empty"},
		"too many":         {pack(t, part{name: "emotes.json", data: list(strings.Join(many, ","))}, image), "error.pack_big"},
		"many files":       {pack(t, crowd...), "error.pack_big"},
		"bomb":             {pack(t, good, part{name: "images/kvak.png", data: big}), "error.pack_big"},
		"bomb in pieces":   {pack(t, heavy...), "error.pack_big"},
		"huge JSON":        {pack(t, part{name: "emotes.json", data: list(one) + strings.Repeat(" ", maxJSON)}, image), "error.pack_big"},
		"way out":          {pack(t, good, image, part{name: "../venku.png"}), "error.pack_path"},
		"way out inside":   {pack(t, good, image, part{name: "images/../../x"}), "error.pack_path"},
		"absolute":         {pack(t, good, image, part{name: "/etc/x"}), "error.pack_path"},
		"drive":            {pack(t, good, image, part{name: "C:/x"}), "error.pack_path"},
		"backslash":        {pack(t, good, image, part{name: `images\x`}), "error.pack_path"},
		"way out in JSON":  {pack(t, part{name: "emotes.json", data: list(`{"name": "ab", "file": "../../etc/passwd"}`)}, image), "error.pack_path"},
		"absolute in JSON": {pack(t, part{name: "emotes.json", data: list(`{"name": "ab", "file": "/etc/passwd"}`)}, image), "error.pack_path"},
		"symlink":          {pack(t, good, part{name: "images/kvak.png", data: "/etc/passwd", mode: fs.ModeSymlink | 0o777}), "error.pack_special"},
		"twice":            {pack(t, good, image, image), "error.pack_double"},
		"differs in case":  {pack(t, good, image, part{name: "images/KVAK.png"}), "error.pack_double"},
		"too large":        {make([]byte, MaxZip+1), "error.pack_big"},
		"header lies":       {lie(t, pack(t, good, part{name: "images/kvak.png", data: big})), "error.pack_zip"},
		"damaged contents": {damage(pack(t, good, part{name: "images/kvak.png", data: strings.Repeat("abcdefgh", 500)})), "error.pack_zip"},
	} {
		got, err := read(c.data)
		var bad *Error
		if !errors.As(err, &bad) || bad.Key != c.key || got != nil {
			t.Errorf("%s: %v, want %s", name, err, c.key)
		}
	}
}

// lie makes the headers say that every file has 10 bytes.
func lie(t *testing.T, b []byte) []byte {
	b = bytes.Clone(b)
	n := 0
	for i := 0; i+46 < len(b); i++ {
		if string(b[i:i+4]) == "PK\x01\x02" {
			if string(b[i+46:i+46+6]) == "images" {
				binary.LittleEndian.PutUint32(b[i+24:], 10)
				n++
			}
		}
	}
	if n != 1 {
		t.Fatal("no header found")
	}
	return b
}

func damage(b []byte) []byte {
	b = bytes.Clone(b)
	i := bytes.LastIndex(b, []byte("PK\x07\x08"))
	b[i-4] ^= 0xff
	return b
}

func TestProblemsOfSingleEmotes(t *testing.T) {
	got, err := read(pack(t, part{name: "images/kvak.png", data: "x"}, part{name: "emotes.json", data: list(one + `,
		{"name": "Velká", "file": "images/kvak.png"}, {"name": "kvak", "file": "images/kvak.png"}, {"name": "neni", "file": "images/neni.png"},
		{"name": "123", "file": "images/kvak.png"}, {"name": "zaporna", "file": "images/kvak.png", "position": -1}`)}))
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"", "error.reaction_name", "pack.twice", "pack.no_image", "error.reaction_name", "error.number"} {
		key := ""
		if got[i].Problem != nil {
			key = got[i].Problem.Error()
		}
		if key != want {
			t.Errorf("%d: %q, want %q", i, key, want)
		}
	}
}
