package video

import (
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sample(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func clean(b []byte) (*Video, []byte, error) {
	v, err := Process(bytes.NewReader(b), int64(len(b)), 0)
	if err != nil {
		return nil, nil, err
	}
	var out bytes.Buffer
	n, err := v.WriteTo(&out)
	if err == nil && (n != v.Size() || out.Len() != len(b)) {
		err = errors.New("wrong output size")
	}
	return v, out.Bytes(), err
}

func mustClean(t testing.TB, b []byte) (*Video, []byte) {
	t.Helper()
	v, out, err := clean(b)
	if err != nil {
		t.Fatal(err)
	}
	return v, out
}

func wantReason(t testing.TB, b []byte, want Reason) {
	t.Helper()
	_, _, err := clean(b)
	var e *Error
	if !errors.As(err, &e) || e.Reason != want {
		t.Errorf("got %v, want %s", err, want)
	}
}

func TestSamples(t *testing.T) {
	for _, c := range []struct{ file, mime, video, audio string }{
		{"h264_aac.mp4", "video/mp4", "h264", "aac"},
		{"h264_aac_keys.mp4", "video/mp4", "h264", "aac"},
		{"h264_aac.mov", "video/mp4", "h264", "aac"},
		{"vp9_opus.webm", "video/webm", "vp9", "opus"},
		{"vp8_vorbis.webm", "video/webm", "vp8", "vorbis"},
	} {
		t.Run(c.file, func(t *testing.T) {
			in := sample(t, c.file)
			if !bytes.Contains(in, []byte("+12.3456")) && !bytes.Contains(in, []byte("loci")) {
				t.Fatal("the sample has no location to remove")
			}
			v, out := mustClean(t, in)
			i := v.Info
			if i.Mime != c.mime || i.VideoCodec != c.video || i.AudioCodec != c.audio || i.Width != 96 || i.Height != 64 {
				t.Errorf("info %+v", i)
			}
			if i.Duration < 550*time.Millisecond || i.Duration > 700*time.Millisecond {
				t.Errorf("duration %v", i.Duration)
			}
			for _, s := range []string{"12.3456", "065.4321", "secret-title", "ISO6709", "loci", "qt  "} {
				if bytes.Contains(out, []byte(s)) {
					t.Errorf("%q left in the output", s)
				}
			}
			again, out2 := mustClean(t, out)
			if again.Info != i || !bytes.Equal(out, out2) {
				t.Error("cleaning twice changes the file")
			}
			playable(t, in, out)
		})
	}
	wantReason(t, sample(t, "hevc.mp4"), HEVC)
}

func TestTexts(t *testing.T) {
	for _, r := range []Reason{NotVideo, TooBig, Broken, HEVC, VideoCodec, VideoProfile, AudioCodec, NoPicture, Dimensions, Layout, Encrypted} {
		if _, ok := texts[r]; !ok || r.Text("cs") == "" || r.Text("en") == "" || r.Text("cs") == r.Text("en") {
			t.Errorf("%s: missing text", r)
		}
	}
}

func TestRefusedInput(t *testing.T) {
	good := sample(t, "h264_aac.mp4")
	for name, b := range map[string][]byte{
		"empty": nil,
		"text":  []byte("this is definitely not a video file"),
		"png":   []byte("\x89PNG\r\n\x1a\n and some more bytes"),
		"heic":  []byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00heicmif1"),
		"mkv":   bytes.Replace(sample(t, "vp9_opus.webm"), []byte("\x42\x82\x84webm"), []byte("\x42\x82\x84matr"), 1),
	} {
		t.Run(name, func(t *testing.T) { wantReason(t, b, NotVideo) })
	}
	if _, err := Process(bytes.NewReader(good), int64(len(good)), 100); err == nil || err.(*Error).Reason != TooBig {
		t.Errorf("size limit: %v", err)
	}
	// HEVC relabelled as H.264.
	fake := bytes.Replace(sample(t, "hevc.mp4"), []byte("hvc1"), []byte("avc1"), 1)
	wantReason(t, bytes.Replace(fake, []byte("hvcC"), []byte("avcC"), 1), Broken)
	// Two moov boxes: which one is played depends on the browser.
	i := bytes.Index(good, []byte("moov")) - 4
	wantReason(t, append(bytes.Clone(good), good[i:]...), Broken)
	// Samples that point outside of the file or into the header.
	for _, to := range []byte{0x7F, 0} {
		b := bytes.Clone(good)
		b[bytes.Index(b, []byte("stco"))+12] = to
		b[bytes.Index(b, []byte("stco"))+15] = 0
		if _, _, err := clean(b); err == nil {
			t.Error("bad sample offset accepted")
		}
	}
}

// Every possible cut has to be noticed.
func TestTruncated(t *testing.T) {
	for _, f := range []string{"h264_aac.mp4", "h264_aac.mov", "vp9_opus.webm"} {
		b := sample(t, f)
		for n := range len(b) {
			if _, _, err := clean(b[:n]); err == nil {
				t.Fatalf("%s cut to %d of %d bytes accepted", f, n, len(b))
			}
		}
	}
}

// Counts from the file must not drive allocations or long loops.
func TestHugeCounts(t *testing.T) {
	good := sample(t, "h264_aac.mp4")
	for _, kind := range []string{"stts", "stsc", "stsz", "stco", "ctts", "stss", "elst", "dref", "stsd"} {
		b := bytes.Clone(good)
		at := bytes.Index(b, []byte(kind)) + 8
		if kind == "stsz" {
			at += 4
		}
		copy(b[at:], "\xFF\xFF\xFF\xFF")
		if n := testing.AllocsPerRun(1, func() {
			if _, _, err := clean(b); err == nil {
				t.Errorf("%s: accepted", kind)
			}
		}); n > 1000 {
			t.Errorf("%s: %v allocations", kind, n)
		}
	}
	deep := []byte("\x00\x00\x00\x10ftypisom\x00\x00\x00\x00")
	body := bytes.Repeat([]byte("\x00\x00\x00\x08free"), 20_000)
	moov := append(be.AppendUint32(nil, uint32(len(body)+8)), "moov"...)
	wantReason(t, append(append(deep, moov...), body...), Layout)
}

func mkbox(kind string, parts ...[]byte) []byte {
	body := bytes.Join(parts, nil)
	return append(append(be.AppendUint32(nil, uint32(len(body)+8)), kind...), body...)
}

func u32(v ...uint32) []byte {
	var b []byte
	for _, x := range v {
		b = be.AppendUint32(b, x)
	}
	return b
}

// iPhones and action cameras keep GPS in a separate track, dashcams in blocks
// no track mentions.
func TestTimedMetadata(t *testing.T) {
	in := sample(t, "h264_aac.mp4")
	i := bytes.Index(in, []byte("moov")) - 4
	secret := []byte("GPS +12.3456+065.4321/")
	hidden := mkbox("mdat", secret, []byte("junk no track uses"))
	dash := mkbox("free", []byte("freeGPS "), secret)
	at := uint32(i + 8)
	trak := mkbox("trak",
		mkbox("tkhd", make([]byte, 84)),
		mkbox("mdia",
			mkbox("mdhd", u32(0, 0, 0, 1000, 600, 0)),
			mkbox("hdlr", u32(0, 0), []byte("meta"), make([]byte, 13)),
			mkbox("minf", mkbox("stbl",
				mkbox("stsd", u32(0, 1), mkbox("mebx", make([]byte, 8))),
				mkbox("stts", u32(0, 1, 1, 600)), mkbox("stsc", u32(0, 1, 1, 1, 1)),
				mkbox("stsz", u32(0, uint32(len(secret)), 1)), mkbox("stco", u32(0, 1, at))))))
	moov := mkbox("moov", in[i+8:], trak)
	b := bytes.Join([][]byte{in[:i], hidden, dash, moov, mkbox("uuid", secret)}, nil)
	_, out := mustClean(t, b)
	for _, s := range []string{"12.3456", "GPS", "mebx", "uuid", "junk"} {
		if bytes.Contains(out, []byte(s)) {
			t.Errorf("%q left in the output", s)
		}
	}
	playable(t, in, out)
}

func TestScrubSEI(t *testing.T) {
	// A user data message around an escape, then a recovery point.
	nal := []byte{6, 5, 9, 'G', 'P', 0, 0, 3, 1, 'S', '1', '2', '3', 6, 1, 0xC4, 0x80}
	want := []byte{6, 5, 9, 0xFF, 0xFF, 0, 0, 3, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 6, 1, 0xC4, 0x80}
	if changed, err := scrubSEI(nal); err != nil || !changed || !bytes.Equal(nal, want) {
		t.Errorf("%v %v % x", changed, err, nal)
	}
	if changed, _ := scrubSEI(nal); changed {
		t.Error("second pass changed something")
	}
}

type failing struct{ io.ReaderAt }

func (failing) ReadAt([]byte, int64) (int, error) { return 0, os.ErrPermission }

func TestReadErrorIsNotRefusal(t *testing.T) {
	var e *Error
	if _, err := Process(failing{}, 1000, 0); !errors.Is(err, os.ErrPermission) || errors.As(err, &e) {
		t.Error(err)
	}
}

// The rest needs ffmpeg, which the program itself never uses.

func ffmpeg(t testing.TB, args ...string) []byte {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	out := filepath.Join(t.TempDir(), "out")
	args = append(append([]string{"-v", "error", "-y"}, args...), out)
	if msg, err := exec.Command("ffmpeg", args...).CombinedOutput(); err != nil {
		t.Skipf("this ffmpeg cannot make the file: %v %s", err, msg)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// playable decodes both files completely, compares every frame and checks that
// ffprobe finds no metadata.
func playable(t *testing.T, before, after []byte) {
	t.Helper()
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Log("ffmpeg not installed, decoding not checked")
		return
	}
	dir := t.TempDir()
	warnings := map[string]int{}
	decode := func(name string, b []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
		var msg bytes.Buffer
		cmd := exec.Command("ffmpeg", "-v", "warning", "-xerror", "-err_detect", "explode", "-i", p, "-map", "0:v", "-map", "0:a?", "-f", "framemd5", "-")
		cmd.Stderr = &msg
		out, err := cmd.Output()
		if err != nil {
			t.Errorf("%s: %v %s", name, err, msg.String())
		}
		warnings[name] = msg.Len()
		return string(out)
	}
	if a, b := decode("before", before), decode("after", after); a != b || a == "" {
		t.Errorf("decoded frames differ:\n%s\n%s", a, b)
	}
	if warnings["after"] > 0 && warnings["before"] == 0 {
		t.Error("decoder warns about the cleaned file")
	}
	out, err := exec.Command("ffprobe", "-v", "error", "-show_format", "-show_streams", "-show_chapters",
		"-show_packets", "-show_frames", filepath.Join(dir, "after")).CombinedOutput()
	if err != nil {
		t.Errorf("ffprobe: %v", err)
	}
	for line := range strings.Lines(strings.ToLower(string(out))) {
		if strings.HasPrefix(line, "chroma_location=") || strings.HasPrefix(line, "filename=") {
			continue
		}
		for _, bad := range []string{"location", "12.3456", "gps", "tag:title"} {
			if strings.Contains(line, bad) {
				t.Errorf("ffprobe still finds %s", line)
			}
		}
	}
}

const (
	testsrc = "testsrc=size=96x64:rate=10:duration=0.6"
	sine    = "sine=duration=0.6:sample_rate=48000"
)

func lavfi(args string) []string {
	return append([]string{"-f", "lavfi", "-i", testsrc, "-f", "lavfi", "-i", sine}, strings.Fields(args)...)
}

func TestVariants(t *testing.T) {
	for _, c := range []struct {
		name, args string
		reason     Reason
	}{
		{"faststart", "-c:v libx264 -pix_fmt yuv420p -c:a aac -movflags +faststart -f mp4", ""},
		{"baseline silent", "-an -c:v libx264 -profile:v baseline -pix_fmt yuv420p -f mp4", ""},
		{"odd size, SAR", "-an -c:v libx264 -vf scale=94:62,setsar=2 -pix_fmt yuv420p -f mp4", ""},
		{"timecode track", "-c:v libx264 -pix_fmt yuv420p -c:a aac -timecode 01:00:00:00 -f mov", ""},
		{"two sounds", "-map 0:v -map 1:a -map 1:a -c:v libx264 -pix_fmt yuv420p -c:a:0 ac3 -c:a:1 aac -f mp4", ""},
		{"interlaced", "-an -c:v libx264 -flags +ilme+ildct -pix_fmt yuv420p -f mp4", ""},
		{"10 bit", "-an -c:v libx264 -pix_fmt yuv420p10le -f mp4", VideoProfile},
		{"4:4:4", "-an -c:v libx264 -pix_fmt yuv444p -f mp4", VideoProfile},
		{"fragmented", "-c:v libx264 -pix_fmt yuv420p -c:a aac -movflags +frag_keyframe+empty_moov -f mp4", Layout},
		{"mp3", "-c:v libx264 -pix_fmt yuv420p -c:a libmp3lame -f mp4", AudioCodec},
		{"ac3", "-c:v libx264 -pix_fmt yuv420p -c:a ac3 -f mp4", AudioCodec},
		{"opus in mp4", "-c:v libx264 -pix_fmt yuv420p -c:a libopus -f mp4", AudioCodec},
		{"pcm", "-c:v libx264 -pix_fmt yuv420p -c:a pcm_s16le -f mov", AudioCodec},
		{"audio only", "-vn -c:a aac -f mp4", NoPicture},
		{"audio only webm", "-vn -c:a libopus -f webm", NoPicture},
		{"prores", "-an -c:v prores -f mov", VideoCodec},
		{"mpeg4", "-an -c:v mpeg4 -f mp4", VideoCodec},
		{"vp9 in mp4", "-an -c:v libvpx-vp9 -pix_fmt yuv420p -f mp4", VideoCodec},
		{"hev1", "-an -c:v libx265 -x265-params log-level=error -tag:v hev1 -f mp4", HEVC},
		{"8K", "-an -c:v libx264 -preset ultrafast -frames:v 1 -vf scale=7680:4320 -pix_fmt yuv420p -f mp4", VideoProfile},
		{"5K", "-an -c:v libx264 -preset ultrafast -frames:v 1 -vf scale=5120:256 -pix_fmt yuv420p -f mp4", Dimensions},
		{"live webm", "-c:v libvpx-vp9 -pix_fmt yuv420p -c:a libopus -f webm -live 1", ""},
		{"alpha webm", "-an -c:v libvpx-vp9 -pix_fmt yuva420p -f webm", ""},
		{"vp9 10 bit", "-an -c:v libvpx-vp9 -pix_fmt yuv420p10le -f webm", VideoProfile},
		{"vp9 4:4:4", "-an -c:v libvpx-vp9 -pix_fmt yuv444p -f webm", VideoProfile},
		{"av1", "-an -c:v libsvtav1 -pix_fmt yuv420p -f webm", VideoCodec},
		{"mkv", "-an -c:v libvpx-vp9 -f matroska", NotVideo},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			b := ffmpeg(t, lavfi(c.args)...)
			if c.reason != "" {
				wantReason(t, b, c.reason)
				return
			}
			v, out := mustClean(t, b)
			if v.Duration < 550*time.Millisecond || v.Duration > 750*time.Millisecond {
				t.Errorf("duration %v", v.Duration)
			}
			if c.name == "two sounds" {
				return // the first one is dropped on purpose
			}
			if c.name == "odd size, SAR" && (v.Width != 188 || v.Height != 62) {
				t.Errorf("size %dx%d", v.Width, v.Height)
			}
			playable(t, b, out)
		})
	}
}

func TestRotation(t *testing.T) {
	b := ffmpeg(t, "-display_rotation", "90", "-i", "testdata/h264_aac.mp4", "-c", "copy", "-f", "mp4")
	v, out := mustClean(t, b)
	if v.Width != 64 || v.Height != 96 {
		t.Errorf("size %dx%d", v.Width, v.Height)
	}
	playable(t, b, out)
}

func TestLocationInSEI(t *testing.T) {
	b := ffmpeg(t, "-i", "testdata/h264_aac.mp4", "-c", "copy", "-bsf:v",
		"h264_metadata=sei_user_data=086f3693-b7b3-4f2c-9653-21492feee5b8+GPS_12.3456", "-f", "mp4")
	if !bytes.Contains(b, []byte("GPS_12.3456")) {
		t.Fatal("nothing to remove")
	}
	_, out := mustClean(t, b)
	if bytes.Contains(out, []byte("GPS")) || bytes.Contains(out, []byte("x264")) {
		t.Error("user data left in the stream")
	}
	playable(t, b, out)
}

func FuzzProcess(f *testing.F) {
	for _, n := range []string{"h264_aac.mp4", "h264_aac_keys.mp4", "h264_aac.mov", "hevc.mp4", "vp9_opus.webm", "vp8_vorbis.webm"} {
		f.Add(sample(f, n))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		start := time.Now()
		v, out, err := clean(b)
		if d := time.Since(start); d > 5*time.Second {
			t.Fatalf("%d bytes took %v", len(b), d)
		}
		if err != nil {
			var e *Error
			if !errors.As(err, &e) {
				t.Fatalf("not a refusal: %v", err)
			}
			return
		}
		again, _, err := clean(out)
		if err != nil {
			t.Fatalf("own output refused: %v", err)
		}
		if again.Info != v.Info {
			t.Fatalf("%+v became %+v", v.Info, again.Info)
		}
	})
}

func FuzzSEI(f *testing.F) {
	f.Add([]byte{6, 5, 9, 'G', 'P', 0, 0, 3, 1, 'S', '1', '2', '3', 6, 1, 0xC4, 0x80})
	f.Fuzz(func(t *testing.T, b []byte) {
		n := len(b)
		if _, err := scrubSEI(b); err != nil {
			return
		}
		if changed, err := scrubSEI(b); changed || err != nil || len(b) != n {
			t.Fatalf("second pass: %v %v", changed, err)
		}
	})
}
