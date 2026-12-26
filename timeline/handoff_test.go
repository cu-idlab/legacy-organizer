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
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// handoffFixture is a small made-up timeline.
type handoffFixture struct {
	t  *testing.T
	tl *Timeline
}

func newHandoffFixture(t *testing.T) handoffFixture {
	t.Helper()
	tl, err := Create(t.Context(), filepath.Join(t.TempDir(), "archive"))
	if err != nil {
		t.Fatalf("creating timeline: %v", err)
	}
	t.Cleanup(func() { tl.Close() })
	fix := handoffFixture{t, tl}
	fix.exec(`DELETE FROM entities`)
	return fix
}

func (fix handoffFixture) exec(q string, args ...any) uint64 {
	fix.t.Helper()
	res, err := fix.tl.db.WritePool.ExecContext(fix.t.Context(), q, args...)
	if err != nil {
		fix.t.Fatalf("%s: %v", q, err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		fix.t.Fatal(err)
	}
	return uint64(id)
}

// person adds someone and returns their attribute ID.
func (fix handoffFixture) person(name, email string) uint64 {
	fix.t.Helper()
	entID := fix.exec(`INSERT INTO entities (type_id, name) VALUES ((SELECT id FROM entity_types WHERE name='person'), ?)`, name)
	attrID := fix.exec(`INSERT INTO attributes (name, value) VALUES ('email_address', ?)`, email)
	fix.exec(`INSERT INTO entity_attributes (entity_id, attribute_id) VALUES (?, ?)`, entID, attrID)
	return attrID
}

type handoffFixtureItem struct {
	source, class, filename, dataType, text, file, meta string
	content                                             []byte // of the file
	when                                                string // like 2016-07-04 14:30:00
	from                                                uint64
	hidden, deleted                                     bool
}

func (fix handoffFixture) item(it handoffFixtureItem) uint64 {
	fix.t.Helper()
	fix.exec(`INSERT OR IGNORE INTO data_sources (name, title) VALUES (?, ?)`, it.source, it.source)
	null := func(s string) any {
		if s == "" {
			return nil
		}
		return s
	}
	var when, from, hash, hidden, deleted any
	if it.when != "" {
		ts, err := time.Parse(time.DateTime, it.when)
		if err != nil {
			fix.t.Fatal(err)
		}
		when = ts.UnixMilli()
	}
	if it.from != 0 {
		from = it.from
	}
	if it.file != "" {
		full := fix.tl.FullPath(it.file)
		if err := os.MkdirAll(filepath.Dir(full), 0700); err != nil {
			fix.t.Fatal(err)
		}
		if err := os.WriteFile(full, it.content, 0600); err != nil {
			fix.t.Fatal(err)
		}
		h := newHash()
		h.Write(it.content)
		hash = h.Sum(nil)
	}
	if it.hidden {
		hidden = 1
	}
	if it.deleted {
		deleted = 1
	}
	return fix.exec(`INSERT INTO items
		(data_source_id, classification_id, attribute_id, filename, timestamp, data_type, data_text, data_file, data_hash, metadata, hidden, deleted)
		VALUES ((SELECT id FROM data_sources WHERE name=?), (SELECT id FROM classifications WHERE name=?), ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		it.source, it.class, from, null(it.filename), when, null(it.dataType), null(it.text), null(it.file), hash, null(it.meta), hidden, deleted)
}

func (fix handoffFixture) relate(label, fromColumn string, from uint64, toColumn string, to uint64, value any) {
	fix.t.Helper()
	fix.exec(`INSERT OR IGNORE INTO relations (label, directed, subordinating) VALUES (?, true, ?)`, label, label == "attachment" || label == "motion")
	fix.exec(`INSERT INTO relationships (relation_id, `+fromColumn+`, `+toColumn+`, value) VALUES ((SELECT id FROM relations WHERE label=?), ?, ?, ?)`,
		label, from, to, value)
}

func handoffTestPicture(t *testing.T, shade uint8) []byte {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, 900, 600))
	for i := range img.Pix {
		img.Pix[i] = shade
	}
	img.SetGray(0, 0, color.Gray{Y: ^shade})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// make creates a package and waits for the job to end.
func (fix handoffFixture) make(destination string) (Job, string) {
	fix.t.Helper()
	jobID, folder, err := fix.tl.CreateHandoffPackage(fix.t.Context(), destination)
	if err != nil {
		fix.t.Fatalf("creating package: %v", err)
	}
	return fix.wait(jobID), folder
}

func (fix handoffFixture) wait(jobID uint64) Job {
	fix.t.Helper()
	ctx, cancel := context.WithTimeout(fix.t.Context(), time.Minute)
	defer cancel()
	for {
		jobs, err := fix.tl.GetJobs(ctx, []uint64{jobID}, 0)
		if err != nil {
			fix.t.Fatal(err)
		}
		switch jobs[0].State {
		case JobSucceeded, JobFailed, JobAborted:
			return jobs[0]
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestHandoffPackage(t *testing.T) {
	fix := newHandoffFixture(t)
	margaret := fix.person("Margaret <b>Ellis</b>", "margaret@example.com")
	rosa := fix.person("Rosa Ellis", "rosa@example.com")

	beach, wedding, garden := handoffTestPicture(t, 40), handoffTestPicture(t, 80), handoffTestPicture(t, 120)

	photo := fix.item(handoffFixtureItem{source: "Photos", class: "media", filename: "beach?.png", dataType: "image/png", file: "data/1.png", content: beach, when: "2016-07-04 14:30:00", meta: `{"Description":"Low tide"}`})
	fix.item(handoffFixtureItem{source: "Photos", class: "media", filename: "scan.png", dataType: "image/png", file: "data/2.png", content: wedding})
	fix.item(handoffFixtureItem{source: "Photos", class: "media", filename: "gone.jpg", when: "2001-01-01 00:00:00"})
	fix.item(handoffFixtureItem{source: "Photos", class: "media", filename: "BEACH?.png", when: "2016-07-04 20:30:00"}) // details of the first photo
	album := fix.item(handoffFixtureItem{source: "Photos", class: "collection", dataType: "text/plain", text: "Summer & sun"})
	fix.relate("in_collection", "from_item_id", photo, "to_item_id", album, 0)

	// an exact copy of a photo, attached to a post
	post := fix.item(handoffFixtureItem{source: "Social", class: "social", dataType: "text/plain", text: "At last <script>alert(1)</script>", when: "2016-07-05 08:00:00", from: margaret})
	shared := fix.item(handoffFixtureItem{source: "Social", class: "social", filename: "1234.png", dataType: "image/png", file: "data/3.png", content: beach, when: "2016-07-05 08:00:00", from: margaret})
	fix.relate("attachment", "from_item_id", post, "to_item_id", shared, nil)

	message := fix.item(handoffFixtureItem{source: "Social", class: "message", dataType: "text/plain", text: "Did you eat?", when: "2017-01-01 10:00:00", from: rosa})
	fix.relate("sent", "from_item_id", message, "to_attribute_id", margaret, nil)
	fix.relate("reacted", "from_attribute_id", margaret, "to_item_id", message, "👍")
	sent := fix.item(handoffFixtureItem{source: "Social", class: "message", filename: "garden.png", dataType: "image/png", file: "data/4.png", content: garden, when: "2017-01-01 10:01:00", from: rosa})
	fix.relate("sent", "from_item_id", sent, "to_attribute_id", margaret, nil)

	email := fix.item(handoffFixtureItem{source: "Mail", class: "email", dataType: "text/html", file: "data/5.html", when: "2018-03-03 12:00:00", from: rosa, meta: `{"Subject":"Plum cake"}`,
		content: []byte(`<html><head><script>steal()</script></head><body onload="steal()"><p>Six plums.</p><img src="https://tracker.example/pixel.gif"><a href="javascript:steal()">Click</a></body></html>`)})
	fix.relate("sent", "from_item_id", email, "to_attribute_id", margaret, nil)

	fix.item(handoffFixtureItem{source: "Social", class: "social", dataType: "text/plain", text: "SECRET-HIDDEN", when: "2015-01-01 00:00:00", hidden: true})
	fix.item(handoffFixtureItem{source: "Photos", class: "media", filename: "SECRET-DELETED.png", dataType: "image/png", file: "data/6.png", content: handoffTestPicture(t, 200), deleted: true})

	destination := t.TempDir()
	job, folder := fix.make(destination)
	if job.State != JobSucceeded {
		t.Fatalf("job %s: %s", job.State, deref(job.Message))
	}

	// the only thing in the destination is the finished package
	entries, err := os.ReadDir(destination)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || filepath.Join(destination, entries[0].Name()) != folder {
		t.Errorf("unexpected files in destination: %v", entries)
	}

	files := readHandoffPackage(t, folder)

	t.Run("originals", func(t *testing.T) {
		for name, want := range map[string][]byte{
			"Photos and videos/2016/2016-07-04 beach_.png": beach,
			"Photos and videos/No date/scan.png":           wedding,
			"Attachments/2017/2017-01-01 garden.png":       garden,
		} {
			if !bytes.Equal(files[name], want) {
				t.Errorf("%s is missing or different from the original", name)
			}
		}
		var copies int
		for _, content := range files {
			if bytes.Equal(content, beach) {
				copies++
			}
		}
		if copies != 1 {
			t.Errorf("expected one copy of a photo that was imported twice, got %d", copies)
		}
	})

	t.Run("summary", func(t *testing.T) {
		info, resultFolder, err := fix.tl.HandoffResult(t.Context(), job.ID)
		if err != nil {
			t.Fatal(err)
		}
		if resultFolder != folder {
			t.Errorf("expected folder %s, got %s", folder, resultFolder)
		}
		if info.Photos != 2 || info.Albums != 1 || info.Posts != 1 || info.Conversations != 1 || info.Messages != 2 || info.Emails != 1 || info.People != 1 || info.NoDate != 1 {
			t.Errorf("wrong counts: %+v", info)
		}
		if len(info.MissingFiles) != 1 || !strings.Contains(info.MissingFiles[0], "gone.jpg") {
			t.Errorf("wrong missing files: %v", info.MissingFiles)
		}
		if len(info.DamagedFiles) != 0 {
			t.Errorf("wrong damaged files: %v", info.DamagedFiles)
		}
	})

	t.Run("nothing hidden or deleted", func(t *testing.T) {
		for name, content := range files {
			if strings.Contains(name, "SECRET") || bytes.Contains(content, []byte("SECRET")) {
				t.Errorf("%s has something that was hidden or deleted", name)
			}
		}
	})

	t.Run("pages", func(t *testing.T) {
		for name, wants := range map[string][]string{
			"Open this first.html":      {"not locked", "Pages/messages.html", "2 photos", "Margaret &lt;b&gt;Ellis"},
			"Pages/photos-2016.html":    {"Low tide", "Summer &amp; sun", "Photos and Social", "previews/"},
			"Pages/posts-2016.html":     {"At last &lt;script&gt;", "previews/"},
			"Pages/conversation-1.html": {"Did you eat?", "reacted 👍", "garden.png"},
			"Pages/email-2018.html":     {"Plum cake", "Six plums."},
			"Pages/about.html":          {"gone.jpg"},
		} {
			for _, want := range wants {
				if !bytes.Contains(files[name], []byte(want)) {
					t.Errorf("%s does not have %q", name, want)
				}
			}
		}
		// messages are only shown to someone who chooses to look at them
		if bytes.Contains(files["Open this first.html"], []byte("Did you eat")) || bytes.Contains(files["Pages/messages.html"], []byte("Did you eat")) {
			t.Error("text of a message is shown before it is opened")
		}
	})

	t.Run("links", func(t *testing.T) { checkHandoffLinks(t, files) })

	t.Run("data", func(t *testing.T) {
		lines := bytes.Split(bytes.TrimSpace(files["Data/items.jsonl"]), []byte("\n"))
		if len(lines) != 10 {
			t.Errorf("expected 10 items, got %d", len(lines))
		}
		for _, line := range lines {
			var it handoffDataItem
			if err := json.Unmarshal(line, &it); err != nil {
				t.Fatal(err)
			}
			if _, ok := files[it.File]; it.File != "" && !ok {
				t.Errorf("file of item %d is not in the package: %s", it.ID, it.File)
			}
		}
		if got := bytes.Count(files["Data/checksums-sha256.txt"], []byte("\n")); got != len(files)-1 {
			t.Errorf("expected checksums of %d files, got %d", len(files)-1, got)
		}
	})

	t.Run("second package", func(t *testing.T) {
		if job, second := fix.make(destination); job.State != JobSucceeded || second == folder {
			t.Errorf("second package: %s %s", job.State, second)
		}
	})
}

func readHandoffPackage(t *testing.T, folder string) map[string][]byte {
	t.Helper()
	files := make(map[string][]byte)
	err := filepath.WalkDir(folder, func(fpath string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(folder, fpath)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)], err = os.ReadFile(fpath)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// checkHandoffLinks makes sure that everything pages refer to is in
// the package, and that nothing can be loaded from anywhere else.
func checkHandoffLinks(t *testing.T, files map[string][]byte) {
	t.Helper()
	attr := regexp.MustCompile(`\b(href|src|poster)="([^"]*)"`)
	for name, content := range files {
		if filepath.Ext(name) != ".html" {
			continue
		}
		for _, match := range attr.FindAllSubmatch(content, -1) {
			link := strings.ReplaceAll(string(match[2]), "&#43;", "+")
			u, err := url.Parse(link)
			if err != nil {
				t.Errorf("%s: bad link %q: %v", name, link, err)
				continue
			}
			if u.IsAbs() || u.Host != "" {
				if string(match[1]) != "href" || (u.Scheme != "https" && u.Scheme != "http") {
					t.Errorf("%s: refers to something outside of the package: %s", name, link)
				}
				continue
			}
			if u.Path == "" {
				continue
			}
			target := filepath.ToSlash(filepath.Join(filepath.Dir(name), u.Path))
			if _, ok := files[target]; !ok {
				t.Errorf("%s: broken link %q", name, link)
			}
		}
	}
}

func TestHandoffPackageDamagedOriginal(t *testing.T) {
	fix := newHandoffFixture(t)
	fix.item(handoffFixtureItem{source: "Photos", class: "media", filename: "a.png", dataType: "image/png", file: "data/1.png", content: handoffTestPicture(t, 10), when: "2016-07-04 14:30:00"})
	if err := os.WriteFile(fix.tl.FullPath("data/1.png"), []byte("not what was imported"), 0600); err != nil {
		t.Fatal(err)
	}
	job, _ := fix.make(t.TempDir())
	if job.State != JobSucceeded {
		t.Fatalf("one damaged photo should not cost someone the package: %s", deref(job.Message))
	}
	info, _, err := fix.tl.HandoffResult(t.Context(), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Photos and videos/2016/2016-07-04 a.png"}; !slices.Equal(info.DamagedFiles, want) {
		t.Errorf("expected damaged files %v, got %v", want, info.DamagedFiles)
	}
}

func TestHandoffPackageDestination(t *testing.T) {
	fix := newHandoffFixture(t)
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(fix.tl.Dir(), link); err != nil {
		link = fix.tl.Dir() // not everyone may make links on Windows
	}
	for name, destination := range map[string]string{
		"empty":            "",
		"relative":         "Documents",
		"does not exist":   filepath.Join(t.TempDir(), "nope"),
		"a file":           file,
		"the timeline":     fix.tl.Dir(),
		"in the timeline":  filepath.Join(fix.tl.Dir(), "data"),
		"link to timeline": link,
	} {
		t.Run(name, func(t *testing.T) {
			if name == "in the timeline" {
				if err := os.MkdirAll(destination, 0700); err != nil {
					t.Fatal(err)
				}
			}
			_, _, err := fix.tl.CreateHandoffPackage(t.Context(), destination)
			if _, ok := err.(HandoffError); !ok { //nolint:errorlint // it is not wrapped
				t.Errorf("expected an error to show to the person, got %v", err)
			}
		})
	}
}

func TestHandoffStagingLeavesOtherFoldersAlone(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "Package (not finished)")
	keep := filepath.Join(folder, "keep.txt")
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keep, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := prepareHandoffStaging(folder); err == nil {
		t.Error("expected an error when a folder that isn't ours is in the way")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("file in someone else's folder is gone: %v", err)
	}
}

func TestHandoffVerify(t *testing.T) {
	w := newHandoffWriter(t.TempDir())
	if err := w.createFrom("a/b.txt", []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if err := w.verifyFile(t.Context(), "a/b.txt"); err != nil {
		t.Errorf("good file: %v", err)
	}
	if err := os.WriteFile(w.fullPath("a/b.txt"), []byte("hellp"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := w.verifyFile(t.Context(), "a/b.txt"); err == nil {
		t.Error("expected an error for a file that is different")
	}
}

func TestHandoffTime(t *testing.T) {
	original := time.Local
	defer func() { time.Local = original }()
	time.Local = time.FixedZone("somewhere", -7*60*60)

	// as they are read from the database
	const format = "2006-01-02 15:04"
	unknownZone := time.Date(2023, 6, 10, 18, 30, 0, 0, time.Local).UTC()
	if got := handoffTime(unknownZone, nil).Format(format); got != "2023-06-10 18:30" {
		t.Errorf("time isn't what the clock said: %s", got)
	}
	offset := 2 * 60 * 60
	knownZone := time.Date(2023, 6, 10, 18, 30, 0, 0, time.FixedZone("", offset))
	if got := handoffTime(knownZone, &offset).Format(format); got != "2023-06-10 18:30" {
		t.Errorf("time isn't in its own time zone: %s", got)
	}
}

func TestHandoffSafeName(t *testing.T) {
	for input, want := range map[string]string{
		"beach.jpg":                       "beach.jpg",
		`a<b>c:d"e/f\g|h?i*j.jpg`:         "a_b_c_d_e_f_g_h_i_j.jpg",
		"":                                "File",
		"...":                             "File",
		".hidden":                         "hidden",
		"trailing. ":                      "trailing",
		"con.jpg":                         "_con.jpg",
		"COM1":                            "_COM1",
		"comet.png":                       "comet.png",
		"Señora Ellis 😀.jpg":              "Señora Ellis 😀.jpg",
		"photo\u202egpj.exe":              "photogpj.exe",
		"tab\there.txt":                   "tabhere.txt",
		strings.Repeat("a", 300) + ".jpg": strings.Repeat("a", 86) + ".jpg",
		strings.Repeat("😀", 80) + ".jpg":  strings.Repeat("😀", 50) + ".jpg",
	} {
		if got := handoffSafeName(input, "File"); got != want {
			t.Errorf("%q: expected %q, got %q", input, want, got)
		}
	}
}

func TestSanitizeHandoffHTML(t *testing.T) {
	formatted, text, err := sanitizeHandoffHTML(`<html><head><title>T</title><style>p{color:red}</style><meta http-equiv="refresh" content="0;url=https://evil.example"><base href="https://evil.example/">
<link rel="stylesheet" href="https://evil.example/a.css"></head><body background="https://evil.example/b.png"><h1>Hello
there</h1><p onclick="x()">One<br>two <b>three</b></p><div>Four</div><svg><script>x()</script></svg><iframe src="https://evil.example"></iframe>
<img src="https://evil.example/pixel.gif" srcset="https://evil.example/2.gif 2x"><img src="data:image/gif;base64,R0lGOD"><a href=" JavaScript:x()">bad</a><a href="https://good.example/?a=1&b=2">good</a><form action="https://evil.example"><input></form></body></html>`)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"evil.example", "script", "onclick", "<iframe", "<form", "refresh"} {
		if strings.Contains(strings.ToLower(string(formatted)), bad) {
			t.Errorf("%q was not removed: %s", bad, formatted)
		}
	}
	for _, good := range []string{"Content-Security-Policy", "data:image/gif", "https://good.example/?a=1&amp;b=2", "color:red"} {
		if !bytes.Contains(formatted, []byte(good)) {
			t.Errorf("%q is missing: %s", good, formatted)
		}
	}
	if want := "Hello there\n\nOne\ntwo three\n\nFour\nbadgood"; text != want {
		t.Errorf("expected text %q, got %q", want, text)
	}
}

func TestHandoffPackagePersonalFolders(t *testing.T) {
	fix := newHandoffFixture(t)
	fix.person("Margaret Ellis", "margaret@example.com")

	add := func(location, class, dataType, when, until string, content []byte) {
		t.Helper()
		id := fix.item(handoffFixtureItem{source: PersonalFolderDataSource, class: class, filename: path.Base(location),
			dataType: dataType, file: "data/" + location, content: content, when: when})
		var timeframe any
		if until != "" {
			ts, err := time.Parse(time.DateTime, until)
			if err != nil {
				t.Fatal(err)
			}
			timeframe = ts.UnixMilli()
		}
		fix.exec(`UPDATE items SET intermediate_location=?, timeframe=?, time_offset=0 WHERE id=?`, location, timeframe, id)
	}
	const christmas = "Family/Scans/Christmas 1962/"
	add(christmas+"scan10.jpg", ClassMedia.Name, "image/jpeg", "1962-01-01 00:00:00", "1963-01-01 00:00:00", handoffTestPicture(t, 10))
	add(christmas+"scan9.jpg", ClassMedia.Name, "image/jpeg", "1962-01-01 00:00:00", "1963-01-01 00:00:00", handoffTestPicture(t, 9))
	add("Family/Letters/letter.docx", ClassDocument.Name, "application/msword", "", "", []byte("Dear Mother"))

	_, folder := fix.make(t.TempDir())
	files := readHandoffPackage(t, folder)
	checkHandoffLinks(t, files)

	if got := string(files["Folders/Family/Letters/letter.docx"]); got != "Dear Mother" {
		t.Errorf("letter isn't in its folder as it was: %q", got)
	}
	overview := string(files["Pages/folders.html"])
	for _, expected := range []string{"Family / Letters", "Family / Scans / Christmas 1962"} {
		if !strings.Contains(overview, expected) {
			t.Errorf("folder %q isn't listed", expected)
		}
	}
	page := string(files["Pages/folder-2.html"])
	nine, ten := strings.Index(page, "scan9.jpg"), strings.Index(page, "scan10.jpg")
	if nine < 0 || ten < nine {
		t.Errorf("scans are missing or not in order: scan9 at %d, scan10 at %d", nine, ten)
	}
	if strings.Contains(page, "January 1, 1962") {
		t.Error("a year is shown as if it were a day")
	}
}

func TestHandoffFrameText(t *testing.T) {
	date := func(year int, month time.Month, day int) time.Time {
		return time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	}
	for _, test := range []struct {
		from, before time.Time
		expected     string
	}{
		{date(1962, 1, 1), date(1963, 1, 1), "1962"},
		{date(1960, 1, 1), date(1970, 1, 1), "1960s"},
		{date(1943, 1, 1), date(1946, 1, 1), "1943 to 1945"},
		{date(1971, 7, 1), date(1971, 8, 1), "July 1971"},
		{date(1971, 7, 4), date(1971, 7, 5), "July 4, 1971"},
	} {
		if got := handoffFrameText(test.from, test.before); got != test.expected {
			t.Errorf("expected %q, got %q", test.expected, got)
		}
	}
}
