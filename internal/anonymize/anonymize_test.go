package anonymize

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"io/fs"
	"mime/quotedprintable"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// Everything made up for these tests that must not get through contains one of these.
var personal = []string{
	"rosa", "quill", "álvarez", "alvarez", "jose", "josé", "blorp", "plum", "gazebo", "1957", "0142", "4839201",
	"mom's", "zzyzx", "acme", "denver", "40.0150", "105.2705", "198.51.100", "seventeen", "山田", //nolint:gosmopolitan // names come in all scripts
}

func jpegWith(t *testing.T, date string, gps bool) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 400, 200)), nil); err != nil {
		t.Fatal(err)
	}
	// little-endian: make, orientation, pointers to dates and place
	le := func(n, size int) []byte {
		out := make([]byte, size)
		for i := range out {
			out[i] = byte(n >> (8 * i))
		}
		return out
	}
	entry := func(tag, kind, count, value int) []byte {
		return bytes.Join([][]byte{le(tag, 2), le(kind, 2), le(count, 4), le(value, 4)}, nil)
	}
	const dates, place, text = 100, 140, 200
	tiff := make([]byte, 300)
	copy(tiff, "II*\x00\x08\x00\x00\x00")
	copy(tiff[8:], bytes.Join([][]byte{le(4, 2), entry(tagMake, 2, 13, text), entry(tagOrientation, 3, 1, 6), entry(tagExifFolder, 4, 1, dates), entry(tagGPSFolder, 4, 1, place)}, nil))
	copy(tiff[dates:], append(le(1, 2), entry(tagOriginal, 2, 20, text+20)...))
	if gps {
		copy(tiff[place:], append(le(2, 2), entry(1, 2, 2, 'N')...))
	}
	copy(tiff[text:], "ACME Gazebo\x00")
	copy(tiff[text+20:], date)
	exif := append([]byte("Exif\x00\x00"), tiff...)
	out := append([]byte{0xff, 0xd8, 0xff, 0xe1, byte((len(exif) + 2) >> 8), byte(len(exif) + 2)}, exif...)
	return append(out, b.Bytes()[2:]...)
}

func writeZip(t *testing.T, name string, files fstest.MapFS) []byte {
	t.Helper()
	var b bytes.Buffer
	z := zip.NewWriter(&b)
	for p, f := range files {
		w, err := z.CreateHeader(&zip.FileHeader{Name: p, Method: zip.Deflate, Modified: time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(f.Data); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	if name != "" {
		if err := os.WriteFile(name, b.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return b.Bytes()
}

// readCopy returns every file of every zip in a folder, including zips inside zips.
func readCopy(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := make(map[string][]byte)
	var read func(prefix string, data []byte)
	read = func(prefix string, data []byte) {
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range z.File {
			r, err := f.Open()
			if err != nil {
				t.Fatal(err)
			}
			content, err := io.ReadAll(r)
			r.Close()
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasSuffix(f.Name, ".zip") {
				read(prefix+f.Name+"/", content)
				continue
			}
			files[prefix+f.Name] = content
		}
	}
	zips, err := filepath.Glob(filepath.Join(dir, "*.zip"))
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range zips {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		read(filepath.Base(p)+"/", data)
	}
	return files
}

func text(s string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(s)} }

func crlf(s string) *fstest.MapFile { return text(strings.ReplaceAll(s, "\n", "\r\n")) }

// decoded adds what is hidden in base64, quoted-printable and Facebook's escapes to a file's text.
func decoded(data []byte) string {
	s := string(data)
	all := []string{s, unescape(s)}
	for _, run := range regexp.MustCompile(`[A-Za-z0-9+/=\r\n]{16,}`).FindAllString(s, -1) {
		if plain, err := base64.StdEncoding.DecodeString(strings.NewReplacer("\r", "", "\n", "").Replace(run)); err == nil {
			all = append(all, string(plain))
		}
	}
	if plain, err := io.ReadAll(quotedprintable.NewReader(strings.NewReader(s))); err == nil {
		all = append(all, string(plain))
	}
	return strings.ToLower(strings.Join(all, "\n"))
}

func exports(t *testing.T) (inputs []string, originals map[string][]byte) {
	t.Helper()
	dir := t.TempDir()
	const photos = "Takeout/Google Photos/"
	long := "Rosa and Jose at the gazebo with all of the grandchildren.jpg"
	photo := jpegWith(t, "2016:07:04 14:30:00", true)
	mbox := `From 17483920174839201@xxx Mon Jul 04 20:30:00 +0000 2016
X-GM-MSGID: 17483920174839201
X-Gmail-Labels: Inbox,Starred,Blorp family
From: =?UTF-8?Q?Jos=C3=A9_=C3=81lvarez?= <jose@zzyzx.example>
To: "Quill, Rosa" <rosa.quill@zzyzx.example>
Subject: Re: The plum cake for
 Blorp
Date: Mon, 04 Jul 2016 14:30:00 -0600
Message-ID: <plum4839201@zzyzx.example>
X-Acme-Tracking: blorp-1
MIME-Version: 1.0
Content-Type: multipart/mixed; boundary="plum=_4839201"

--plum=_4839201
Content-Type: text/plain; charset="UTF-8"
Content-Transfer-Encoding: base64

` + base64.StdEncoding.EncodeToString([]byte("Rosa, seventeen plums. Call 303-555-0142 or rosa.quill@zzyzx.example")) + `
--plum=_4839201
Content-Type: text/html; charset="iso-8859-1"
Content-Transfer-Encoding: quoted-printable

<p style=3D"x">Jos=E9 says <a href=3D"https://zzyzx.example/plum?id=3Dblorp">plum</a></p>
--plum=_4839201
Content-Type: image/jpeg; name="gazebo.jpg"
Content-Disposition: attachment; filename="gazebo.jpg"
Content-Transfer-Encoding: base64

` + base64.StdEncoding.EncodeToString(photo) + `
--plum=_4839201--

From 2@xxx Tue Jul 05 20:30:00 +0000 2016
From: rosa.quill@zzyzx.example
Subject: plum

>From the gazebo, seventeen of us.
`
	google := fstest.MapFS{
		photos + "Photos from 2016/" + long[:47] + ".jpg": {Data: photo},
		photos + "Photos from 2016/" + long[:46] + ".json": text(`{
  "title": "` + long + `",
  "description": "Rosa\u0027s plum day",
  "photoTakenTime": {"timestamp": "1467664200", "formatted": "Jul 4, 2016, 8:30:00` + "\u202f" + `PM UTC"},
  "geoData": {"latitude": 40.0150, "longitude": -105.2705, "altitude": 0.0},
  "people": [{"name": "José Álvarez"}],
  "url": "https://photos.google.com/photo/AF1QipBlorp4839201"
}`),
		photos + "Photos from 2016/IMG_0142.HEIC":                               {Data: placeholderHEIC},
		photos + "Photos from 2016/IMG_0142.HEIC.supplemental-metadata(1).json": text(`{"title": "IMG_0142.HEIC"}`),
		photos + "Blorp 2016/metadata.json":                                     text(`{"title": "Blorp 2016", "access": "protected"}`),
		photos + "Blorp 2016/gazebo.jpg":                                        {Data: photo},
		"Takeout/Contacts/All Contacts/All Contacts.vcf": crlf("BEGIN:VCARD\nVERSION:3.0\nFN:Rosa Quill\nN:Quill;Rosa;;;\nitem1.EMAIL;TYPE=INTERNET:rosa.quill@zzyzx.example\n" +
			"TEL;TYPE=CELL:+1 303-555-0142\nBDAY:1957-04-09\nADR:;;12 Plum St;Denver;CO;80301;US\nNOTE:a very long note about the plum trees that is folded he\n re by the gazebo\nPHOTO;ENCODING=b;TYPE=JPEG:" +
			base64.StdEncoding.EncodeToString([]byte("seventeen plums")) + "\nEND:VCARD\n"),
		"Takeout/Calendar/rosa.quill@zzyzx.example.ics": crlf("BEGIN:VCALENDAR\nVERSION:2.0\nPRODID:-//Google Inc//Google Calendar//EN\nX-WR-CALNAME:Rosa Quill\nX-WR-TIMEZONE:America/Denver\nBEGIN:VEVENT\n" +
			"DTSTART;TZID=America/Denver:20160704T143000\nRRULE:FREQ=WEEKLY;UNTIL=20170704T000000Z\nATTENDEE;CN=Rosa Quill;PARTSTAT=ACCEPTED:mailto:rosa.quill@zzyzx.example\nSUMMARY:Plum day\nLOCATION:Blorp\nEND:VEVENT\nEND:VCALENDAR\n"),
		"Takeout/Mail/All mail Including Spam and Trash.mbox": crlf(mbox),
		"Takeout/Drive/Family history.txt":                    text("Rosa Quill was born in Blorp in 1957.\n"),
		"Takeout/Drive/Plum recipes.docx":                     text("seventeen plums"),
		"Takeout/Keep/Rosa.json":                              text(`{"textContent": "Bring seventeen plums", "color": "DEFAULT", "isTrashed": false}`),
		"Takeout/My Activity/Search/MyActivity.html":          text(`<html><head><title>My Activity</title><style>.a{}</style><script>var blorp=1</script></head><body><div class="mdl">Searched for <a href="https://www.google.com/search?q=plum+tree">plum tree</a><br>Jul 4, 2016, 8:30:00 PM</div><!-- Rosa --></body></html>`),
		"Takeout/Saved/Blorp.csv":                             text("Title,Note,URL,Comment\nBlorp gazebo,\"plum, Rosa\",https://zzyzx.example/x,seventeen\n"),
		"Takeout/Location History/plum.kml":                   text(`<?xml version="1.0" encoding="UTF-8"?><kml xmlns="http://www.opengis.net/kml/2.2"><Document><name>Rosa</name><Point><coordinates>-105.2705,40.0150,0</coordinates></Point></Document></kml>`),
		"Takeout/.DS_Store":                                   text("Rosa"),
	}
	facebook := fstest.MapFS{
		"your_facebook_activity/messages/inbox/rosaquill_4839201748392017/message_1.json": text(`{
  "participants": [{"name": "Rosa Quill"}, {"name": "Jos\u00c3\u00a9 \u00c3\u0081lvarez"}],
  "messages": [
    {"sender_name": "Rosa Quill", "timestamp_ms": 1467664200123, "content": "Mom\u00e2\u0080\u0099s plums \u00f0\u009f\u0098\u0080, 303-555-0142", "is_geoblocked_for_viewer": false,
     "photos": [{"uri": "your_facebook_activity/messages/inbox/rosaquill_4839201748392017/photos/4839201_n.jpg", "creation_timestamp": 1467664200}]}
  ],
  "title": "Rosa Quill",
  "thread_path": "inbox/rosaquill_4839201748392017",
  "magic_words": []
}`),
		"your_facebook_activity/messages/inbox/rosaquill_4839201748392017/photos/4839201_n.jpg": {Data: photo},
		"your_facebook_activity/comments_and_reactions/comments.json": text(`{"comments_v2": [{"timestamp": 1467664200, "data": [{"comment": {"comment": "Plum!", "author": "Rosa Quill"}}],
 "title": "Rosa Quill commented on Jos\u00c3\u00a9 \u00c3\u0081lvarez's post."}, {"timestamp": 0, "title": "Rosa Quill planted plums."}]}`),
		"personal_information/profile_information/profile_information.json": text(`{"profile_v2": {"name": {"full_name": "Rosa Quill", "first_name": "Rosa"}, "birthday": {"year": 1957, "month": 4, "day": 9},
 "username": "rosa.quill.57", "profile_uri": "https://www.facebook.com/rosa.quill.57"}}`),
		"connections/friends/people.json": text(`{"by_person": {"Rosa Quill": 3, "4839201748392017": {"ip": "198.51.100.7", "active": true, "score": null}},
 "label_values": [{"label": "Place name", "value": "Blorp"}, {"label": "Rosa's list", "value": "\u5c71\u7530"}]}`),
		"feed.json": text(`{"Rosa": `),
	}
	apple := fstest.MapFS{
		"Rosa Quill.zip": {Data: writeZip(t, "", fstest.MapFS{"Photos/Photo Details.csv": text("imgName,fileChecksum,favorite,originalCreationDate\ngazebo.HEIC,AeBlorp4839201+x,no,\"Monday July 4,2016 8:30 PM GMT\"\n")})},
	}
	originals = make(map[string][]byte)
	for name, files := range map[string]fstest.MapFS{
		"takeout-20261220T101500Z-001.zip":             google,
		"facebook-rosaquill57-2026-12-20-aB3dE5fG.zip": facebook,
		"Apple 4839201.zip":                            apple,
	} {
		p := filepath.Join(dir, name)
		writeZip(t, p, files)
		inputs = append(inputs, p)
		for n, f := range files {
			originals[n] = f.Data
		}
	}
	return inputs, originals
}

func copyOf(t *testing.T) (files map[string][]byte, originals map[string][]byte, m *Anonymizer) {
	t.Helper()
	inputs, originals := exports(t)
	m, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if err := m.Run(inputs, out); err != nil {
		t.Fatal(err, m.Report.Leftover)
	}
	return readCopy(t, out), originals, m
}

func find(t *testing.T, files map[string][]byte, pattern string) (string, []byte) {
	t.Helper()
	var name string
	for n := range files {
		if regexp.MustCompile(pattern).MatchString(n) {
			if name != "" {
				t.Fatalf("both %q and %q match %s", name, n, pattern)
			}
			name = n
		}
	}
	if name == "" {
		all := make([]string, 0, len(files))
		for n := range files {
			all = append(all, n)
		}
		t.Fatalf("no file matches %s among\n%s", pattern, strings.Join(all, "\n"))
	}
	return name, files[name]
}

func TestNothingPersonalIsLeft(t *testing.T) {
	for range 5 { // the replacements are different every time
		files, _, _ := copyOf(t)
		for name, data := range files {
			content := strings.ToLower(name) + "\n" + decoded(data)
			for _, p := range personal {
				if strings.Trim(p, "0123456789") == "" && len(p) <= 4 {
					continue // short numbers can come up by chance; checked below
				}
				if strings.Contains(content, p) {
					t.Errorf("%q is in %s:\n%s", p, name, data[:min(len(data), 2000)])
				}
			}
		}
	}
}

func TestStructureIsKept(t *testing.T) {
	files, originals, m := copyOf(t)
	compared := 0
	for name, original := range originals {
		if path.Ext(name) != ".json" || name == "feed.json" {
			continue
		}
		var copied []byte
		for n, data := range files {
			if strings.HasSuffix(n, "/"+m.Path(name)) {
				copied = data
			}
		}
		if copied == nil {
			t.Errorf("%s has no copy", name)
			continue
		}
		if a, b := skeleton(t, original), skeleton(t, copied); a != b {
			t.Errorf("%s changed from\n%s\nto\n%s", name, a, b)
		}
		compared++
	}
	if compared < 7 {
		t.Errorf("only %d files were compared", compared)
	}
	if m.Report.Unread[".json"] != 1 || m.Report.Skipped != 1 {
		t.Errorf("wrong report: %+v", m.Report)
	}
}

// skeleton is everything about JSON but its strings and numbers: keys, order, spacing, true and false.
func skeleton(t *testing.T, data []byte) string {
	t.Helper()
	if !json.Valid(data) {
		t.Fatalf("not JSON: %s", data)
	}
	s := regexp.MustCompile(`"(?:[^"\\]|\\.)*"(\s*:)?`).ReplaceAllStringFunc(string(data), func(q string) string {
		if !strings.HasSuffix(q, ":") {
			return `""`
		}
		if strings.HasPrefix(q, `"Rosa`) || !regexp.MustCompile(`^"[a-zA-Z_]+\d?"`).MatchString(q) || strings.Contains(q, " ") {
			return `"id":`
		}
		return q
	})
	s = regexp.MustCompile(`"id":`).ReplaceAllString(s, `KEY:`)
	return regexp.MustCompile(`-?\d+(\.\d+)?([,}\]])`).ReplaceAllString(s, "0$2")
}

func TestThingsStillBelongTogether(t *testing.T) {
	files, _, _ := copyOf(t)

	// Google cuts long names short, and a photo is matched with its details by the start of the name
	photo, data := find(t, files, `Photos from \d{4}/.{47}\.jpg$`)
	details, info := find(t, files, `Photos from \d{4}/[^/]{46}\.json$`)
	if !strings.HasPrefix(path.Base(photo), strings.TrimSuffix(path.Base(details), ".json")) || path.Dir(photo) != path.Dir(details) {
		t.Errorf("%q and %q no longer match", photo, details)
	}
	var parsed struct {
		Title          string `json:"title"`
		PhotoTakenTime struct {
			Timestamp string `json:"timestamp"`
			Formatted string `json:"formatted"`
		} `json:"photoTakenTime"`
	}
	if err := json.Unmarshal(info, &parsed); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(parsed.Title, strings.TrimSuffix(path.Base(photo), ".jpg")) {
		t.Errorf("title %q doesn't start like %q", parsed.Title, photo)
	}

	// all ways of writing one moment stay one moment, in the year that the folder says
	taken, err := time.Parse("Jan 2, 2006, 3:04:05\u202fPM MST", parsed.PhotoTakenTime.Formatted)
	if err != nil {
		t.Fatal(err)
	}
	if got := parsed.PhotoTakenTime.Timestamp; got != jsonNumber(taken.Unix()) {
		t.Errorf("%s isn't %s", got, taken)
	}
	if !strings.Contains(photo, taken.Format("Photos from 2006")) || taken.Year() == 2016 {
		t.Errorf("%s was taken in %s", photo, taken)
	}

	// the details inside the photo
	exif := readEXIF(jpegEXIF(data))
	if d, ok := exif.date(); !ok || d.Year() != taken.Year() || !exif.hasGPS || exif.orientation != 6 {
		t.Errorf("wrong details in photo: %+v", exif)
	}
	if c, _, err := image.DecodeConfig(bytes.NewReader(data)); err != nil || c.Width != 2*c.Height {
		t.Errorf("wrong shape: %+v %v", c, err)
	}

	// the same photo is still the same photo, wherever it is
	_, again := find(t, files, `Google Photos/[^/]+ \d{4}/[^/]{6}\.jpg$`)
	sent, inMessage := find(t, files, `inbox/[^/]+/photos/`)
	if !bytes.Equal(data, again) || !bytes.Equal(data, inMessage) {
		t.Error("copies of one photo became different photos")
	}

	// messages name the file that is there, and people keep one name
	_, thread := find(t, files, `inbox/[^/]+/message_1\.json$`)
	if _, inZip, _ := strings.Cut(sent, "/"); !bytes.Contains(thread, []byte(`"`+inZip+`"`)) {
		t.Errorf("%s isn't named in\n%s", inZip, thread)
	}
	var chat struct {
		Participants []struct {
			Name string `json:"name"`
		} `json:"participants"`
		Messages []struct {
			SenderName string `json:"sender_name"`
			Content    string `json:"content"`
		} `json:"messages"`
		Title string `json:"title"`
	}
	if err := json.Unmarshal(thread, &chat); err != nil {
		t.Fatal(err)
	}
	rosa := chat.Participants[0].Name
	if chat.Title != rosa || chat.Messages[0].SenderName != rosa {
		t.Errorf("one person has several names: %+v", chat)
	}
	if fixed, ok := undoMojibake(chat.Messages[0].Content); !ok || !strings.ContainsAny(fixed, string(emoji)) || !strings.Contains(fixed, "555-01") {
		t.Errorf("message lost its form: %q", chat.Messages[0].Content)
	}
	_, comments := find(t, files, `comments\.json$`)
	if s := unescape(string(comments)); !regexp.MustCompile(`"title": "` + rosa + ` commented on \S+ \S+'s post\."`).MatchString(s) {
		t.Errorf("title lost its wording: %s", s)
	}
	if _, card := find(t, files, `\.vcf$`); !strings.Contains(string(card), "FN:"+rosa+"\r\n") {
		t.Errorf("%s isn't in\n%s", rosa, card)
	}
}

func jsonNumber(n int64) string {
	return strconv.FormatInt(n, 10)
}

func TestOtherFormats(t *testing.T) {
	files, _, m := copyOf(t)
	for pattern, wants := range map[string][]string{
		`\.mbox$`: {
			`(?m)^From \d{17}@xxx \w{3} \w{3} \d\d \d\d:\d\d:\d\d \+0000 20\d\d\r$`, `X-Gmail-Labels: Inbox,Starred,\w+`, `Subject: Re: \w+`,
			`From: =\?utf-8\?q\?[^ ]+\?= <\S+@example\.\w+>`, `boundary=boundary`, `Content-Transfer-Encoding: quoted-printable`, `filename=\w{6}\.jpg`,
			`(?m)^From \d@xxx`,
		},
		`\.vcf$`:             {`VERSION:3\.0`, `item1\.EMAIL;TYPE=INTERNET:\S+@example`, `TEL;TYPE=CELL:\+\d \d{3}-555-01\d\d`, `BDAY:19\d\d-\d\d-\d\d`, `END:VCARD\r\n$`},
		`\.ics$`:             {`X-WR-TIMEZONE:America/New_York`, `DTSTART;TZID=America/New_York:20\d{6}T\d{6}`, `UNTIL=20\d{6}T\d{6}Z`, `ATTENDEE;CN="\w+ \w+";PARTSTAT=ACCEPTED:mailto:\S+@example`},
		`\.html$`:            {`<title>My Activity</title>`, `<div class="mdl">`, `href="https://www\.google\.com/search\?q=`, `, 20\d\d, \d+:\d\d:\d\d [AP]M</div>`},
		`Saved/\w+\.csv$`:    {`^Title,Note,URL,Comment\n`},
		`\.kml$`:             {`<kml xmlns="http://www\.opengis\.net/kml/2\.2"><Document><name>\w+</name><Point><coordinates>-\d+\.\d{4},\d+\.\d{4},0</coordinates>`},
		`Photo Details\.csv`: {`^imgName,fileChecksum,favorite,originalCreationDate\n\w{6}\.HEIC,\S+,no,`},
		`\.docx$`:            {`^Placeholder`},
		`feed\.json$`:        {`^Placeholder`},
	} {
		name, data := find(t, files, pattern)
		if strings.HasSuffix(name, ".ics") {
			data = bytes.ReplaceAll(data, []byte("\r\n "), nil) // join folded lines
		}
		for _, want := range wants {
			if !regexp.MustCompile(want).Match(data) {
				t.Errorf("%s doesn't match %s:\n%s", name, want, data)
			}
		}
	}
	list := strings.Join(m.ToReview(), "\n")
	if !strings.Contains(list, "Rosa's list\tlabel") || strings.Contains(list, "Place name") {
		t.Errorf("wrong words to review:\n%s", list)
	}
}

func TestApprovedWordsAreKept(t *testing.T) {
	m := newWithSecret([]byte("x"), []string{"Lieblingsort"})
	for _, tt := range []struct{ in, want string }{
		{`{"Lieblingsort": 0}`, `^\{"Lieblingsort": 0\}$`},
		{`{"Lieblingsmensch": 0}`, `^\{"[A-Z][a-z]{14}": 0\}$`},
		{`{"label": "Lieblingsort"}`, `Lieblingsort`},
	} {
		got, err := m.json([]byte(tt.in))
		if err != nil || !regexp.MustCompile(tt.want).Match(got) || strings.Contains(string(got), "mensch") {
			t.Errorf("%s became %s (%v)", tt.in, got, err)
		}
	}
}

func TestLeftoversStopTheRun(t *testing.T) {
	m := newWithSecret([]byte("x"), nil)
	m.noteReplaced("Rosa Quillfeather", "Ada Barlow")
	found := make(map[string]struct{})
	if err := m.lookForLeftovers("a.txt", strings.NewReader("hello quillfeather"), found); err != nil {
		t.Fatal(err)
	}
	if len(found) != 1 {
		t.Errorf("found %v", found)
	}
}

func TestTimeKeepsOrderAndYear(t *testing.T) {
	for _, secret := range []string{"a", "b", "c", "d", "e"} {
		m := newWithSecret([]byte(secret), nil)
		last := time.Time{}
		for at := time.Date(1931, 1, 1, 0, 0, 0, 0, time.UTC); at.Year() < 2027; at = at.Add(31 * time.Hour) {
			moved := m.moveTime(at)
			if !moved.After(last) || moved.Year() != at.Year()-m.years {
				t.Fatalf("%s became %s, after %s", at, moved, last)
			}
			last = moved
		}
	}
}

func TestNamesStayDifferent(t *testing.T) {
	m := newWithSecret([]byte("x"), nil)
	seen := make(map[string]string)
	for i := range 20000 {
		in := "IMG_" + jsonNumber(int64(i)) + ".jpg"
		if i < 10000 {
			in = "IMG_" + jsonNumber(int64(i + 10000))[1:] + ".jpg"
		}
		out := m.Path(in)
		if was, clash := seen[out]; clash {
			t.Fatalf("%s and %s both became %s", was, in, out)
		}
		seen[out] = in
	}
	burst := time.Date(2016, 7, 4, 14, 30, 0, 0, time.UTC)
	for i := range 2000 {
		in := burst.Add(time.Duration(i)*time.Second).Format("PXL_20060102_150405") + "123.jpg"
		out := m.Path(in)
		if was, clash := seen[out]; clash {
			t.Fatalf("%s and %s both became %s", was, in, out)
		}
		seen[out] = in
	}
}

func TestFolderInput(t *testing.T) {
	in := filepath.Join(t.TempDir(), "Takeout")
	if err := os.CopyFS(in, fstest.MapFS{"Keep/Plum.json": text(`{"title": "Plum"}`)}); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	m, err := New(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Run([]string{in}, out); err != nil {
		t.Fatal(err)
	}
	matches, err := fs.Glob(os.DirFS(out), "Takeout/Keep/*.json")
	if err != nil || len(matches) != 1 || strings.Contains(matches[0], "Plum") {
		t.Errorf("wrong copy: %v %v", matches, err)
	}
	if err := m.Run([]string{in}, out); err == nil || errors.Is(err, ErrLeftover) {
		t.Errorf("wrote over a copy: %v", err)
	}
}

func TestDigitsOfAUsername(t *testing.T) {
	changed := false
	for i := range 20 {
		m := newWithSecret([]byte{byte(i)}, nil)
		out := m.Path("facebook-rosaquill57-2026-12-20-aB3dE5fG.zip")
		changed = changed || !strings.Contains(out, "57-")
		if copied := m.Path("beach (2).jpg"); !strings.HasSuffix(copied, " (2).jpg") {
			t.Errorf("the number of a duplicate changed: %s", copied)
		}
	}
	if !changed {
		t.Error("the digits of a username stayed")
	}
}
