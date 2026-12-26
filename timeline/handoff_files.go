/*
	Timelinize
	Copyright (c) 2013 Matthew Holt

	This program is free software: you can redistribute it and/or modify
	it under the terms of the GNU Affero General Public License as published
	by the Free Software Foundation, either version 3 of the License, or
	(at your option) any later version.

	This program is distributed in the hope that it will be useful,
	but WITHOUT ANY WARRANTY; without even the implied warranty of
	MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
	GNU Affero General Public License for more details.

	You should have received a copy of the GNU Affero General Public License
	along with this program.  If not, see <https://www.gnu.org/licenses/>.
*/

package timeline

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/cshum/vipsgen/vips"
	"go.uber.org/zap"
)

// Sizes, in pixels, of the longest side of the pictures we make.
const (
	handoffPreviewSize  = 480
	handoffViewableSize = 2048
)

// Long names are cut off so that packages can be put in most folders
// on Windows, where a path is normally limited to 260 characters.
const handoffMaxNameLen = 90

// handoffWriter writes the files of a package, and remembers what was
// written so that it can be compared to what is on the drive afterward.
type handoffWriter struct {
	root string

	mu      sync.Mutex
	written map[string]handoffChecksum // by path in the package, with forward slashes
}

type handoffChecksum struct {
	sha256 [sha256.Size]byte
	size   int64
}

func newHandoffWriter(root string) *handoffWriter {
	return &handoffWriter{root: root, written: make(map[string]handoffChecksum)}
}

func (w *handoffWriter) fullPath(name string) string {
	return filepath.Join(w.root, filepath.FromSlash(name))
}

// create writes a new file, with write doing the writing.
func (w *handoffWriter) create(name string, write func(io.Writer) error) (err error) {
	fullPath := w.fullPath(name)
	if err := os.MkdirAll(filepath.Dir(fullPath), 0755); err != nil {
		return err
	}
	file, err := os.OpenFile(fullPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	defer func() {
		// some problems, like a full drive, may show up only when closing
		if closeErr := file.Close(); closeErr != nil && err == nil {
			err = closeErr
		}
	}()

	sum := sha256.New()
	counter := &countingWriter{Writer: io.MultiWriter(file, sum)}
	buffered := bufio.NewWriter(counter)
	if err := write(buffered); err != nil {
		return err
	}
	if err := buffered.Flush(); err != nil {
		return err
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	w.written[name] = handoffChecksum{sha256: [sha256.Size]byte(sum.Sum(nil)), size: counter.n}
	return nil
}

func (w *handoffWriter) createFrom(name string, content []byte) error {
	return w.create(name, func(out io.Writer) error {
		_, err := out.Write(content)
		return err
	})
}

type countingWriter struct {
	io.Writer
	n int64
}

func (cw *countingWriter) Write(p []byte) (int, error) {
	n, err := cw.Writer.Write(p)
	cw.n += int64(n)
	return n, err
}

// contextReader makes copying a large file stop when the job is canceled.
type contextReader struct {
	ctx context.Context //nolint:containedctx // io.Reader has no context parameter
	r   io.Reader
}

func (cr contextReader) Read(p []byte) (int, error) {
	if err := cr.ctx.Err(); err != nil {
		return 0, err
	}
	return cr.r.Read(p)
}

// copyFiles copies the original files into the package. The originals are only read.
func (a *handoffArchive) copyFiles(job *ActiveJob, w *handoffWriter) error {
	for i, f := range a.files {
		if err := job.Continue(); err != nil {
			return err
		}
		if i%100 == 0 {
			job.Message(fmt.Sprintf("Copying files (%s of %s)", handoffCount(i+1), handoffCount(len(a.files))))
		}
		if err := a.copyFile(job.Context(), w, f); err != nil {
			return fmt.Errorf("copying %s: %w", f.repoPath, err)
		}
		job.Progress(1)
	}
	return nil
}

func (a *handoffArchive) copyFile(ctx context.Context, w *handoffWriter, f *handoffFile) error {
	src, err := os.Open(f.src)
	if err != nil {
		return err
	}
	defer src.Close()

	var original hash.Hash
	err = w.create(f.dest, func(out io.Writer) error {
		original = newHash()
		_, err := io.Copy(io.MultiWriter(out, original), contextReader{ctx, src})
		return err
	})
	if err != nil {
		return err
	}
	// it is still worth having the file if it changed since it was
	// imported, but whoever gets the package ought to know
	if len(f.hash) > 0 && !bytes.Equal(original.Sum(nil), f.hash) {
		a.info.DamagedFiles = append(a.info.DamagedFiles, f.dest)
	}

	// so that sorting a folder by date does what one would expect
	if len(f.items) > 0 && !f.best().time.IsZero() {
		_ = os.Chtimes(w.fullPath(f.dest), time.Time{}, f.best().time) // not all file systems can do this for old dates
	}
	return nil
}

// verify reads back everything that was written
// and compares it to what should be there.
func (w *handoffWriter) verify(job *ActiveJob, a *handoffArchive) error {
	originals := make(map[string]struct{}, len(a.files))
	for _, f := range a.files {
		originals[f.dest] = struct{}{}
	}
	for _, name := range w.names() {
		if err := job.Continue(); err != nil {
			return err
		}
		if err := w.verifyFile(job.Context(), name); err != nil {
			return HandoffError{Message: "A file was not saved correctly, so the package was not finished. The drive may be failing; please try a different one.", Err: err}
		}
		if _, ok := originals[name]; ok {
			job.Progress(1)
		}
	}
	return nil
}

func (w *handoffWriter) verifyFile(ctx context.Context, name string) error {
	file, err := os.Open(w.fullPath(name))
	if err != nil {
		return err
	}
	defer file.Close()
	sum := sha256.New()
	n, err := io.Copy(sum, contextReader{ctx, file})
	if err != nil {
		return err
	}
	if want := w.written[name]; n != want.size || !bytes.Equal(sum.Sum(nil), want.sha256[:]) {
		return fmt.Errorf("%s is different from what was written", name)
	}
	return nil
}

func (w *handoffWriter) names() []string {
	names := make([]string, 0, len(w.written))
	for name := range w.written {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// writeChecksums writes a list of all files in the format of the common sha256sum command.
func (w *handoffWriter) writeChecksums() error {
	names := w.names()
	return w.create(handoffChecksumsFile, func(out io.Writer) error {
		for _, name := range names {
			sum := w.written[name].sha256
			// the path is relative to the package, which is where the command should be run
			if _, err := fmt.Fprintf(out, "%s *%s\n", hex.EncodeToString(sum[:]), name); err != nil {
				return err
			}
		}
		return nil
	})
}

// writePreviews makes a small version of every photo and video, and for photos that most browsers
// can't show (like those from iPhones), a larger one too. It is not an error if that isn't possible.
func (a *handoffArchive) writePreviews(job *ActiveJob, w *handoffWriter) error {
	var wg sync.WaitGroup
	queue := make(chan int)
	errs := make(chan error, 1)
	for range runtime.NumCPU() {
		wg.Go(func() {
			for i := range queue {
				if err := a.writePreview(job, w, a.files[i], i); err != nil {
					select {
					case errs <- err:
					default:
					}
				}
				job.Progress(1)
			}
		})
	}

	err := a.queuePreviews(job, queue, errs)
	close(queue)
	wg.Wait()
	if err != nil {
		return err
	}
	select {
	case err := <-errs:
		return err
	default:
		return nil
	}
}

func (a *handoffArchive) queuePreviews(job *ActiveJob, queue chan<- int, errs <-chan error) error {
	for i, f := range a.files {
		if !f.hasPreview() {
			continue
		}
		if err := job.Continue(); err != nil {
			return err
		}
		select {
		case queue <- i:
		case err := <-errs:
			return err
		}
	}
	return nil
}

func (a *handoffArchive) previewCount() int {
	var count int
	for _, f := range a.files {
		if f.hasPreview() {
			count++
		}
	}
	return count
}

func (f *handoffFile) hasPreview() bool {
	return f.role == roleProfile || f.isType("image/") || f.isType("video/")
}

func (a *handoffArchive) writePreview(job *ActiveJob, w *handoffWriter, f *handoffFile, i int) error {
	defer func() {
		// decoders can be fragile, and a single odd picture should not cost someone the package
		if r := recover(); r != nil {
			job.Logger().Error("panic making preview", zap.String("file", f.repoPath), zap.Any("panic", r))
		}
	}()

	var small, large []byte
	var err error
	if f.isType("video/") {
		small, err = handoffVideoPicture(job.Context(), f.src)
	} else {
		small, err = handoffPicture(f.src, handoffPreviewSize)
		if err == nil && !f.browserCanShow() {
			large, err = handoffPicture(f.src, handoffViewableSize)
		}
	}
	if err != nil {
		job.Logger().Warn("could not make preview", zap.String("file", f.repoPath), zap.Error(err))
	}
	// zero-padded groups, since some drives get very slow with many thousands of files in a folder
	const filesPerFolder = 1000
	base := fmt.Sprintf("previews/%d/%d", i/filesPerFolder, i)
	if len(small) > 0 {
		name := base + ".jpg"
		if err := w.createFrom(path.Join(handoffPagesDir, name), small); err != nil {
			return err
		}
		f.preview = name
	}
	if len(large) > 0 {
		name := base + "-large.jpg"
		if err := w.createFrom(path.Join(handoffPagesDir, name), large); err != nil {
			return err
		}
		f.viewable = name
	}
	return nil
}

func handoffPicture(filename string, size int) ([]byte, error) {
	cpuIntensiveThrottle <- struct{}{}
	defer func() { <-cpuIntensiveThrottle }()

	const quality = 80
	img, err := vips.NewThumbnail(filename, size, &vips.ThumbnailOptions{
		Height:        size,
		Size:          vips.SizeDown,
		OutputProfile: "srgb", // the profile is stripped below
		FailOn:        vips.FailOnNone,
	})
	if err != nil {
		return nil, err
	}
	defer img.Close()
	return img.JpegsaveBuffer(&vips.JpegsaveBufferOptions{
		Keep:       vips.KeepNone, // the original has its details; these don't need another copy of where a photo was taken
		Q:          quality,
		Interlace:  true,
		Background: []float64{255, 255, 255}, // white
	})
}

// handoffVideoPicture returns a still from the start of a video. It needs ffmpeg.
func handoffVideoPicture(ctx context.Context, filename string) ([]byte, error) {
	cpuIntensiveThrottle <- struct{}{}
	defer func() { <-cpuIntensiveThrottle }()

	const limit = time.Minute
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "ffmpeg", // the filename is an absolute path, so it can't be mistaken for an option
		"-nostdin", "-loglevel", "error",
		"-i", filename,
		"-frames:v", "1",
		"-vf", fmt.Sprintf("thumbnail=30,scale='min(%d,iw)':-2", handoffPreviewSize),
		"-f", "image2pipe", "-c:v", "mjpeg", "-q:v", "4",
		"-")
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.Bytes(), nil
}

// browserCanShow returns true if all common browsers can show the picture.
func (f *handoffFile) browserCanShow() bool {
	if len(f.items) == 0 {
		return true // profile picture, of which only the preview is used
	}
	mediaType, _, _ := strings.Cut(f.best().dataType, ";")
	switch strings.TrimSpace(mediaType) {
	case ImageJPEG, imagePNG, imageGif, ImageWebP, "image/svg+xml", "image/bmp":
		return true
	}
	return false
}

// nameFiles decides where in the package each file goes.
func (a *handoffArchive) nameFiles() {
	taken := make(map[string]struct{}, len(a.files))
	for _, f := range a.files {
		dir, name := f.folderAndName()
		name = handoffSafeName(name, "File")
		ext := path.Ext(name)
		stem := strings.TrimSuffix(name, ext)
		for i := 2; ; i++ {
			// most drives don't distinguish between upper and lower case
			key := strings.ToLower(dir + "/" + name)
			if _, ok := taken[key]; !ok {
				taken[key] = struct{}{}
				break
			}
			name = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		f.dest = dir + "/" + name
	}
}

func (f *handoffFile) folderAndName() (string, string) {
	if len(f.items) == 0 {
		return handoffDataDir + "/Profile pictures", path.Base(f.repoPath)
	}
	it := f.best()
	if f.role == roleBody {
		// the extension keeps a browser from opening it, since it may be
		// a web page from an email that phones home; the pages have a safe version
		return handoffDataDir + "/Long texts", strconv.FormatUint(it.id, 10) + strings.TrimSuffix(path.Ext(f.repoPath), ".txt") + ".txt"
	}

	name := it.filename
	// names in some exports have folders in them, from any kind of computer
	name = name[strings.LastIndexAny(name, `/\`)+1:]
	if name == "" {
		switch {
		case f.isType("image/"):
			name = "Photo without a name"
		case f.isType("video/"):
			name = "Video without a name"
		default:
			name = "File without a name"
		}
	}
	if path.Ext(name) == "" {
		name += path.Ext(f.repoPath)
	}

	// folders that someone put together stay the way they are, whatever else a file is a part of
	for _, item := range f.items {
		if item.folder != "" {
			if item.filename != "" {
				name = item.filename
			}
			return handoffFoldersDir + "/" + handoffSafePath(item.folder), name
		}
	}

	year := handoffNoDateDir
	if !it.time.IsZero() {
		year = fmt.Sprintf("%04d", it.time.Year())
		name = it.time.Format(time.DateOnly) + " " + name
	}
	switch {
	case f.role == roleAttachment:
		return handoffAttachmentsDir + "/" + year, name
	case f.role == roleGallery && f.isType("audio/"):
		return handoffAudioDir + "/" + year, name
	case f.role == roleGallery:
		return handoffPhotosDir + "/" + year, name
	}
	return handoffDocumentsDir + "/" + year, name
}

// handoffSafePath makes a path of folders which is allowed on all common file systems.
func handoffSafePath(folder string) string {
	// if there isn't room for all of it, files go in the last folder for which there is
	const maxPartLen, maxLen = 50, 110
	var safe string
	for part := range strings.SplitSeq(folder, "/") {
		if runes := []rune(part); len(runes) > maxPartLen {
			part = string(runes[:maxPartLen])
		}
		next := path.Join(safe, handoffSafeName(part, "Folder"))
		if safe != "" && len(next) > maxLen {
			break
		}
		safe = next
	}
	return safe
}

// handoffSafeName makes a name which is allowed on all common file systems.
func handoffSafeName(name, fallback string) string {
	name = strings.Map(func(r rune) rune {
		switch {
		case r == utf8.RuneError, unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1 // includes characters that reverse the direction of text, which can disguise the extension
		case strings.ContainsRune(`<>:"/\|?*`, r):
			return '_'
		case unicode.IsSpace(r):
			return ' '
		}
		return r
	}, name)
	name = strings.Trim(name, " .") // no hidden files, and Windows doesn't allow dots or spaces at the end

	const maxExtLen = 10
	ext := path.Ext(name)
	if len(ext) > maxExtLen || strings.ContainsRune(ext, ' ') {
		ext = ""
	}
	stem := []rune(strings.TrimSuffix(name, ext))
	if limit := handoffMaxNameLen - len(ext); len(stem) > limit {
		stem = stem[:limit]
	}
	// a character can be up to 4 bytes, and names can only be 255
	const maxBytes = 200
	for len(string(stem)) > maxBytes {
		stem = stem[:len(stem)-1]
	}
	name = strings.TrimRight(string(stem), " .")
	if name == "" {
		name = fallback
	}

	// Windows reserves these names, whatever comes after the first dot
	base, _, _ := strings.Cut(strings.ToUpper(name), ".")
	switch base = strings.TrimSpace(base); base {
	case "CON", "PRN", "AUX", "NUL":
		name = "_" + name
	default:
		if len(base) == len("COM1") && (strings.HasPrefix(base, "COM") || strings.HasPrefix(base, "LPT")) && unicode.IsDigit(rune(base[3])) {
			name = "_" + name
		}
	}
	return name + ext
}

// handoffWriteProblem explains common problems with writing
// files. It returns an empty string for any other error.
func handoffWriteProblem(err error) string {
	switch {
	case isDiskFull(err):
		return "There isn't enough room there. Please free up some space or choose another place."
	case isFileTooLarge(err):
		return "This drive can't hold files this large. Please use a drive formatted as exFAT, or choose another place."
	case errors.Is(err, os.ErrPermission):
		return "Files can't be saved there. Please choose another place."
	}
	return ""
}

// humanBytes returns a size as most computers show it.
func humanBytes(n int64) string {
	const kilo = 1000
	if n < kilo {
		return strconv.FormatInt(n, 10) + " bytes"
	}
	val := float64(n)
	unit := ""
	for _, unit = range []string{"KB", "MB", "GB", "TB"} {
		if val /= kilo; val < kilo {
			break
		}
	}
	const oneDigit = 10
	if val < oneDigit {
		return strconv.FormatFloat(val, 'f', 1, 64) + " " + unit
	}
	return strconv.FormatFloat(val, 'f', 0, 64) + " " + unit
}
