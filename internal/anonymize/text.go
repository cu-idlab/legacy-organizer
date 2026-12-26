package anonymize

import (
	"bytes"
	"encoding/base64"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"io"
	"mime/quotedprintable"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/html"
)

func (m *Anonymizer) csv(data []byte, tabs bool) ([]byte, error) {
	body := bytes.TrimPrefix(data, []byte("\ufeff"))
	r := csv.NewReader(bytes.NewReader(body))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	if tabs {
		r.Comma = '\t'
	}
	rows, err := r.ReadAll()
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	out.Write(data[:len(data)-len(body)])
	w := csv.NewWriter(&out)
	w.Comma = r.Comma
	w.UseCRLF = bytes.Contains(body, []byte("\r\n"))

	// Some files start with a title or notes before the row of headings, so take the first row that is mostly known words.
	heading := slices.IndexFunc(rows, func(row []string) bool {
		known, filled := 0, 0
		for _, cell := range row {
			if strings.TrimSpace(cell) != "" {
				filled++
				if m.structural(cell) && hasLetters.MatchString(cell) {
					known++
				}
			}
		}
		return filled > 0 && known*2 > filled
	})
	if heading < 0 && len(rows) > 0 {
		for _, cell := range rows[0] {
			m.review("heading", cell)
		}
	}
	for i, row := range rows {
		cells := make([]string, len(row))
		for j, cell := range row {
			key := ""
			if heading >= 0 && i > heading && j < len(rows[heading]) {
				key = rows[heading][j]
			}
			if i == heading {
				cells[j] = m.key(cell)
				continue
			}
			if m.collecting {
				m.collect(key, cell)
			}
			cells[j] = m.value(key, nil, cell)
		}
		if err := w.Write(cells); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return out.Bytes(), w.Error()
}

func (m *Anonymizer) text(data []byte) []byte {
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		plain := strings.TrimSuffix(line, "\r")
		lines[i] = m.value("", nil, plain) + line[len(plain):]
	}
	return []byte(strings.Join(lines, "\n"))
}

// html keeps tags and their classes. Scripts, styles and comments are emptied.
func (m *Anonymizer) html(data []byte) ([]byte, error) {
	z := html.NewTokenizer(bytes.NewReader(data))
	var out bytes.Buffer
	var inside string
	for {
		switch z.Next() {
		case html.ErrorToken:
			if errors.Is(z.Err(), io.EOF) {
				return out.Bytes(), nil
			}
			return nil, z.Err()
		case html.TextToken:
			text := z.Token().Data
			switch {
			case inside == "script" || inside == "style":
			case (inside == "title" || inside == "h1" || inside == "th" || inside == "b") && m.structural(text):
				out.WriteString(html.EscapeString(text))
			default:
				trimmed := strings.TrimSpace(text)
				before, after, _ := strings.Cut(text, trimmed)
				out.WriteString(html.EscapeString(before + m.value("", nil, trimmed) + after))
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			inside = t.Data
			t.Attr = slices.DeleteFunc(t.Attr, func(a html.Attribute) bool { return a.Key == "style" || strings.HasPrefix(a.Key, "on") })
			for i, a := range t.Attr {
				switch a.Key {
				case "class", "colspan", "rowspan", "charset", "http-equiv", "rel", "type", "width", "height":
				case "href", "src":
					if urlPattern.MatchString(a.Val) {
						t.Attr[i].Val = m.value("url", nil, a.Val)
					} else {
						t.Attr[i].Val = m.Path(a.Val)
					}
				default:
					t.Attr[i].Val = m.value(a.Key, nil, a.Val)
				}
			}
			out.WriteString(t.String())
		case html.EndTagToken:
			inside = ""
			out.WriteString(z.Token().String())
		case html.DoctypeToken:
			out.WriteString(z.Token().String())
		case html.CommentToken:
		}
	}
}

func (m *Anonymizer) xml(data []byte) ([]byte, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	var out bytes.Buffer
	var open []string
	name := func(n xml.Name) string {
		if n.Space != "" {
			return m.key(n.Space) + ":" + m.key(n.Local)
		}
		return m.key(n.Local)
	}
	escape := func(s string) {
		_ = xml.EscapeText(&out, []byte(s)) // writing to memory doesn't fail
	}
	for {
		t, err := d.RawToken()
		if errors.Is(err, io.EOF) {
			return out.Bytes(), nil
		}
		if err != nil {
			return nil, err
		}
		switch t := t.(type) {
		case xml.StartElement:
			open = append(open, t.Name.Local)
			out.WriteString("<" + name(t.Name))
			for _, a := range t.Attr {
				out.WriteString(" ")
				if a.Name.Space == "xmlns" || a.Name.Local == "xmlns" || a.Name.Space == "xsi" {
					// which format this is
					if a.Name.Space != "" {
						out.WriteString(a.Name.Space + ":")
					}
					out.WriteString(a.Name.Local + `="`)
					escape(a.Value)
				} else {
					out.WriteString(name(a.Name) + `="`)
					escape(m.value(a.Name.Local, open, a.Value))
				}
				out.WriteString(`"`)
			}
			out.WriteString(">")
		case xml.EndElement:
			if len(open) > 0 {
				open = open[:len(open)-1]
			}
			out.WriteString("</" + name(t.Name) + ">")
		case xml.CharData:
			key := ""
			if len(open) > 0 {
				key = open[len(open)-1]
			}
			text := string(t)
			trimmed := strings.TrimSpace(text)
			if trimmed == "" {
				out.WriteString(text)
				continue
			}
			// KML lists places as "longitude,latitude,height", a line for each
			if normalizeKey(key) == "coordinates" {
				trimmed = m.places(trimmed)
			} else {
				trimmed = m.value(key, open, trimmed)
			}
			escape(trimmed)
		case xml.ProcInst:
			out.WriteString("<?" + t.Target + " " + string(t.Inst) + "?>")
		case xml.Comment, xml.Directive:
		}
	}
}

func (m *Anonymizer) places(s string) string {
	fields := strings.Fields(s)
	for i, f := range fields {
		parts := strings.Split(f, ",")
		for j, p := range parts {
			limit := maxLatitude
			if j == 0 {
				limit = maxLongitude
			}
			parts[j] = m.coordinate(p, limit)
		}
		fields[i] = strings.Join(parts, ",")
	}
	return strings.Join(fields, " ")
}

var (
	cardLine = regexp.MustCompile(`^([\w.-]+)((?:;(?:"[^"]*"|[^":;])*)*):(.*)$`)
	until    = regexp.MustCompile(`(UNTIL=)([0-9TZ]+)`)
)

// card handles contacts (.vcf) and calendars (.ics), which share a format.
func (m *Anonymizer) card(data []byte) []byte {
	newline := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		newline = "\r\n"
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	text = strings.NewReplacer("\n ", "", "\n\t", "", "=\n", "").Replace(text) // join lines that were folded
	var out strings.Builder
	for line := range strings.SplitSeq(strings.TrimSuffix(text, "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			out.WriteString(newline)
			continue
		}
		parts := cardLine.FindStringSubmatch(line)
		if parts == nil {
			line = m.value("", nil, line)
		} else {
			line = m.cardProperty(parts[1]) + m.cardParams(parts[2]) + ":" + m.cardValue(parts[1], parts[2], parts[3])
		}
		// fold again, without cutting through a letter
		const width = 74
		for i, count := 0, 0; i < len(line); {
			size := 1
			for i+size < len(line) && line[i+size]&0xc0 == 0x80 {
				size++
			}
			if count+size > width {
				out.WriteString(newline + " ")
				count = 1
			}
			out.WriteString(line[i : i+size])
			i += size
			count += size
		}
		out.WriteString(newline)
	}
	return []byte(out.String())
}

var cardProperties = strings.Fields(`N FN NICKNAME EMAIL TEL ADR ORG TITLE ROLE NOTE URL BDAY ANNIVERSARY PHOTO LOGO SOUND KEY UID REV VERSION PRODID
	CATEGORIES GEO TZ IMPP RELATED GENDER LANG KIND MEMBER SOURCE LABEL BEGIN END
	SUMMARY DESCRIPTION LOCATION DTSTART DTEND DTSTAMP CREATED LAST-MODIFIED DURATION RRULE EXDATE RDATE RECURRENCE-ID SEQUENCE STATUS TRANSP
	CLASS ORGANIZER ATTENDEE ATTACH TRIGGER ACTION REPEAT CALSCALE METHOD TZID TZOFFSETFROM TZOFFSETTO TZNAME TZURL PRIORITY COMPLETED
	X-WR-CALNAME X-WR-TIMEZONE X-WR-CALDESC X-LIC-LOCATION X-ABLABEL X-ABDATE X-ABRELATEDNAMES X-ABUID X-ABSHOWAS X-ABADR X-SOCIALPROFILE
	X-PHONETIC-FIRST-NAME X-PHONETIC-LAST-NAME X-GOOGLE-CONFERENCE X-NUM-GUESTS X-APPLE-STRUCTURED-LOCATION X-APPLE-TRAVEL-ADVISORY-BEHAVIOR`)

// cardProperty keeps names set by the format, including the "item1." in front of some.
func (m *Anonymizer) cardProperty(name string) string {
	group, rest, grouped := strings.Cut(name, ".")
	if !grouped {
		group, rest = "", name
	}
	if !slices.Contains(cardProperties, strings.ToUpper(rest)) && !m.structural(rest) {
		m.review("key", rest)
		rest = "X-" + strings.ToUpper(m.letters(strings.ReplaceAll(strings.TrimPrefix(rest, "X-"), "-", "")))
	}
	if grouped {
		if !m.structural(group) {
			group = m.token(group)
		}
		return group + "." + rest
	}
	return rest
}

func (m *Anonymizer) cardParams(s string) string {
	if s == "" {
		return ""
	}
	params := strings.Split(s[1:], ";")
	for i, p := range params {
		k, v, ok := strings.Cut(p, "=")
		switch {
		case strings.EqualFold(k, "TZID"):
			v = examplePlace
		case strings.EqualFold(k, "CN"):
			v = `"` + m.value("name", nil, strings.Trim(v, `"`)) + `"`
		case !ok && m.structural(k), m.structural(v), strings.EqualFold(k, "PARTSTAT"), strings.EqualFold(k, "CUTYPE"),
			strings.EqualFold(k, "ENCODING"), strings.EqualFold(k, "CHARSET"), strings.EqualFold(k, "VALUE"):
		case ok:
			v = m.token(v)
		default:
			k = m.token(k)
		}
		params[i] = k
		if ok {
			params[i] += "=" + v
		}
	}
	return ";" + strings.Join(params, ";")
}

func (m *Anonymizer) cardValue(property, params, v string) string {
	if _, after, ok := strings.Cut(property, "."); ok {
		property = after
	}
	property = strings.ToUpper(property)
	upper := strings.ToUpper(params)
	if strings.Contains(upper, "QUOTED-PRINTABLE") {
		plain, err := io.ReadAll(quotedprintable.NewReader(strings.NewReader(v)))
		if err != nil {
			return ""
		}
		var b strings.Builder
		w := quotedprintable.NewWriter(&b)
		_, _ = w.Write([]byte(m.cardValue(property, "", string(plain)))) // writing to memory doesn't fail
		_ = w.Close()
		return strings.ReplaceAll(b.String(), "=\r\n", "")
	}
	switch property {
	case "BEGIN", "END", "VERSION", "CALSCALE", "METHOD", "STATUS", "TRANSP", "CLASS", "ACTION", "SEQUENCE", "PRIORITY", "KIND",
		"DURATION", "TRIGGER", "REPEAT", "X-ABSHOWAS":
		if m.structural(v) || cardConstant.MatchString(v) {
			return v
		}
	case "RRULE":
		return until.ReplaceAllStringFunc(v, func(s string) string {
			t, _ := m.date(strings.TrimPrefix(s, "UNTIL="))
			return "UNTIL=" + t
		})
	case "TZID", "X-WR-TIMEZONE", "X-LIC-LOCATION":
		return examplePlace
	case "TZOFFSETFROM", "TZOFFSETTO":
		return "-0500"
	case "TZNAME":
		return "EST"
	case "PHOTO", "LOGO", "SOUND", "KEY", "ATTACH":
		if urlPattern.MatchString(v) && !strings.HasPrefix(v, "data:") {
			return m.value("url", nil, v)
		}
		return base64.StdEncoding.EncodeToString(m.picture(".jpg", nil, []byte(v)))
	case "TEL":
		return m.replaceNoted(v, m.digits)
	case "X-ABLABEL":
		if m.structural(v) {
			return v
		}
	case "PRODID":
		return "-//Made up//EN"
	case "N", "FN", "NICKNAME", "ORG", "RELATED", "X-ABRELATEDNAMES", "X-WR-CALNAME", "X-PHONETIC-FIRST-NAME", "X-PHONETIC-LAST-NAME":
		if m.collecting && property == "FN" {
			m.addName(v)
		}
		return m.replaceNoted(v, m.name)
	case "GEO":
		sep := ";"
		if strings.Contains(v, ",") {
			sep = ","
		}
		lat, lon, _ := strings.Cut(v, sep)
		return m.coordinate(lat, maxLatitude) + sep + m.coordinate(lon, maxLongitude)
	}
	if scheme, rest, ok := strings.Cut(v, ":"); ok && (strings.EqualFold(scheme, "mailto") || strings.EqualFold(scheme, "tel")) {
		return scheme + ":" + m.value("", nil, rest)
	}
	// these characters are written with a backslash, which has to stay in front of them
	return m.value(property, nil, v)
}

var cardConstant = regexp.MustCompile(`^(VCARD|VCALENDAR|VEVENT|VTIMEZONE|VALARM|VTODO|STANDARD|DAYLIGHT|GREGORIAN|PUBLISH|REQUEST|CONFIRMED|TENTATIVE|` +
	`CANCELLED|OPAQUE|TRANSPARENT|PUBLIC|PRIVATE|DEFAULT|DISPLAY|AUDIO|EMAIL|-?P[0-9DTHMSW]+)$`)

func (m *Anonymizer) replaceNoted(s string, replace func(string) string) string {
	if strings.TrimSpace(s) == "" {
		return s
	}
	out := replace(s)
	m.noteReplaced(s, out)
	return out
}
