package anonymize

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

var knownExtensions = map[string]kind{
	".json": kindJSON, ".html": kindHTML, ".htm": kindHTML, ".xml": kindXML, ".kml": kindXML, ".gpx": kindXML, ".tcx": kindXML,
	".csv": kindCSV, ".tsv": kindCSV, ".vcf": kindCard, ".ics": kindCard, ".mbox": kindMbox, ".eml": kindMail, ".txt": kindText,
	".zip": kindZip,
	".jpg": kindMedia, ".jpeg": kindMedia, ".png": kindMedia, ".gif": kindMedia, ".heic": kindMedia, ".heif": kindMedia,
	".mp4": kindMedia, ".mov": kindMedia, ".m4v": kindMedia,
	".webp": kindOther, ".tif": kindOther, ".tiff": kindOther, ".bmp": kindOther, ".dng": kindOther, ".cr2": kindOther, ".nef": kindOther,
	".avi": kindOther, ".mkv": kindOther, ".webm": kindOther, ".3gp": kindOther, ".mpg": kindOther, ".mts": kindOther, ".mp": kindOther,
	".mp3": kindOther, ".m4a": kindOther, ".aac": kindOther, ".wav": kindOther, ".ogg": kindOther, ".opus": kindOther, ".aiff": kindOther,
	".pdf": kindOther, ".doc": kindOther, ".docx": kindOther, ".xls": kindOther, ".xlsx": kindOther, ".ppt": kindOther, ".pptx": kindOther,
	".pages": kindOther, ".numbers": kindOther, ".key": kindOther, ".rtf": kindOther, ".odt": kindOther, ".epub": kindOther,
	".js": kindOther, ".css": kindOther, ".svg": kindOther, ".ico": kindOther, ".plist": kindOther, ".db": kindOther, ".sqlite": kindOther,
	".aae": kindOther, ".xmp": kindOther, ".log": kindOther, ".md": kindOther, ".bin": kindOther, ".gz": kindOther, ".tgz": kindOther,
}

func knownExtension(s string) bool {
	_, ok := knownExtensions[strings.ToLower(path.Ext(s))]
	return ok && len(s) > len(path.Ext(s))
}

var (
	// folders in which people, not platforms, choose the names of what is directly inside...
	namedByOwner = regexp.MustCompile(`(?i)(^|/)(google (photos|foto|fotos)|inbox|archived_threads|filtered_threads|message_requests|` +
		`e2ee_cutover|posts/media|playlists|calendar|calendars|your_group_messages)$`)
	// ...or anywhere below
	ownedByOwner = regexp.MustCompile(`(?i)(^|/)(drive|keep|icloud drive|my drive|notes|notes_shared|google chat|voice)(/|$)`)

	exportPrefix  = regexp.MustCompile(`(?i)^(facebook|instagram|takeout|meta)-`)
	yearFolder    = regexp.MustCompile(`^(Photos from )((?:19|20)\d\d)$`)
	fixedNames    = regexp.MustCompile(`(?i)^(archive|trash|bin|locked folder|failed videos|untitled(\(\d+\))?|metadata(\(\d+\))?|\d{1,3}|messages?_\d+|your_posts|videos|album|stickers_used)$`)
	cameraName    = regexp.MustCompile(`^(IMG|DSC|DSCN|DSCF|PXL|VID|MVIMG|MOV|PANO|BURST|COVER|Screenshot|WhatsApp|WA|n|o|edited|COLLAGE|ANIMATION|EFFECTS|MP|HEVC|HDR|NIGHT|PORTRAIT)$`)
	sidecarSuffix = regexp.MustCompile(`^(.+?)(\.[a-z-]*)?(\(\d+\))?$`)

	namePart = regexp.MustCompile(`(?:19|20)\d{6}[_-]\d{6}(?:\d{3})?|(?:19|20)\d\d[-_.](?:0[1-9]|1[0-2])[-_.](?:0[1-9]|[12]\d|3[01])|` +
		`(?:19|20)\d\d(?:0[1-9]|1[0-2])(?:0[1-9]|[12]\d|3[01])T\d{6}Z|\d+|[\p{L}\p{M}]+`)
)

const sidecarName = ".supplemental-metadata"

// Path replaces the name of a file in an export, or a reference to one. Both come out the same.
func (m *Anonymizer) Path(p string) string {
	if out, ok := m.pathCache[p]; ok {
		return out
	}
	parts := strings.Split(p, "/")
	out := make([]string, len(parts))
	for i, part := range parts {
		out[i] = m.segment(strings.Join(parts[:i], "/"), part, i == len(parts)-1)
		if part != "" && !m.collecting && m.settingUp {
			m.segments[part] = out[i]
		}
	}
	result := strings.Join(out, "/")
	m.pathCache[p] = result
	return result
}

func (m *Anonymizer) segment(parent, name string, last bool) string {
	if name == "" || name == "." || name == ".." {
		return name
	}
	if y := yearFolder.FindStringSubmatch(name); y != nil {
		return y[1] + m.token(y[2])
	}
	stem, ext := name, ""
	if last {
		ext = path.Ext(name)
		if _, ok := knownExtensions[strings.ToLower(ext)]; ok {
			stem = strings.TrimSuffix(name, ext)
		} else {
			ext = ""
		}
	}
	owners := namedByOwner.MatchString(parent) || ownedByOwner.MatchString(parent)
	if fixedNames.MatchString(stem) {
		return name
	}
	fileKind := knownExtensions[strings.ToLower(ext)]
	if strings.EqualFold(ext, ".json") {
		// Google cuts the names of these files short, anywhere: "cabin.jpg.supplemental-meta(1).json"
		if s := sidecarSuffix.FindStringSubmatch(stem); s != nil {
			if s[2] != "" && strings.HasPrefix(sidecarName, s[2]) {
				return m.segment(parent, s[1], true) + s[2] + s[3] + ext
			}
			if knownExtension(s[1] + s[2]) {
				return m.segment(parent, s[1]+s[2], true) + s[3] + ext
			}
		}
	}
	if fileKind != kindMedia && fileKind != kindOther && !owners && m.structural(stem) {
		return name
	}
	prefix := exportPrefix.FindString(stem)
	return prefix + m.token(stem[len(prefix):]) + ext
}

// token replaces each letter and digit of a name and keeps its length. A name that was cut short still
// starts like the full one, which importers rely on to match Google's photos with their details.
func (m *Anonymizer) token(s string) string {
	var out strings.Builder
	at, afterWord := 0, false
	for _, found := range namePart.FindAllStringIndex(s, -1) {
		out.WriteString(s[at:found[0]])
		afterWord = afterWord && at == found[0]
		part := s[found[0]:found[1]]
		at = found[1]
		switch isNumber := part[0] >= '0' && part[0] <= '9'; {
		case isNumber && afterWord && len(part) <= maxKeptDigits:
			// such as a year of birth in a username
			out.WriteString(m.wordDigits(part))
		case isNumber:
			out.WriteString(m.numberInName(part))
		case cameraName.MatchString(part):
			out.WriteString(part)
		default:
			out.WriteString(m.letters(part))
			afterWord = true
			continue
		}
		afterWord = false
	}
	out.WriteString(s[at:])
	return out.String()
}

// wordDigits replaces digits one at a time, so that a name that was cut short still starts like the full one.
func (m *Anonymizer) wordDigits(s string) string {
	out := []byte(s)
	for i := range out {
		out[i] = '0' + byte(m.shuffled("digit/"+s[:i], 10)[s[i]-'0']) //nolint:mnd,gosec
	}
	return string(out)
}

func (m *Anonymizer) letters(s string) string {
	var out strings.Builder
	prefix := make([]byte, 0, len(s))
	for _, r := range s {
		lower := unicode.ToLower(r)
		var swapped rune
		switch {
		case lower >= 'a' && lower <= 'z':
			swapped = 'a' + rune(m.shuffled("letter/"+string(prefix), 26)[lower-'a']) //nolint:mnd,gosec
		case unicode.IsMark(r):
			swapped = r
		case lower >= 0xe0 && lower <= 0xfe && lower != 0xf7:
			accented := []rune("àáâãäåæçèéêëìíîïðñòóôõöøùúûüýþ")
			swapped = pick(m.stream("accent/"+string(prefix), string(lower)), accented)
		default:
			swapped = lower
			if letters := scriptOf(string(r)); letters != nil {
				swapped = pick(m.stream("script/"+string(prefix), string(lower)), letters)
			} else if unicode.IsLetter(r) {
				swapped = 'x'
			}
		}
		if unicode.IsUpper(r) {
			swapped = unicode.ToUpper(swapped)
		}
		out.WriteRune(swapped)
		prefix = append(prefix, string(lower)...)
	}
	return out.String()
}

// shuffled is a secret order of the numbers up to n, so that different letters never become the same one.
func (m *Anonymizer) shuffled(kind string, n int) []int {
	if order, ok := m.orders[kind]; ok {
		return order
	}
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	r := m.stream("order", kind)
	for i := n - 1; i > 0; i-- {
		j := r.intn(i + 1)
		order[i], order[j] = order[j], order[i]
	}
	const mostRemembered = 100_000
	if len(m.orders) < mostRemembered {
		m.orders[kind] = order
	}
	return order
}

func (m *Anonymizer) numberInName(s string) string {
	switch {
	case strings.HasSuffix(s, "Z"):
		if t, ok := m.date(s); ok {
			return t
		}
	case strings.ContainsAny(s, "_-."):
		digits := strings.Map(func(r rune) rune {
			if unicode.IsDigit(r) {
				return r
			}
			return -1
		}, s)
		layout := "20060102150405"[:min(len(digits), 14)] //nolint:mnd
		t, err := time.Parse(layout, digits[:len(layout)])
		if err != nil {
			return randomDigits(s, m.stream("digits", s))
		}
		moved := m.moment(t, layout) + digits[len(layout):]
		out := []byte(s)
		at := 0
		for i, c := range out {
			if c >= '0' && c <= '9' {
				out[i] = moved[at]
				at++
			}
		}
		return string(out)
	case len(s) <= maxKeptDigits:
		return s
	case basicDate.MatchString(s):
		if t, err := time.Parse("20060102", s); err == nil {
			return m.moment(t, "20060102")
		}
	}
	n, _ := strconv.Atoi(s)
	const firstYear, lastYear = 1900, 2099
	const yearMonth = 6
	if len(s) == 4 && n >= firstYear && n <= lastYear {
		if n -= m.years; n < firstYear {
			n += lastYear - firstYear + 1
		}
		return strconv.Itoa(n)
	}
	if t, err := time.Parse("200601", s); len(s) == yearMonth && err == nil && t.Year() >= firstYear && t.Year() <= lastYear {
		return m.moveTime(t.AddDate(0, 0, 14)).Format("200601") //nolint:mnd // from the middle of the month
	}
	const mostShuffled = 6
	if len(s) > mostShuffled {
		return m.unique("number", s, func(r *stream) string { return randomDigits(s, r) })
	}
	// camera numbers fill up most of the numbers there are, so swap them around instead of drawing new ones
	numbers := 1
	for range s {
		numbers *= 10
	}
	if len(s) == 4 { //nolint:mnd // leave out the years
		const years = lastYear - firstYear + 1
		if n > lastYear {
			n -= years
		}
		if n = m.shuffled("number/"+strconv.Itoa(len(s)), numbers-years)[n]; n >= firstYear {
			n += years
		}
	} else {
		n = m.shuffled("number/"+strconv.Itoa(len(s)), numbers)[n]
	}
	return fmt.Sprintf("%0*d", len(s), n)
}

// moment replaces a date in a name. Photos taken a second apart must not end up with the same name.
func (m *Anonymizer) moment(t time.Time, layout string) string {
	step := time.Second
	if len(layout) == len("20060102") {
		step = 24 * time.Hour //nolint:mnd
	}
	in := t.Format(layout)
	if out, ok := m.assigned["moment"][in]; ok {
		return out
	}
	if m.assigned["moment"] == nil {
		m.assigned["moment"], m.taken["moment"] = make(map[string]string), make(map[string]struct{})
	}
	moved := m.moveTime(t)
	for {
		if _, clash := m.taken["moment"][moved.Format(layout)]; !clash {
			break
		}
		moved = moved.Add(step)
	}
	out := moved.Format(layout)
	m.assigned["moment"][in] = out
	m.taken["moment"][out] = struct{}{}
	return out
}

// skipFile reports whether a file is left by the computer and not part of the export.
func skipFile(p string) bool {
	parts := strings.Split(p, "/")
	base := parts[len(parts)-1]
	return slices.Contains(parts, "__MACOSX") || base == ".DS_Store" || strings.HasPrefix(base, "._")
}
