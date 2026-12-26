// Package anonymize copies a data export from Google, Facebook, Instagram or Apple with its structure intact and everything in it replaced.
//
// It works from what may be kept, not from what must go: a key, label or file name stays only if all its words
// are in vocabulary.txt, and every other value is replaced, whether or not it looks personal.
package anonymize

import (
	"archive/zip"
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

type kind int

const (
	kindUnknown kind = iota
	kindJSON
	kindHTML
	kindXML
	kindCSV
	kindCard
	kindMbox
	kindMail
	kindText
	kindZip
	kindMedia
	kindOther
)

// Anonymizer replaces values the same way throughout a run, so that a person, photo or ID that appears
// in several files, or in several exports of the same run, can still be recognized as the same one.
type Anonymizer struct {
	secret []byte // forgotten after the run, so nothing can be worked back
	years  int

	approved   map[string]struct{} // phrases that a person has looked at and allowed
	collecting bool                // first pass, which looks for names
	settingUp  bool                // between the passes, when the names of files are worked out

	names     map[string]struct{} // everything found where a name belongs
	nameWords map[string]struct{}
	paths     []string          // of all files in the export
	segments  map[string]string // names of files and folders, and what they became
	pathCache map[string]string
	assigned  map[string]map[string]string
	taken     map[string]map[string]struct{}
	orders    map[string][]int

	toReview map[string]int      // "kind<tab>phrase", replaced for want of knowing better
	removed  map[string]struct{} // longer words that were replaced, to look for in the copy

	Report Report
}

// Report says what happened, without anything from the export itself.
type Report struct {
	Files    map[string]int // by extension
	Unread   map[string]int // files that were damaged or in an unknown format, by extension, and replaced by a stand-in
	Skipped  int
	Reviews  int
	Leftover []string // words from the original that are still in the copy; empty unless something is wrong
}

// New prepares a run. Phrases in approved are kept as they are.
func New(approved []string) (*Anonymizer, error) {
	secret := make([]byte, 32) //nolint:mnd
	if _, err := rand.Read(secret); err != nil {
		return nil, err
	}
	return newWithSecret(secret, approved), nil
}

func newWithSecret(secret []byte, approved []string) *Anonymizer {
	m := &Anonymizer{
		secret: secret, approved: make(map[string]struct{}),
		names: make(map[string]struct{}), nameWords: make(map[string]struct{}),
		segments: make(map[string]string), pathCache: make(map[string]string),
		assigned: make(map[string]map[string]string), taken: make(map[string]map[string]struct{}), orders: make(map[string][]int),
		toReview: make(map[string]int), removed: make(map[string]struct{}),
	}
	for _, a := range approved {
		m.approved[a] = struct{}{}
	}
	const mostYears = 4
	m.years = 1 + m.stream("years", "").intn(mostYears)
	return m
}

// Run copies each input, a zip file or a folder, into the folder outDir. Exports that belong together,
// such as the numbered parts of one, have to be given together.
func (m *Anonymizer) Run(inputs []string, outDir string) error {
	// The first pass only looks for names, so that they are recognized wherever else they appear.
	m.collecting = true
	for _, in := range inputs {
		if err := m.eachFile(in, func(name string, _ time.Time, _ uint16, open opener) error {
			m.addPath(name)
			switch knownExtensions[strings.ToLower(path.Ext(name))] {
			case kindJSON, kindCSV, kindCard, kindMbox, kindMail, kindZip:
				return m.openFile(name, open, io.Discard)
			}
			return nil
		}); err != nil {
			return err
		}
	}
	m.collecting = false
	m.assigned, m.taken = make(map[string]map[string]string), make(map[string]map[string]struct{})
	m.pathCache, m.segments = make(map[string]string), make(map[string]string)
	m.toReview, m.removed = make(map[string]int), make(map[string]struct{})
	m.Report = Report{Files: make(map[string]int), Unread: make(map[string]int)}

	m.settingUp = true
	for _, p := range m.paths {
		m.Path(p)
	}
	m.settingUp = false

	var written []string
	for _, in := range inputs {
		out := filepath.Join(outDir, m.Path(filepath.Base(filepath.Clean(in))))
		if _, err := os.Lstat(out); err == nil {
			return fmt.Errorf("%s is already there; choose an empty folder", out)
		}
		written = append(written, out)
		if err := m.copyExport(in, out); err != nil {
			return errors.Join(err, removeAll(written))
		}
	}
	m.Report.Reviews = len(m.toReview)

	found := make(map[string]struct{})
	for _, out := range written {
		if err := m.eachFile(out, func(name string, _ time.Time, _ uint16, open opener) error {
			if err := m.lookForLeftovers(name, strings.NewReader(name), found); err != nil {
				return err
			}
			f, err := open()
			if err != nil {
				return err
			}
			defer f.Close()
			return m.lookForLeftovers(name, f, found)
		}); err != nil {
			return errors.Join(err, removeAll(written))
		}
	}
	if len(found) > 0 {
		for w := range found {
			m.Report.Leftover = append(m.Report.Leftover, w)
		}
		slices.Sort(m.Report.Leftover)
		return errors.Join(ErrLeftover, removeAll(written))
	}
	return nil
}

// ErrLeftover means that the copy still had something of the original in it, and was deleted.
var ErrLeftover = errors.New("words from the original were still in the copy, so the copy was deleted")

func (m *Anonymizer) addPath(p string) {
	if !skipFile(p) {
		m.paths = append(m.paths, p)
	}
}

func removeAll(paths []string) error {
	var err error
	for _, p := range paths {
		err = errors.Join(err, os.RemoveAll(p))
	}
	return err
}

type opener func() (io.ReadCloser, error)

type visitor func(name string, modified time.Time, method uint16, open opener) error

func (m *Anonymizer) eachFile(root string, visit visitor) error {
	info, err := os.Stat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		z, err := zip.OpenReader(root)
		if err != nil {
			return fmt.Errorf("%s: %w", filepath.Base(root), err)
		}
		defer z.Close()
		return eachInZip(&z.Reader, visit)
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		return visit(filepath.ToSlash(rel), info.ModTime(), zip.Deflate, func() (io.ReadCloser, error) { return os.Open(p) })
	})
}

func eachInZip(z *zip.Reader, visit visitor) error {
	for _, f := range z.File {
		if strings.HasSuffix(f.Name, "/") {
			continue
		}
		if err := visit(f.Name, f.Modified, f.Method, f.Open); err != nil {
			return err
		}
	}
	return nil
}

func (m *Anonymizer) copyExport(in, out string) error {
	info, err := os.Stat(in)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		f, err := os.Create(out)
		if err != nil {
			return err
		}
		z := zip.NewWriter(f)
		err = m.eachFile(in, m.intoZip(z))
		return errors.Join(err, z.Close(), f.Close())
	}
	return m.eachFile(in, func(name string, modified time.Time, _ uint16, open opener) error {
		if skipFile(name) {
			m.Report.Skipped++
			return nil
		}
		target := filepath.Join(out, filepath.FromSlash(m.Path(name)))
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		f, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return errors.New("two files would get the same name in the copy")
		}
		err = errors.Join(m.openFile(name, open, f), f.Close())
		moved := m.moveTime(modified)
		return errors.Join(err, os.Chtimes(target, moved, moved))
	})
}

func (m *Anonymizer) intoZip(z *zip.Writer) visitor {
	seen := make(map[string]struct{})
	return func(name string, modified time.Time, method uint16, open opener) error {
		if skipFile(name) {
			m.Report.Skipped++
			return nil
		}
		target := m.Path(name)
		if _, clash := seen[target]; clash {
			return errors.New("two files would get the same name in the copy")
		}
		seen[target] = struct{}{}
		if method != zip.Store {
			method = zip.Deflate
		}
		w, err := z.CreateHeader(&zip.FileHeader{Name: target, Method: method, Modified: m.moveTime(modified)})
		if err != nil {
			return err
		}
		return m.openFile(name, open, w)
	}
}

func (m *Anonymizer) openFile(name string, open opener, out io.Writer) error {
	f, err := open()
	if err != nil {
		return err
	}
	defer f.Close()
	return m.file(name, f, out)
}

// file replaces the content of one file. Errors never mention its name, which may be personal.
func (m *Anonymizer) file(name string, in io.Reader, out io.Writer) error {
	ext := strings.ToLower(path.Ext(name))
	k := knownExtensions[ext]
	if !m.collecting && m.Report.Files != nil {
		label := ext
		if k == kindUnknown {
			label = "(unknown type)"
		}
		m.Report.Files[label]++
	}
	switch k {
	case kindMedia:
		return m.media(ext, in, out)
	case kindMbox:
		return m.mbox(in, out)
	case kindZip:
		return m.nestedZip(in, out)
	case kindOther, kindUnknown:
		return m.standIn(in, out)
	}
	data, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	var made []byte
	switch k {
	case kindJSON:
		made, err = m.json(data)
	case kindHTML:
		made, err = m.html(data)
	case kindXML:
		made, err = m.xml(data)
	case kindCSV:
		made, err = m.csv(data, ext == ".tsv")
	case kindCard:
		made = m.card(data)
	case kindMail:
		made = m.message(data)
	default:
		made = m.text(data)
	}
	if err != nil {
		if !m.collecting && m.Report.Unread != nil {
			m.Report.Unread[ext]++
		}
		return m.standIn(bytes.NewReader(data), out)
	}
	_, err = out.Write(made)
	return err
}

// standIn takes the place of a file that this package can't rewrite. The same file always gets the same one.
func (m *Anonymizer) standIn(in io.Reader, out io.Writer) error {
	h := hmac.New(sha256.New, m.secret)
	if _, err := io.Copy(h, in); err != nil {
		return err
	}
	_, err := fmt.Fprintf(out, "Placeholder. The original file was removed. %x\n", h.Sum(nil))
	return err
}

// nestedZip handles a zip inside an export, as Apple sends them.
func (m *Anonymizer) nestedZip(in io.Reader, out io.Writer) error {
	tmp, err := os.CreateTemp("", "export-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	size, err := io.Copy(tmp, in)
	if err != nil {
		return err
	}
	z, err := zip.NewReader(tmp, size)
	if err != nil {
		if _, err := tmp.Seek(0, io.SeekStart); err != nil {
			return err
		}
		return m.standIn(tmp, out)
	}
	if m.collecting {
		return eachInZip(z, func(name string, _ time.Time, _ uint16, open opener) error {
			m.addPath(name)
			return m.openFile(name, open, io.Discard)
		})
	}
	made := zip.NewWriter(out)
	return errors.Join(eachInZip(z, m.intoZip(made)), made.Close())
}

// review notes a phrase that was replaced but may be part of the format, for a person to look at.
func (m *Anonymizer) review(what, phrase string) {
	const longest = 80
	if len(phrase) <= longest && !strings.ContainsAny(phrase, "\t\n") {
		m.toReview[what+"\t"+phrase]++
	}
}

// ToReview lists phrases that were replaced for want of knowing better, most common first. It may hold personal
// details, as whether something is personal is exactly what is asked.
func (m *Anonymizer) ToReview() []string {
	list := make([]string, 0, len(m.toReview))
	for phrase := range m.toReview {
		list = append(list, phrase)
	}
	slices.SortFunc(list, func(a, b string) int {
		if d := m.toReview[b] - m.toReview[a]; d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	for i, entry := range list {
		what, phrase, _ := strings.Cut(entry, "\t")
		list[i] = fmt.Sprintf("%s\t%s, %d times", phrase, what, m.toReview[entry])
	}
	return list
}

const shortestLeftover = 8 // shorter words turn up in made-up text by chance

var leftoverWord = regexp.MustCompile(`[\p{L}\p{M}\p{N}]+`)

// noteReplaced remembers what must not be in the copy.
func (m *Anonymizer) noteReplaced(original, made string) {
	if m.collecting || original == made {
		return
	}
	for _, w := range leftoverWord.FindAllString(strings.ToLower(original), -1) {
		if len(w) < shortestLeftover || m.expected(w) || strings.Trim(w, "0123456789") == "" && len(w) < 12 {
			continue
		}
		m.removed[w] = struct{}{}
	}
}

// expected reports whether a word can be in the copy without having come from the original.
func (m *Anonymizer) expected(w string) bool {
	if inVocabulary(w) {
		return true
	}
	_, ok := ownWords[w]
	return ok
}

// ownWords are the words this package writes itself.
var ownWords = func() map[string]struct{} {
	words := make(map[string]struct{})
	add := func(list ...string) {
		for _, s := range list {
			for _, w := range leftoverWord.FindAllString(strings.ToLower(s), -1) {
				words[w] = struct{}{}
			}
		}
	}
	add(firstNames...)
	add(lastNames...)
	add(accentedNames...)
	add(filler...)
	add(accentedFiller...)
	add(cardProperties...)
	add(commonHeaders...)
	add(examplePlace, "Examplecam", "Placeholder original removed", "boundary", "multipart alternative related application octet-stream quoted-printable")
	return words
}()

// lookForLeftovers reads the copy back, looking for longer words of the original.
func (m *Anonymizer) lookForLeftovers(name string, in io.Reader, found map[string]struct{}) error {
	switch knownExtensions[strings.ToLower(path.Ext(name))] {
	case kindMedia, kindOther, kindUnknown, kindZip:
		if _, isName := in.(*strings.Reader); !isName {
			return nil // made from nothing but numbers
		}
	}
	data, err := io.ReadAll(in)
	if err != nil {
		return err
	}
	text := string(data)
	if fixed := unescape(text); fixed != text {
		text += "\n" + fixed
	}
	for _, w := range leftoverWord.FindAllString(strings.ToLower(text), -1) {
		if _, bad := m.removed[w]; bad {
			found[w] = struct{}{}
		}
	}
	return nil
}

var unicodeEscape = regexp.MustCompile(`(?:\\u00[0-9a-f]{2})+`)

// unescape undoes the way Facebook writes accents, so that they can be compared.
func unescape(s string) string {
	return unicodeEscape.ReplaceAllStringFunc(s, func(e string) string {
		var raw []byte
		for i := 4; i+2 <= len(e); i += 6 {
			var b byte
			if _, err := fmt.Sscanf(e[i:i+2], "%02x", &b); err != nil {
				return e
			}
			raw = append(raw, b)
		}
		return string(raw)
	})
}
