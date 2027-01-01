package web

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/eingorz/kachana/internal/emotes"
	"github.com/eingorz/kachana/internal/media"
	"github.com/eingorz/kachana/internal/store"
	"github.com/eingorz/kachana/internal/video"
)

const (
	maxForm = 1 << 20 // everything but the files
	// How long a large file may travel over a slow mobile connection.
	transferTime = time.Hour
)

const (
	uploadsPerUser = 2
	// How much arrives between two looks at the free space.
	uploadChunk = 8 << 20
)

// uploadCount keeps one person from holding the disk and the queue for images.
type uploadCount struct {
	mu sync.Mutex
	n  map[int64]int
}

func (c *uploadCount) begin(user int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.n[user] >= uploadsPerUser {
		return false
	}
	if c.n == nil {
		c.n = map[int64]int{}
	}
	c.n[user]++
	return true
}

func (c *uploadCount) end(user int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.n[user]--; c.n[user] <= 0 {
		delete(c.n, user)
	}
}

// fileLimits are the file fields the address expects with their sizes. Files
// sent anywhere else are refused before they take any space.
func (q *request) fileLimits() map[string]int64 {
	const image = 2 * media.MaxBytes // a little too large gets a better answer
	switch q.Pattern {
	case "POST /new", "POST /b/{board}", "POST /t/{id}":
		return map[string]int64{"image": max(q.settings.VideoBytes(), image), "poster": media.MaxBytes}
	case "POST /settings":
		return map[string]int64{"avatar": image}
	case "POST /admin/reactions":
		return map[string]int64{"image": image}
	case "POST /admin/reactions/import":
		return map[string]int64{"pack": emotes.MaxZip + 1<<20}
	case "POST /admin/instance/{kind}":
		if q.PathValue("kind") != store.BrandCSS {
			return map[string]int64{"image": image}
		}
	case "POST /setup/{step}":
		if q.PathValue("step") == store.BrandMascot {
			return map[string]int64{"image": image}
		}
	}
	return nil
}

// readMultipart takes the place of ParseMultipartForm, which would leave
// originals in the temporary directory of the system after a crash. Files go
// to q.files, texts to the usual place.
func (q *request) readMultipart(limits map[string]int64) error {
	mr, err := q.MultipartReader()
	if err != nil {
		return err
	}
	if limits != nil {
		out := http.NewResponseController(q.w)
		until := time.Now().Add(transferTime)
		if err := errors.Join(out.SetReadDeadline(until), out.SetWriteDeadline(until.Add(time.Minute))); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
	}
	texts, left := url.Values{}, int64(maxForm)
	for parts := 0; ; parts++ {
		p, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if parts == 100 {
			return errBadInput
		}
		name := p.FormName()
		if p.FileName() == "" {
			b, err := io.ReadAll(io.LimitReader(p, left+1))
			if err != nil {
				return err
			}
			if left -= int64(len(b)); left < 0 {
				return errBadInput
			}
			texts.Add(name, string(b))
			continue
		}
		if limits[name] == 0 || q.files[name] != nil {
			return errBadInput
		}
		if err := q.receive(name, p, limits[name]); err != nil {
			return err
		}
	}
	q.PostForm, q.Form = texts, texts
	return nil
}

// receive stores one file, as long as there is room for it.
func (q *request) receive(name string, from io.Reader, limit int64) error {
	if q.files == nil {
		if !q.s.uploads.begin(q.user.ID) {
			return httpError{http.StatusTooManyRequests, "error.uploads"}
		}
		q.files, q.uploader = map[string]*os.File{}, q.user.ID
		if err := q.s.store.Room(max(q.ContentLength, 0)); err != nil {
			return err
		}
	}
	f, err := q.s.store.TempFile()
	if err != nil {
		return err
	}
	q.files[name] = f
	for size := int64(0); ; {
		n, err := io.CopyN(f, from, uploadChunk)
		if size += n; size > limit {
			return tooLarge(q)
		}
		if err == io.EOF {
			return nil
		}
		if err == nil {
			err = q.s.store.Room(0)
		}
		if err != nil {
			return err
		}
	}
}

func (q *request) closeFiles() {
	if q.files == nil {
		return
	}
	for _, f := range q.files {
		f.Close()
	}
	q.s.uploads.end(q.uploader)
}

// file returns an uploaded file and its size, nil when nothing was sent.
func (q *request) file(field string) (*os.File, int64, error) {
	f := q.files[field]
	if f == nil {
		return nil, 0, nil
	}
	fi, err := f.Stat()
	if err != nil || fi.Size() == 0 {
		return nil, 0, err
	}
	return f, fi.Size(), nil
}

// upload returns an image field; nil means nothing was sent. It stays on disk
// until its turn to be processed comes.
func (q *request) upload(field string) (media.Source, error) {
	f, size, err := q.file(field)
	if f == nil || err != nil {
		return nil, err
	}
	return io.NewSectionReader(f, 0, size), nil
}

// attachment reads the file of a post, an image or a video, into np.
func (q *request) attachment(np *store.NewPost) error {
	f, size, err := q.file("image")
	if f == nil || err != nil {
		return err
	}
	head := make([]byte, video.HeadSize)
	if n, err := f.ReadAt(head, 0); err != nil && err != io.EOF {
		return err
	} else if !video.Is(head[:n]) {
		data, err := q.upload("image")
		if err != nil {
			return err
		}
		if np.Image, err = processed(q, data, media.Process); errors.Is(err, media.ErrType) {
			return invalid("error.file_type")
		}
		return imageError(err)
	}
	np.Video, err = video.Process(f, size, q.settings.VideoBytes())
	var bad *video.Error
	if errors.As(err, &bad) {
		q.s.log.Print(bad)
		if bad.Reason == video.TooBig {
			return invalid("error.video_bytes", q.settings.VideoBytes()>>20)
		}
		return invalid(bad.Reason.Text(q.lang))
	}
	if err == nil {
		err = q.recheck()
	}
	if err != nil {
		return err
	}
	// The preview was made by a browser, so it is as untrusted as any other
	// image. A bad one is not worth refusing the video.
	if data, err := q.upload("poster"); err == nil && data != nil {
		np.Poster, err = processed(q, data, media.Process)
		if errors.Is(err, errLoggedOut) {
			return err
		}
		if err != nil {
			np.Poster = nil
		}
	}
	return nil
}

// processed cleans an uploaded image and then checks the login again, because
// the image may have waited for its turn.
func processed[T any](q *request, src media.Source, clean func(media.Source) (T, error)) (T, error) {
	v, err := clean(src)
	if err == nil {
		err = q.recheck()
	}
	return v, err
}

// cropped is processed for an image with an optional square in the field "crop".
func (q *request) cropped(src media.Source, clean func(media.Source, *media.Crop) (*media.Image, error)) (*media.Image, error) {
	crop, err := media.ParseCrop(q.PostFormValue("crop"))
	if err != nil {
		return nil, err
	}
	return processed(q, src, func(src media.Source) (*media.Image, error) { return clean(src, crop) })
}

func imageError(err error) error {
	switch {
	case errors.Is(err, media.ErrCrop):
		return invalid("error.crop")
	case errors.Is(err, media.ErrType):
		return invalid("error.image_type")
	case errors.Is(err, media.ErrBytes):
		return invalid("error.image_bytes")
	case errors.Is(err, media.ErrPixels):
		return invalid("error.image_pixels")
	case errors.Is(err, media.ErrAnimated):
		return invalid("error.image_animated")
	case errors.Is(err, media.ErrOpaque):
		return invalid("error.image_opaque")
	case errors.Is(err, media.ErrEmpty):
		return invalid("error.image_empty")
	case errors.Is(err, media.ErrBroken):
		return invalid("error.image_broken")
	}
	return err
}

func tooLarge(q *request) error {
	return httpError{http.StatusRequestEntityTooLarge, q.T("error.upload_bytes", strconv.FormatInt(q.settings.VideoBytes()>>20, 10))}
}
