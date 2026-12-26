package anonymize

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// stream is an endless supply of numbers that depend only on the secret and on what is being replaced,
// so that the same value is always replaced the same way within a run and can't be worked back without the secret.
type stream struct {
	seed  []byte
	block uint32
	buf   []byte
}

func (m *Anonymizer) stream(kind, s string) *stream {
	h := hmac.New(sha256.New, m.secret)
	h.Write([]byte(kind))
	h.Write([]byte{0})
	h.Write([]byte(s))
	return &stream{seed: h.Sum(nil)}
}

func (s *stream) uint32() uint32 {
	const size = 4
	if len(s.buf) < size {
		block := sha256.Sum256(binary.BigEndian.AppendUint32(s.seed[:len(s.seed):len(s.seed)], s.block))
		s.buf = block[:]
		s.block++
	}
	v := binary.BigEndian.Uint32(s.buf)
	s.buf = s.buf[size:]
	return v
}

func (s *stream) intn(n int) int {
	return int(uint64(s.uint32()) * uint64(n) >> 32) //nolint:gosec,mnd // n is small and positive
}

func (s *stream) float() float64 { return float64(s.uint32()) / (1 << 32) } //nolint:mnd

func pick[T any](s *stream, options []T) T { return options[s.intn(len(options))] }

// unique makes sure that different inputs of a kind get different outputs, by trying again on a clash.
func (m *Anonymizer) unique(kind, in string, generate func(*stream) string) string {
	if out, ok := m.assigned[kind][in]; ok {
		return out
	}
	if m.assigned[kind] == nil {
		m.assigned[kind] = make(map[string]string)
		m.taken[kind] = make(map[string]struct{})
	}
	const attempts = 200
	var out string
	for i := range attempts {
		out = generate(m.stream(kind, strconv.Itoa(i)+"/"+in))
		_, clash := m.taken[kind][out]
		_, isReal := m.nameWords[strings.ToLower(out)]
		if !clash && !isReal {
			break
		}
	}
	m.taken[kind][out] = struct{}{}
	m.assigned[kind][in] = out
	return out
}

// normalizeKey turns "Full Name", "fullName" and "full_name" into the same thing.
func normalizeKey(key string) string { return strings.Join(splitWords(key), "_") }

var (
	// keys whose values name a person, page, group, album or place
	nameKeys = regexp.MustCompile(`^(.*_)?(name|names|author|actor|sender|receiver|recipient|participants|from|to|owner|creator|` +
		`poker|pokee|seller|attendee|organizer|nickname|display_name|partner|blocked_people|creator_name|value_name)$`)
	// ...except these, which name something else
	notNameKeys = regexp.MustCompile(`(file|device|app|calendar|host|domain|user)_name$|^username$`)
	// keys whose values are chosen from a short list by the platform, and matter when reading an export
	enumKeys = regexp.MustCompile(`^(label|type|.*_type|kind|access|color|role|mode|format|status|state|source|action|` +
		`activity|category|reaction|visibility|header|product|products|title_label|unit|mime_type|media_type|method|class)$`)
	titleKeys = regexp.MustCompile(`^(title|header|subtitle|summary|description)$`)
	pathKeys  = regexp.MustCompile(`(^|_)(uri|path|filename|file_name|file)$`)
	latKeys   = regexp.MustCompile(`(^|_)(lat|latitude)(_e_7)?$`)
	lonKeys   = regexp.MustCompile(`(^|_)(lng|lon|long|longitude)(_e_7)?$`)
	timeKeys  = regexp.MustCompile(`(time|timestamp|date)(_value|_ms|_usec|_s|_sec|_seconds|_millis)?$`)
	// numbers that say how something is laid out, and nothing about a person
	layoutKeys = regexp.MustCompile(`(^|_)(orientation|width|height|version|schema|mode|index|contact_type|rotation|threshold.*)$`)

	urlPattern      = regexp.MustCompile(`(?i)\b(?:https?|ftp|content|geo)://[^\s<>"']+`)
	emailPattern    = regexp.MustCompile(`[\p{L}\p{N}._%+'-]+@[\p{L}\p{N}-]+(?:\.[\p{L}\p{N}-]+)+`)
	ipv4Pattern     = regexp.MustCompile(`^\d{1,3}(\.\d{1,3}){3}$`)
	ipv6Pattern     = regexp.MustCompile(`^[0-9a-fA-F]{0,4}(:[0-9a-fA-F]{0,4}){2,7}$`)
	timezonePattern = regexp.MustCompile(`^(Africa|America|Antarctica|Arctic|Asia|Atlantic|Australia|Europe|Indian|Pacific|US)/[A-Za-z_/+-]+$`)
	coordsPattern   = regexp.MustCompile(`^(\(?(?:geo:)?)(-?\d{1,3}\.\d+)(°?)(\s*,\s*)(-?\d{1,3}\.\d+)(°?\)?)$`)
	constantPattern = regexp.MustCompile(`^[A-Z][A-Z0-9]*(_[A-Z0-9]+)+$`)
	integerPattern  = regexp.MustCompile(`^-?\d+$`)
	decimalPattern  = regexp.MustCompile(`^-?\d+\.\d+$`)
	mimePattern     = regexp.MustCompile(`^(application|audio|image|text|video|multipart|message)/[a-z0-9.+-]+$`)
	idPattern       = regexp.MustCompile(`^[A-Za-z0-9_\-:.=+/]{8,}$`)
	phoneInText     = regexp.MustCompile(`\+?\(?\d[\d(). -]{8,}\d`)
	phonePattern    = regexp.MustCompile(`^\+?[\d\s().-]{7,}$`)
)

// noDataNotice is what Facebook writes in place of a section with nothing in it.
const noDataNotice = "You have no data in this section"

const examplePlace = "America/New_York"

// text replaces a string found under a key. Unless it is recognized as part of how the export is built, nothing of it is left.
func (m *Anonymizer) value(key string, parents []string, s string) string {
	if strings.TrimSpace(s) == "" || s == noDataNotice {
		return s
	}
	// Facebook and Instagram write each byte of UTF-8 as if it were a character of its own
	if fixed, ok := undoMojibake(s); ok {
		return redoMojibake(m.value(key, parents, fixed))
	}
	key = normalizeKey(key)

	if _, ok := m.approved[s]; ok {
		return s
	}
	if enumKeys.MatchString(key) || constantPattern.MatchString(s) {
		if m.structural(s) || mimePattern.MatchString(s) {
			return s
		}
		if key == "label" {
			m.review("label", s)
		}
	}
	switch strings.ToLower(s) {
	case "true", "false", "yes", "no":
		return s
	}

	out := m.replace(key, parents, s)
	m.noteReplaced(s, out)
	return out
}

func (m *Anonymizer) replace(key string, parents []string, s string) string {
	if integerPattern.MatchString(s) || decimalPattern.MatchString(s) {
		return m.number(key, parents, s)
	}
	if t, ok := m.date(s); ok {
		return t
	}
	if loc := urlPattern.FindStringIndex(s); loc != nil && loc[0] == 0 && loc[1] == len(s) {
		return m.url(s)
	}
	if loc := emailPattern.FindStringIndex(s); loc != nil && loc[0] == 0 && loc[1] == len(s) {
		return m.email(s)
	}
	if ipv4Pattern.MatchString(s) || ipv6Pattern.MatchString(s) {
		return m.ip(s)
	}
	if timezonePattern.MatchString(s) {
		return examplePlace
	}
	if c := coordsPattern.FindStringSubmatch(s); c != nil {
		return c[1] + m.coordinate(c[2], maxLatitude) + c[3] + c[4] + m.coordinate(c[5], maxLongitude) + c[6]
	}
	// a file or folder of this export, under the name it has in the copy
	if out, ok := m.segments[s]; ok {
		return out
	}
	if pathKeys.MatchString(key) || knownExtension(s) && !strings.ContainsAny(s, "\n") {
		return m.Path(s)
	}
	if phonePattern.MatchString(s) {
		return m.digits(s)
	}
	if titleKeys.MatchString(key) {
		if out, ok := m.sentence(s); ok {
			return out
		}
	}
	if _, known := m.names[s]; known || (nameKeys.MatchString(key) && !notNameKeys.MatchString(key)) {
		return m.name(s)
	}
	if idPattern.MatchString(s) && strings.ContainsAny(s, "0123456789") {
		return m.id(s)
	}
	return m.words(s)
}

// sentence handles titles such as "Rosa Ellis commented on José Álvarez's post.", which importers read.
// It replaces the names, and gives up if anything is left that isn't an export's own wording.
func (m *Anonymizer) sentence(s string) (string, bool) {
	const maxNameWords = 8
	var kept, out strings.Builder
	found := false
	rest := s
	for rest != "" {
		matched := false
		if atWordStart(s, len(s)-len(rest)) {
			for end := nthWordEnd(rest, maxNameWords); end > 0; end = previousWordEnd(rest, end) {
				if _, ok := m.names[rest[:end]]; ok {
					out.WriteString(m.name(rest[:end]))
					kept.WriteString(" ")
					rest = rest[end:]
					matched, found = true, true
					break
				}
			}
		}
		if !matched {
			_, size := utf8.DecodeRuneInString(rest)
			kept.WriteString(rest[:size])
			out.WriteString(rest[:size])
			rest = rest[size:]
		}
	}
	return out.String(), found && m.structural(kept.String()) && len(splitWords(kept.String())) > 0
}

func isWordRune(r rune) bool {
	const emojiStyle = '\ufe0f' // counts as a mark, but follows emoji
	return unicode.IsLetter(r) || unicode.IsDigit(r) || (unicode.IsMark(r) && r != emojiStyle)
}

func atWordStart(s string, i int) bool {
	before, _ := utf8.DecodeLastRuneInString(s[:i])
	at, _ := utf8.DecodeRuneInString(s[i:])
	return isWordRune(at) && (i == 0 || !isWordRune(before))
}

func nthWordEnd(s string, n int) int {
	inWord, words := false, 0
	for i, r := range s {
		if isWordRune(r) {
			inWord = true
		} else if inWord {
			inWord = false
			if words++; words == n {
				return i
			}
		}
	}
	return len(s)
}

func previousWordEnd(s string, end int) int {
	s = strings.TrimRightFunc(s[:end], func(r rune) bool { return !isWordRune(r) })
	if len(s) < end {
		return len(s)
	}
	return len(strings.TrimRightFunc(strings.TrimRightFunc(s, isWordRune), func(r rune) bool { return !isWordRune(r) }))
}

// name replaces a name word by word, so that someone's first name alone still matches their full name.
func (m *Anonymizer) name(s string) string {
	first := true
	return replaceWords(s, func(word string) string {
		lower := strings.ToLower(word)
		if len(word) == 1 || (lower == "s" && !first) {
			if len(word) == 1 && lower != "s" {
				return string("ABCDEFGHIJKLMNOPQRSTUVWXYZ"[m.stream("initial", lower).intn(26)]) //nolint:mnd
			}
			return word
		}
		if unicode.IsDigit(rune(word[0])) {
			return m.digits(word)
		}
		list := lastNames
		if first {
			list = firstNames
		}
		first = false
		if !isASCII(word) {
			if letters := scriptOf(word); letters != nil {
				return m.otherScript(word, letters)
			}
			list = accentedNames
		}
		out := m.unique("name", lower, func(r *stream) string {
			if len(m.taken["name"]) > (len(firstNames)+len(lastNames))/2 { // running out, so build new ones
				return pick(r, firstNames) + strings.ToLower(pick(r, lastNames))
			}
			return pick(r, list)
		})
		return matchCase(word, out)
	})
}

// words replaces running text. How long it was, and which words repeat, is mostly lost.
func (m *Anonymizer) words(s string) string {
	const maxWords = 60
	r := m.stream("text", s)
	var out strings.Builder
	last := 0
	// links, addresses and phone numbers inside the text stay what they are
	inText := []struct {
		pattern *regexp.Regexp
		replace func(string) string
	}{{urlPattern, m.url}, {emailPattern, m.email}, {phoneInText, m.digits}}
	for last < len(s) {
		var next []int
		var replace func(string) string
		for _, kind := range inText {
			if at := kind.pattern.FindStringIndex(s[last:]); at != nil && (next == nil || at[0] < next[0]) {
				next, replace = at, kind.replace
			}
		}
		if next == nil {
			break
		}
		out.WriteString(fillerFor(s[last:last+next[0]], r, maxWords))
		out.WriteString(replace(s[last+next[0] : last+next[1]]))
		last += next[1]
	}
	out.WriteString(fillerFor(s[last:], r, maxWords))
	return out.String()
}

func fillerFor(s string, r *stream, maxWords int) string {
	count, inEmoji := 0, false
	out := replaceWords(s, func(word string) string {
		if count++; count > maxWords {
			return ""
		}
		if unicode.IsDigit([]rune(word)[0]) {
			return randomDigits(word, r)
		}
		if isASCII(word) {
			return matchCase(word, pick(r, filler))
		}
		if letters := scriptOf(word); letters != nil {
			return randomFrom(word, letters, r)
		}
		return matchCase(word, pick(r, accentedFiller))
	})
	var clean strings.Builder
	for _, c := range out {
		joins := c == '\u200d' || c == '\ufe0f' || (c >= 0x1f3fb && c <= 0x1f3ff)
		if c >= 0x1f000 || unicode.Is(unicode.So, c) || joins {
			if !inEmoji && !joins {
				clean.WriteRune(pick(r, emoji))
			}
			inEmoji = true
			continue
		}
		inEmoji = false
		clean.WriteRune(c)
	}
	if count > maxWords {
		return strings.TrimSpace(strings.Join(strings.Fields(clean.String())[:maxWords], " "))
	}
	return clean.String()
}

func replaceWords(s string, swap func(string) string) string {
	var out strings.Builder
	start := -1
	for i, r := range s {
		if isWordRune(r) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			out.WriteString(swap(s[start:i]))
			start = -1
		}
		out.WriteRune(r)
	}
	if start >= 0 {
		out.WriteString(swap(s[start:]))
	}
	return out.String()
}

func scriptOf(word string) []rune {
	for _, r := range word {
		for _, script := range otherScripts {
			if unicode.Is(script.table, r) {
				return script.letters
			}
		}
	}
	return nil
}

func (m *Anonymizer) otherScript(word string, letters []rune) string {
	return randomFrom(word, letters, m.stream("script", word))
}

func randomFrom(word string, letters []rune, r *stream) string {
	var out strings.Builder
	for range utf8.RuneCountInString(word) {
		out.WriteRune(pick(r, letters))
	}
	return out.String()
}

func matchCase(like, word string) string {
	switch {
	case utf8.RuneCountInString(like) > 1 && strings.ToUpper(like) == like:
		return strings.ToUpper(word)
	case strings.ToLower(like) == like:
		return strings.ToLower(word)
	default:
		first, size := utf8.DecodeRuneInString(word)
		return string(unicode.ToUpper(first)) + word[size:]
	}
}

func randomDigits(s string, r *stream) string {
	out := []byte(s)
	first := true
	for i, c := range out {
		if c < '0' || c > '9' {
			continue
		}
		if first && c != '0' {
			out[i] = byte('1' + r.intn(9)) //nolint:mnd,gosec // stays a digit
		} else if !first {
			out[i] = byte('0' + r.intn(10)) //nolint:mnd,gosec // stays a digit
		}
		first = false
	}
	return string(out)
}

// digits replaces each digit. Phone numbers get 555-01xx, which is set aside for made-up ones.
func (m *Anonymizer) digits(s string) string {
	out := []byte(randomDigits(s, m.stream("digits", s)))
	if phonePattern.MatchString(s) {
		const fictional = "55501"
		var at []int
		for i, c := range out {
			if c >= '0' && c <= '9' {
				at = append(at, i)
			}
		}
		if const10 := 10; len(at) >= const10 {
			for i, c := range []byte(fictional) {
				out[at[len(at)-7+i]] = c
			}
		}
	}
	return string(out)
}

// id replaces something that only identifies, such as "AF1QipM3x_z9", keeping its length and make-up.
func (m *Anonymizer) id(s string) string {
	return m.unique("id", s, func(r *stream) string {
		hex := regexpHex.MatchString(s)
		out := []byte(randomDigits(s, r))
		for i, c := range []byte(s) {
			switch {
			case c >= 'a' && c <= 'z' && hex:
				out[i] = "abcdef"[r.intn(6)] //nolint:mnd
			case c >= 'A' && c <= 'Z' && hex:
				out[i] = "ABCDEF"[r.intn(6)] //nolint:mnd
			case c >= 'a' && c <= 'z':
				out[i] = byte('a' + r.intn(26)) //nolint:mnd,gosec // stays a letter
			case c >= 'A' && c <= 'Z':
				out[i] = byte('A' + r.intn(26)) //nolint:mnd,gosec // stays a letter
			}
		}
		return string(out)
	})
}

var regexpHex = regexp.MustCompile(`^([0-9a-f:-]+|[0-9A-F:-]+)$`)

func (m *Anonymizer) email(s string) string {
	local, _, _ := strings.Cut(s, "@")
	return m.unique("email", strings.ToLower(s), func(r *stream) string {
		name := strings.ToLower(pick(r, firstNames) + "." + pick(r, lastNames))
		if strings.ContainsAny(local, "0123456789") || len(m.taken["email"]) > len(firstNames) {
			name += strconv.Itoa(r.intn(9000) + 1000) //nolint:mnd
		}
		return name + "@" + pick(r, []string{"example.com", "example.org", "example.net"})
	})
}

func (m *Anonymizer) ip(s string) string {
	r := m.stream("ip", s)
	if strings.Contains(s, ":") {
		return fmt.Sprintf("2001:db8::%x:%x", r.intn(1<<16), r.intn(1<<16)) //nolint:mnd
	}
	const hosts = 254
	return fmt.Sprintf("203.0.113.%d", 1+r.intn(hosts))
}

// platformHosts are kept in links, since importers tell links apart by them.
var platformHosts = regexp.MustCompile(`^((www|m|photos|maps|mail|drive|music|lh3|contacts|plus|keep|docs|play|news|calendar)\.)?` +
	`(facebook|google|googleusercontent|instagram|youtube|icloud|apple|messenger|threads)\.(com|net)$`)

func (m *Anonymizer) url(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return "https://example.com/" + m.token(s)
	}
	host := strings.ToLower(u.Hostname())
	if !platformHosts.MatchString(host) {
		host = m.unique("host", host, func(r *stream) string {
			return pick(r, filler) + pick(r, filler) + ".example.com"
		})
	}
	var out strings.Builder
	out.WriteString(u.Scheme + "://" + host)
	for i, seg := range strings.Split(u.Path, "/") {
		if i > 0 {
			out.WriteString("/")
		}
		if seg != "" {
			out.WriteString(url.PathEscape(m.linkPart(seg)))
		}
	}
	if u.RawQuery != "" {
		sep := "?"
		for pair := range strings.SplitSeq(u.RawQuery, "&") {
			k, v, hasValue := strings.Cut(pair, "=")
			out.WriteString(sep + url.QueryEscape(m.linkPart(k)))
			if v, err := url.QueryUnescape(v); hasValue && err == nil {
				out.WriteString("=" + url.QueryEscape(m.token(v)))
			}
			sep = "&"
		}
	}
	return out.String()
}

func (m *Anonymizer) linkPart(s string) string {
	if m.structural(s) {
		return s
	}
	return m.token(s)
}

const (
	maxLatitude  = 90
	maxLongitude = 180
)

func (m *Anonymizer) coordinate(s string, limit int) string {
	if strings.Trim(s, "-0.") == "" {
		return s // no place recorded
	}
	r := m.stream("coordinate", s)
	decimals := 0
	if i := strings.IndexByte(s, '.'); i >= 0 {
		decimals = len(s) - i - 1
	}
	sign := 1.0
	if strings.HasPrefix(s, "-") {
		sign = -1
	}
	const margin = 0.6 // stay away from the poles
	return strconv.FormatFloat(sign*(1+r.float()*float64(limit)*margin), 'f', decimals, 64)
}

const (
	secondsFrom, secondsTo = 5e8, 4e9 // 1985 to 2096
	milli, micro, nano     = 1e3, 1e6, 1e9
)

// number replaces a number, given as it is written in the export.
func (m *Anonymizer) number(key string, parents []string, s string) string {
	key = normalizeKey(key)
	if strings.Trim(s, "-0.") == "" || layoutKeys.MatchString(key) {
		return s // zero usually means "not set"
	}
	if latKeys.MatchString(key) || lonKeys.MatchString(key) {
		limit := maxLatitude
		if lonKeys.MatchString(key) {
			limit = maxLongitude
		}
		if strings.HasSuffix(key, "_e_7") {
			return strings.Replace(m.coordinate(e7(s), limit), ".", "", 1)
		}
		return m.coordinate(s, limit)
	}
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		switch key {
		case "year":
			y := int(n) - m.years
			if len(parents) > 0 && strings.Contains(parents[len(parents)-1], "birth") {
				y -= m.stream("birth", s).intn(5) - 2 //nolint:mnd
			}
			return strconv.Itoa(y)
		case "month":
			return strconv.Itoa(1 + m.stream("month", s).intn(12)) //nolint:mnd
		case "day":
			return strconv.Itoa(1 + m.stream("day", s).intn(28)) //nolint:mnd
		}
		for _, unit := range []float64{1, milli, micro, nano} {
			if v := math.Abs(float64(n)); v >= secondsFrom*unit && v < secondsTo*unit || (unit == 1 && v < secondsFrom && timeKeys.MatchString(key)) {
				per := int64(unit)
				t := time.Unix(n/per, n%per*int64(nano/unit)).UTC()
				moved := m.moveTime(t)
				return strconv.FormatInt(moved.Unix()*per+int64(moved.Nanosecond())/int64(nano/unit), 10)
			}
		}
	}
	return m.digits(s)
}

func e7(s string) string {
	const places = 7
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	for len(s) <= places {
		s = "0" + s
	}
	return sign + s[:len(s)-places] + "." + s[len(s)-places:]
}

// moveTime shifts a time back by a few whole years and bends it within the year. The order of things is kept,
// and so are folders that are named after years, but no date or gap between dates is the real one.
func (m *Anonymizer) moveTime(t time.Time) time.Time {
	if t.Year() <= 1 {
		return t // exports use such dates for "unknown"
	}
	u := t.UTC()
	from, next := yearStart(u.Year()), yearStart(u.Year()+1)
	r := m.stream("year", strconv.Itoa(u.Year()))
	const low, spread, bend = 0.35, 0.3, 0.09
	at := low + spread*r.float()
	to := at + bend*(r.float()-0.5)*2 //nolint:mnd
	if math.Abs(to-at) < bend/3 {     // bend it enough to matter
		to = at + bend/2 //nolint:mnd
	}
	x := float64(u.Sub(from)) / float64(next.Sub(from))
	if x < at {
		x = x / at * to
	} else {
		x = to + (x-at)/(1-at)*(1-to)
	}
	newFrom, newNext := yearStart(u.Year()-m.years), yearStart(u.Year()-m.years+1)
	moved := newFrom.Add(time.Duration(x * float64(newNext.Sub(newFrom))))
	if !moved.Before(newNext) {
		moved = newNext.Add(-time.Second)
	}
	return moved.Truncate(time.Microsecond).In(t.Location())
}

func yearStart(year int) time.Time { return time.Date(year, 1, 1, 0, 0, 0, 0, time.UTC) }

// dateLayouts are the ways Google, Meta and Apple write dates, and the ones used inside mail, contacts and calendars.
var dateLayouts = []string{
	"2006-01-02T15:04:05Z07:00", "2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02 15:04:05 MST", "2006-01-02 15:04:05 -0700",
	"2006-01-02 15:04", "2006-01-02 3:04 PM", "2006-01-02", "2006:01:02 15:04:05", "2006/01/02",
	"Jan 2, 2006, 3:04:05 PM MST", "Jan 2, 2006, 3:04:05 PM", "Jan 2, 2006, 3:04 PM", "Jan 2, 2006 3:04:05 pm", "Jan 2, 2006 3:04 pm",
	"Jan 2, 2006 3:04:05 PM", "Jan 02, 2006 3:04:05 pm", "Jan 02, 2006 3:04 pm", "Jan 2, 2006", "2 Jan 2006, 15:04:05", "2 Jan 2006, 15:04:05 MST",
	"January 2, 2006 at 3:04:05 PM MST", "January 2, 2006, 3:04 PM", "January 2, 2006", "Monday January 2, 2006 3:04 PM MST", "Monday January 2,2006 3:04 PM MST",
	"Monday, January 2, 2006 3:04 PM", "Monday, January 2, 2006", "Monday, January 2, 2006 at 3:04:05 PM MST",
	"Mon, 2 Jan 2006 15:04:05 -0700", "Mon, 02 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 -0700 (MST)", "Mon, 2 Jan 2006 15:04:05 MST",
	"2 Jan 2006 15:04:05 -0700", "Mon Jan 02 15:04:05 -0700 2006", "Mon Jan _2 15:04:05 2006",
	"20060102T150405Z", "20060102T150405", "20060102",
	"1/2/2006, 3:04:05 PM", "1/2/2006 3:04:05 PM", "1/2/2006 15:04:05", "1/2/2006 15:04", "1/2/2006", "01/02/2006", "1/2/06, 3:04 PM", "1/2/06",
}

var (
	spaceReplacer   = strings.NewReplacer("\u202f", " ", "\u00a0", " ")
	fractionPattern = regexp.MustCompile(`:\d\d\.(\d{1,9})`)
	basicDate       = regexp.MustCompile(`^(19|20)\d{6}$`)
)

func (m *Anonymizer) date(s string) (string, bool) {
	const shortest, longest = 6, 64
	if len(s) < shortest || len(s) > longest || !strings.ContainsAny(s, "0123456789") {
		return "", false
	}
	plain := spaceReplacer.Replace(s)
	fraction := ""
	if f := fractionPattern.FindStringSubmatch(plain); f != nil {
		fraction = "." + strings.Repeat("0", len(f[1]))
	}
	for _, layout := range dateLayouts {
		if layout == "20060102" && !basicDate.MatchString(s) {
			continue
		}
		layout = strings.Replace(layout, ":05", ":05"+fraction, 1)
		t, err := time.Parse(layout, plain)
		if err != nil {
			continue
		}
		out := m.moveTime(t).Format(layout)
		// Google writes a narrow space before AM and PM
		if narrow := "\u202f"; strings.Contains(s, narrow) {
			out = regexp.MustCompile(` ([AaPp][Mm])\b`).ReplaceAllString(out, narrow+"$1")
		}
		return out, true
	}
	return "", false
}

func undoMojibake(s string) (string, bool) {
	raw := make([]byte, 0, len(s))
	found := false
	for _, r := range s {
		if r > 0xff { //nolint:mnd
			return "", false
		}
		found = found || r >= 0x80 //nolint:mnd
		raw = append(raw, byte(r)) //nolint:gosec // checked above
	}
	return string(raw), found && utf8.Valid(raw)
}

func redoMojibake(s string) string {
	var out strings.Builder
	for i := range len(s) {
		out.WriteRune(rune(s[i]))
	}
	return out.String()
}
