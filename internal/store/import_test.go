package store

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/eingorz/kachana/internal/bordimport"
)

func TestImportTransaction(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var pic bytes.Buffer
	png.Encode(&pic, image.NewRGBA(image.Rect(0, 0, 9, 9)))
	file := func(b []byte) bordimport.File {
		return bordimport.File{Name: "x", Open: func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(b)), nil }}
	}
	before, _ := filepath.Glob(filepath.Join(dir, "uploads", "*", "*"))

	stop := errors.New("stop")
	err = st.Import().Update(ctx, func(tx bordimport.Tx) error {
		if _, err := tx.AddFile(ctx, file(pic.Bytes())); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.AddFile(ctx, file([]byte("nonsense"))); !errors.Is(err, bordimport.ErrBadFile) {
			t.Errorf("undecodable file: %v", err)
		}
		id, err := tx.AddFile(ctx, bordimport.File{})
		if err != nil {
			t.Fatal(err)
		}
		if err := tx.FillFile(ctx, id, file(pic.Bytes())); err != nil {
			t.Fatal(err)
		}
		clip, err := os.ReadFile("../video/testdata/h264_aac_keys.mp4")
		if err != nil {
			t.Fatal(err)
		}
		hevc, err := os.ReadFile("../video/testdata/hevc.mp4")
		if err != nil {
			t.Fatal(err)
		}
		vid, err := tx.AddFile(ctx, file(clip))
		if err != nil {
			t.Fatal(err)
		}
		var row File
		var ms int64
		if err := tx.(*importTx).tx.QueryRow("SELECT key, mime, thumb_mime, duration FROM files WHERE id = ?", vid).Scan(&row.Key, &row.Mime, &row.ThumbMime, &ms); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(st.path(row.Key, false)); err != nil || row.Mime != "video/mp4" || row.ThumbMime != "" || ms < 500 ||
			len(b) != len(clip) || !bytes.Contains(clip, []byte("+12.3456")) || bytes.Contains(b, []byte("+12.3456")) {
			t.Errorf("imported video: %+v, %d ms, %v", row, ms, err)
		}
		if _, err := tx.AddFile(ctx, file(hevc)); !errors.Is(err, bordimport.ErrBadFile) {
			t.Errorf("hevc: %v", err)
		}
		if err := tx.FillFile(ctx, 9999, file(pic.Bytes())); err != nil {
			t.Fatal(err)
		}
		now, _ := filepath.Glob(filepath.Join(dir, "uploads", "*", "*"))
		if len(now)-len(before) != 5 { // two images with previews, a video without
			t.Errorf("%d new files during the import", len(now)-len(before))
		}
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatal(err)
	}
	if after, _ := filepath.Glob(filepath.Join(dir, "uploads", "*", "*")); len(after) != len(before) {
		t.Errorf("files left after a failed import: %v", after)
	}

	// Threads over the limit of the board (100) go to the archive.
	err = st.Import().Update(ctx, func(tx bordimport.Tx) error {
		c, err := tx.AddCategory(ctx, bordimport.Category{Name: "c"})
		if err != nil {
			return err
		}
		b, err := tx.AddBoard(ctx, bordimport.Board{Slug: "b", Name: "b"}, c)
		if err != nil {
			return err
		}
		for i := range int64(103) {
			at := time.Unix(1000+i, 0)
			if err := tx.AddThread(ctx, bordimport.Thread{Number: i + 1, CreatedAt: at, BumpedAt: at}, b); err != nil {
				return err
			}
			if err := tx.AddPost(ctx, bordimport.Post{Number: i + 1, Thread: i + 1, Anonymous: true, Body: fmt.Sprint(i), CreatedAt: at}, 0, 0); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	b, err := st.Board(ctx, "b")
	if err != nil || b.Threads != 100 {
		t.Errorf("%d live threads, %v", b.Threads, err)
	}
	if t1, err := st.Thread(ctx, 1); err != nil || !t1.Archived {
		t.Errorf("the oldest thread is not archived: %v", err)
	}
}
