package anonymize

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// jsonWriter copies JSON byte for byte, except that values (and keys that aren't part of the format) are replaced.
// The order of keys, the spacing and the way characters are escaped all stay as they were.
type jsonWriter struct {
	m           *Anonymizer
	in          []byte
	pos         int
	out         bytes.Buffer
	escapeASCII bool // everything beyond ASCII is written as \u....
	escapeHTML  bool // <, > and & are too
	escapeSlash bool
}

var errJSON = errors.New("not valid JSON")

func (m *Anonymizer) json(data []byte) ([]byte, error) {
	body := bytes.TrimPrefix(data, []byte("\ufeff"))
	if !json.Valid(body) {
		return nil, errJSON
	}
	w := &jsonWriter{
		m: m, in: body,
		escapeASCII: isASCII(string(body)),
		escapeHTML:  bytes.Contains(body, []byte(`\u003`)) || bytes.Contains(body, []byte(`\u0026`)),
		escapeSlash: bytes.Contains(body, []byte(`\/`)),
	}
	w.out.Write(data[:len(data)-len(body)])
	w.space()
	w.value("", nil)
	w.space()
	return w.out.Bytes(), nil
}

func (w *jsonWriter) space() {
	for w.pos < len(w.in) && strings.IndexByte(" \t\r\n", w.in[w.pos]) >= 0 {
		w.out.WriteByte(w.in[w.pos])
		w.pos++
	}
}

func (w *jsonWriter) punctuation() {
	w.out.WriteByte(w.in[w.pos])
	w.pos++
	w.space()
}

func (w *jsonWriter) value(key string, parents []string) {
	switch c := w.in[w.pos]; {
	case c == '{':
		w.punctuation()
		if w.in[w.pos] == '}' {
			w.pos++
			w.out.WriteByte('}')
			return
		}
		inside := append(slices.Clone(parents), key)
		for {
			k := w.literal()
			w.string(w.m.key(k))
			w.space()
			w.punctuation() // colon
			w.value(k, inside)
			w.space()
			if w.in[w.pos] == '}' {
				w.pos++
				w.out.WriteByte('}')
				return
			}
			w.punctuation() // comma
		}
	case c == '[':
		w.punctuation()
		if w.in[w.pos] == ']' {
			w.pos++
			w.out.WriteByte(']')
			return
		}
		for {
			w.value(key, parents)
			w.space()
			if w.in[w.pos] == ']' {
				w.pos++
				w.out.WriteByte(']')
				return
			}
			w.punctuation() // comma
		}
	case c == '"':
		s := w.literal()
		if w.m.collecting {
			w.m.collect(key, s)
		}
		w.string(w.m.value(key, parents, s))
	case c == '-' || (c >= '0' && c <= '9'):
		start := w.pos
		for w.pos < len(w.in) && strings.IndexByte("+-.eE0123456789", w.in[w.pos]) >= 0 {
			w.pos++
		}
		n := string(w.in[start:w.pos])
		if strings.ContainsAny(n, "eE") {
			f, _ := strconv.ParseFloat(n, 64)
			n = strconv.FormatFloat(f, 'f', -1, 64)
		}
		w.out.WriteString(w.m.number(key, parents, n))
	default: // true, false, null
		for w.pos < len(w.in) && w.in[w.pos] >= 'a' && w.in[w.pos] <= 'z' {
			w.out.WriteByte(w.in[w.pos])
			w.pos++
		}
	}
}

func (w *jsonWriter) literal() string {
	start := w.pos
	w.pos++
	for w.in[w.pos] != '"' {
		if w.in[w.pos] == '\\' {
			w.pos++
		}
		w.pos++
	}
	w.pos++
	var s string
	_ = json.Unmarshal(w.in[start:w.pos], &s) // the whole file was checked at the start
	return s
}

func (w *jsonWriter) string(s string) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(w.escapeHTML)
	if err := enc.Encode(s); err != nil { // never happens with a string
		return
	}
	text := strings.TrimSuffix(b.String(), "\n")
	if w.escapeSlash {
		text = strings.ReplaceAll(text, "/", `\/`)
	}
	if !w.escapeASCII {
		w.out.WriteString(text)
		return
	}
	for _, r := range text {
		if r < utf8.RuneSelf {
			w.out.WriteRune(r)
			continue
		}
		if r <= 0xffff { //nolint:mnd
			const hexDigits = 4
			h := strconv.FormatInt(int64(r), 16)
			w.out.WriteString(`\u` + strings.Repeat("0", hexDigits-len(h)) + h)
			continue
		}
		r -= 0x10000
		w.out.WriteString(`\u` + strconv.FormatInt(int64(0xd800+r>>10), 16) + `\u` + strconv.FormatInt(int64(0xdc00+r&0x3ff), 16)) //nolint:mnd
	}
}

// key keeps a key that is part of the format, and replaces one that is data, such as an ID or somebody's name.
func (m *Anonymizer) key(k string) string {
	if k == "" || m.structural(k) {
		return k
	}
	plain := k
	fixed, garbled := undoMojibake(k)
	if garbled {
		plain = fixed
	}
	var out string
	switch _, isName := m.names[plain]; {
	case integerPattern.MatchString(plain):
		out = m.id(plain)
	case idPattern.MatchString(plain) && strings.ContainsAny(plain, "0123456789"):
		m.review("key", plain) // most likely an ID, but "profile_v2" looks like one too
		out = m.id(plain)
	case emailPattern.FindString(plain) == plain:
		out = m.email(plain)
	case isName:
		out = m.name(plain)
	default:
		if t, ok := m.date(plain); ok {
			out = t
			break
		}
		m.review("key", plain)
		out = m.token(plain)
	}
	m.noteReplaced(plain, out)
	if garbled {
		return redoMojibake(out)
	}
	return out
}

var hasLetters = regexp.MustCompile(`\p{L}{2}`)

// collect remembers names on the first pass, so that they are recognized in titles on the second.
func (m *Anonymizer) collect(key, s string) {
	key = normalizeKey(key)
	if !nameKeys.MatchString(key) || notNameKeys.MatchString(key) || !hasLetters.MatchString(s) {
		return
	}
	if fixed, ok := undoMojibake(s); ok {
		s = fixed
	}
	m.addName(s)
}

func (m *Anonymizer) addName(s string) {
	const longest = 100
	if s = strings.TrimSpace(s); s == "" || len(s) > longest || emailPattern.MatchString(s) || urlPattern.MatchString(s) {
		return
	}
	m.names[s] = struct{}{}
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !isWordRune(r) }) {
		m.nameWords[w] = struct{}{}
	}
}
