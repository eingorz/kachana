package web

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"

	"github.com/eingorz/kachana/internal/media"
	"github.com/eingorz/kachana/internal/store"
	"github.com/eingorz/kachana/internal/video"
)

const (
	maxForm = 1 << 20 // everything but the files
	// How long a large file may travel over a slow mobile connection.
	transferTime = time.Hour
)

// maxUpload is the limit of a whole form: one file and the preview of a video.
func maxUpload(st store.Settings) int64 {
	return max(st.VideoBytes(), media.MaxBytes) + media.MaxBytes + maxForm
}

// readMultipart takes the place of ParseMultipartForm, which would leave
// originals in the temporary directory of the system after a crash. Files go
// to q.files, texts to the usual place.
func (q *request) readMultipart() error {
	mr, err := q.MultipartReader()
	if err != nil {
		return err
	}
	out := http.NewResponseController(q.w)
	until := time.Now().Add(transferTime)
	if err := errors.Join(out.SetReadDeadline(until), out.SetWriteDeadline(until.Add(time.Minute))); err != nil && !errors.Is(err, http.ErrNotSupported) {
		return err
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
		if q.files[name] != nil {
			return errBadInput
		}
		f, err := q.s.store.TempFile()
		if err != nil {
			return err
		}
		if q.files == nil {
			q.files = map[string]*os.File{}
		}
		q.files[name] = f
		if _, err := io.Copy(f, p); err != nil {
			return err
		}
	}
	q.PostForm, q.Form = texts, texts
	return nil
}

func (q *request) closeFiles() {
	for _, f := range q.files {
		f.Close()
	}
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

// upload reads an image field; nil means nothing was sent.
func (q *request) upload(field string) ([]byte, error) {
	f, size, err := q.file(field)
	if f == nil || err != nil {
		return nil, err
	}
	if size > media.MaxBytes {
		return nil, imageError(media.ErrBytes)
	}
	return io.ReadAll(io.NewSectionReader(f, 0, size))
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
		if np.Image, err = media.Process(data); errors.Is(err, media.ErrType) {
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
	if err != nil {
		return err
	}
	// The preview was made by a browser, so it is as untrusted as any other
	// image. A bad one is not worth refusing the video.
	if data, err := q.upload("poster"); err == nil && data != nil {
		if np.Poster, err = media.Process(data); err != nil {
			np.Poster = nil
		}
	}
	return nil
}

func imageError(err error) error {
	switch {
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
