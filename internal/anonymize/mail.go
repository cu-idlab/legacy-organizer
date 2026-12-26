package anonymize

import (
	"bufio"
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"net/textproto"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// mbox goes through one message at a time, since a mailbox can be larger than memory.
func (m *Anonymizer) mbox(in io.Reader, out io.Writer) error {
	r := bufio.NewReader(in)
	var message bytes.Buffer
	flush := func() error {
		if message.Len() == 0 {
			return nil
		}
		defer message.Reset()
		first, rest, _ := bytes.Cut(message.Bytes(), []byte("\n"))
		if !bytes.HasPrefix(first, []byte("From ")) {
			_, err := out.Write(m.message(message.Bytes()))
			return err
		}
		line := strings.TrimRight(string(first), "\r")
		end := string(first[len(line):]) + "\n"
		sender, date, _ := strings.Cut(strings.TrimPrefix(line, "From "), " ")
		who, host, _ := strings.Cut(sender, "@")
		if host == "xxx" { // what Google writes
			sender = m.replaceNoted(who, m.id) + "@xxx"
		} else {
			sender = m.value("", nil, sender)
		}
		if date != "" {
			date = " " + m.value("date", nil, date)
		}
		if _, err := io.WriteString(out, "From "+sender+date+end); err != nil {
			return err
		}
		_, err := out.Write(m.message(rest))
		return err
	}
	blank := true
	for {
		line, err := r.ReadBytes('\n')
		if blank && bytes.HasPrefix(line, []byte("From ")) {
			if err := flush(); err != nil {
				return err
			}
		}
		message.Write(line)
		blank = len(bytes.TrimSpace(line)) == 0
		if errors.Is(err, io.EOF) {
			return flush()
		}
		if err != nil {
			return err
		}
	}
}

var (
	addressHeaders = []string{"From", "To", "Cc", "Bcc", "Reply-To", "Sender", "Delivered-To", "Return-Path", "X-Original-To", "X-Forwarded-To", "X-Forwarded-For"}
	idHeaders      = []string{"Message-Id", "In-Reply-To", "References", "Content-Id", "X-Gm-Thrid", "X-Gm-Msgid", "List-Id"} //nolint:misspell // short for thread ID
	// headers that name a sender's software or service would be a clue to who wrote, so only common ones are kept by name
	commonHeaders = append(append(slices.Clone(addressHeaders), idHeaders...), "Date", "Subject", "Received", "X-Received", "Mime-Version",
		"Content-Type", "Content-Transfer-Encoding", "Content-Disposition", "Content-Description", "Content-Language", "X-Gmail-Labels", "X-Mailer",
		"User-Agent", "Dkim-Signature", "Arc-Seal", "Arc-Message-Signature", "Arc-Authentication-Results", "Authentication-Results", "Received-Spf",
		"List-Unsubscribe", "List-Unsubscribe-Post", "Precedence", "Importance", "X-Priority", "Auto-Submitted", "Thread-Topic", "Thread-Index",
		"X-Google-Smtp-Source", "X-Google-Dkim-Signature", "X-Gm-Message-State", "Feedback-Id", "X-Attachment-Id")
	replyPrefix = regexp.MustCompile(`(?i)^((re|fwd|fw):\s*)+`)
	angleID     = regexp.MustCompile(`<[^<>]*>`)
	decoder     = &mime.WordDecoder{CharsetReader: func(_ string, in io.Reader) (io.Reader, error) {
		data, err := io.ReadAll(in)
		return strings.NewReader(strings.ToValidUTF8(string(data), "é")), err
	}}
)

func (m *Anonymizer) message(data []byte) []byte {
	newline := "\n"
	if bytes.Contains(data, []byte("\r\n")) {
		newline = "\r\n"
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	head, body, hasBody := strings.Cut(text, "\n\n")
	if strings.HasPrefix(text, "\n") { // a part without headers
		head, body, hasBody = "", text[1:], true
	}
	head = regexp.MustCompile(`\n[ \t]+`).ReplaceAllString(head, " ")

	var out strings.Builder
	contentType, encoding := "text/plain", ""
	params := map[string]string{}
	filename := ""
	for line := range strings.SplitSeq(head, "\n") {
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		canonical := textproto.CanonicalMIMEHeaderKey(name)
		switch canonical {
		case "Content-Type", "Content-Disposition":
			t, p, err := mime.ParseMediaType(value)
			if err != nil {
				t, _, _ = strings.Cut(value, ";")
				t = strings.ToLower(strings.TrimSpace(t))
			}
			if !mimePattern.MatchString(t) && t != "attachment" && t != "inline" {
				t = "application/octet-stream"
			}
			kept := map[string]string{}
			for k, v := range p {
				switch k {
				case "boundary":
					kept[k] = m.boundary(v)
				case "name", "filename":
					if decoded, err := decoder.DecodeHeader(v); err == nil {
						v = decoded
					}
					filename = v
					kept[k] = m.replaceNoted(v, m.Path)
				case "charset", "format", "delsp", "method":
					if regexp.MustCompile(`^[\w-]+$`).MatchString(v) {
						kept[k] = v
					}
				}
			}
			if canonical == "Content-Type" {
				contentType, params = t, p
			}
			if value = mime.FormatMediaType(t, kept); value == "" {
				value = t
			}
		case "Content-Transfer-Encoding":
			encoding = strings.ToLower(value)
		default:
			value = m.header(canonical, value)
		}
		if !slices.Contains(commonHeaders, canonical) {
			m.review("mail header", name)
			name = "X-" + m.letters(strings.ReplaceAll(strings.TrimPrefix(name, "X-"), "-", ""))
		}
		out.WriteString(name + ": " + value + "\n")
	}
	if hasBody {
		if head != "" {
			out.WriteString("\n")
		} else {
			out.Reset()
			out.WriteString("\n")
		}
		out.WriteString(m.body(body, contentType, encoding, params, filename))
	}
	return []byte(strings.ReplaceAll(out.String(), "\n", newline))
}

func (m *Anonymizer) boundary(s string) string {
	return "boundary" + m.replaceNoted("0"+s, func(s string) string {
		return regexp.MustCompile(`[^A-Za-z0-9_-]`).ReplaceAllString(m.id(s), "x")
	})
}

func (m *Anonymizer) header(name, value string) string {
	if decoded, err := decoder.DecodeHeader(value); err == nil {
		value = decoded
	}
	switch {
	case value == "":
		return ""
	case name == "Mime-Version":
		return "1.0"
	case slices.Contains(addressHeaders, name):
		list, err := mail.ParseAddressList(value)
		if err != nil {
			return m.value("", nil, value)
		}
		for i, a := range list {
			if a.Name != "" {
				if m.collecting {
					m.addName(a.Name)
				}
				list[i].Name = m.value("name", nil, a.Name)
			}
			list[i].Address = m.replaceNoted(a.Address, m.email)
		}
		parts := make([]string, len(list))
		for i, a := range list {
			if parts[i] = a.String(); a.Name == "" && !strings.HasPrefix(value, "<") {
				parts[i] = a.Address
			}
		}
		return strings.Join(parts, ", ")
	case slices.Contains(idHeaders, name):
		if !strings.Contains(value, "<") {
			return m.replaceNoted(value, m.id)
		}
		var ids []string
		for _, id := range angleID.FindAllString(value, -1) {
			ids = append(ids, "<"+m.replaceNoted(strings.ReplaceAll(strings.Trim(id, "<>"), "@", "."), m.id)+"@mail.example.com>")
		}
		return strings.Join(ids, " ")
	case name == "Received" || name == "X-Received":
		_, date, _ := strings.Cut(value, ";")
		date, _ = m.date(strings.TrimSpace(date))
		return "by mail.example.com; " + date
	case name == "X-Gmail-Labels":
		labels := strings.Split(value, ",")
		for i, l := range labels {
			if !m.structural(l) {
				labels[i] = m.replaceNoted(l, m.name)
			}
		}
		return mime.QEncoding.Encode("utf-8", strings.Join(labels, ","))
	case name == "Subject" || name == "Thread-Topic":
		prefix := replyPrefix.FindString(value)
		return mime.QEncoding.Encode("utf-8", prefix+m.value("", nil, value[len(prefix):]))
	}
	return mime.QEncoding.Encode("utf-8", m.value("", nil, value))
}

func (m *Anonymizer) body(body, contentType, encoding string, params map[string]string, filename string) string {
	if boundary := params["boundary"]; strings.HasPrefix(contentType, "multipart/") && boundary != "" {
		return m.multipart(body, boundary)
	}
	if contentType == "message/rfc822" {
		return string(m.message([]byte(body)))
	}
	trailing := body[len(strings.TrimRight(body, "\n")):]
	body = strings.TrimRight(body, "\n")
	isText := strings.HasPrefix(contentType, "text/") && filename == ""
	if !isText {
		ext := strings.ToLower(path.Ext(filename))
		if _, ok := knownExtensions[ext]; !ok {
			if ext = ".bin"; strings.HasPrefix(contentType, "image/") {
				ext = "." + strings.TrimPrefix(contentType, "image/")
			}
		}
		var original []byte
		if encoding == "base64" {
			original, _ = base64.StdEncoding.DecodeString(strings.ReplaceAll(body, "\n", ""))
		}
		if original == nil {
			original = []byte(body)
		}
		var made bytes.Buffer
		if err := m.file("attachment"+ext, bytes.NewReader(original), &made); err != nil {
			made.Reset()
		}
		return encodeBody(made.Bytes(), "base64") + trailing
	}

	var plain []byte
	switch encoding {
	case "base64":
		plain, _ = base64.StdEncoding.DecodeString(strings.ReplaceAll(body, "\n", ""))
	case "quoted-printable":
		plain, _ = io.ReadAll(quotedprintable.NewReader(strings.NewReader(body)))
	default:
		plain = []byte(body)
	}
	if !utf8.Valid(plain) {
		plain = bytes.ToValidUTF8(plain, []byte("é"))
	}
	var made []byte
	if contentType == "text/html" {
		made, _ = m.html(plain)
	} else {
		made = m.text(plain)
	}
	if charset := strings.ToLower(params["charset"]); charset != "utf-8" && charset != "utf8" {
		made = bytes.Map(func(r rune) rune { // plain letters are the same in every character set
			if r >= utf8.RuneSelf {
				return '?'
			}
			return r
		}, made)
	}
	return encodeBody(made, encoding) + trailing
}

func encodeBody(data []byte, encoding string) string {
	switch encoding {
	case "base64":
		const width = 76
		var lines []string
		text := base64.StdEncoding.EncodeToString(data)
		for len(text) > width {
			lines = append(lines, text[:width])
			text = text[width:]
		}
		return strings.Join(append(lines, text), "\n")
	case "quoted-printable":
		var b strings.Builder
		w := quotedprintable.NewWriter(&b)
		_, _ = w.Write(data) // writing to memory doesn't fail
		_ = w.Close()
		return strings.ReplaceAll(b.String(), "\r\n", "\n")
	}
	return string(data)
}

// multipart replaces each part, and drops anything written before the first or after the last.
func (m *Anonymizer) multipart(body, boundary string) string {
	var out, part strings.Builder
	started := false
	mark := "--" + m.boundary(boundary)
	flush := func() {
		if started {
			out.Write(m.message([]byte(part.String())))
		}
		part.Reset()
	}
	for line := range strings.Lines(body) {
		switch strings.TrimRight(line, " \t\n") {
		case "--" + boundary:
			flush()
			started = true
			out.WriteString(mark + "\n")
		case "--" + boundary + "--":
			flush()
			out.WriteString(mark + "--\n")
			return out.String() + "\n"
		default:
			part.WriteString(line)
		}
	}
	flush()
	return out.String()
}
