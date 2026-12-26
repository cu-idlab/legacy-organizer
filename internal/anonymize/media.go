package anonymize

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	_ "embed"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"strings"
	"time"
)

var (
	//go:embed placeholders/photo.heic
	placeholderHEIC []byte
	//go:embed placeholders/video.mp4
	placeholderVideo []byte
)

const (
	exifLayout      = "2006:01:02 15:04:05"
	placeholderDate = "2000:01:01 00:00:00" // what the HEIC placeholder says
	headSize        = 1 << 20               // enough to hold a photo's details and size
)

// media writes a stand-in for a photo or video. Two copies of the same photo get the same stand-in, as an importer
// should recognize them as one; it has the photo's proportions, and the same kinds of details inside.
func (m *Anonymizer) media(ext string, in io.Reader, out io.Writer) error {
	content := hmac.New(sha256.New, m.secret)
	scan := &boxFinder{}
	head, err := io.ReadAll(io.LimitReader(io.TeeReader(in, io.MultiWriter(content, scan)), headSize))
	if err != nil {
		return err
	}
	if _, err := io.Copy(io.MultiWriter(content, scan), in); err != nil {
		return err
	}
	fingerprint := content.Sum(nil)

	var made []byte
	switch ext {
	case ".jpg", ".jpeg", ".png", ".gif":
		made = m.picture(ext, head, fingerprint)
	case ".heic", ".heif":
		made = bytes.Clone(placeholderHEIC)
		date := "\x00                  " // no date
		if i := bytes.Index(head, []byte("Exif\x00\x00")); i >= 0 {
			if t, ok := readEXIF(head[i+6:]).date(); ok {
				date = m.moveTime(t).Format(exifLayout)
			}
		}
		made = bytes.ReplaceAll(made, []byte(placeholderDate), []byte(date))
		made = append(made, freeBox(fingerprint)...)
	default: // videos
		made = bytes.Clone(placeholderVideo)
		if at := bytes.Index(made, []byte("mvhd")); at >= 0 && !scan.created.IsZero() {
			const createdAt, modifiedAt = 8, 12
			seconds := uint32(m.moveTime(scan.created).Sub(epoch1904) / time.Second) //nolint:gosec // fits until 2040
			binary.BigEndian.PutUint32(made[at+createdAt:], seconds)
			binary.BigEndian.PutUint32(made[at+modifiedAt:], seconds)
		}
		made = append(made, freeBox(fingerprint)...)
	}
	_, err = out.Write(made)
	return err
}

// freeBox is padding, which readers of these formats skip. It makes different photos different files.
func freeBox(fingerprint []byte) []byte {
	const header = 8
	box := binary.BigEndian.AppendUint32(nil, uint32(header+len(fingerprint))) //nolint:gosec // tiny
	return append(append(box, "free"...), fingerprint...)
}

var epoch1904 = time.Date(1904, 1, 1, 0, 0, 0, 0, time.UTC)

// boxFinder notices when a video says it was made, wherever in the file that is.
type boxFinder struct {
	tail    []byte
	created time.Time
}

func (b *boxFinder) Write(p []byte) (int, error) {
	if !b.created.IsZero() {
		return len(p), nil
	}
	const needed = 20
	data := append(b.tail, p...) //nolint:gocritic // the tail is replaced below
	if i := bytes.Index(data, []byte("mvhd")); i >= 0 && len(data) >= i+needed {
		var seconds uint64
		if data[i+4] == 1 {
			seconds = binary.BigEndian.Uint64(data[i+8:])
		} else {
			seconds = uint64(binary.BigEndian.Uint32(data[i+8:]))
		}
		const year2100 = 6185203200
		if seconds > 0 && seconds < year2100 {
			b.created = time.Unix(epoch1904.Unix()+int64(seconds), 0).UTC() // checked above
		}
	}
	b.tail = bytes.Clone(data[max(0, len(data)-needed):])
	return len(p), nil
}

func (m *Anonymizer) picture(ext string, head, fingerprint []byte) []byte {
	width, height := 64, 48
	config, format, err := image.DecodeConfig(bytes.NewReader(head))
	if err == nil && config.Width > 0 && config.Height > 0 {
		const longest = 160
		width, height = config.Width, config.Height
		if long := max(width, height); long > longest {
			width, height = max(1, width*longest/long), max(1, height*longest/long)
		}
	}
	r := m.stream("picture", string(fingerprint))
	shade := func() color.RGBA {
		return color.RGBA{uint8(r.intn(256)), uint8(r.intn(256)), uint8(r.intn(256)), 255} //nolint:gosec,mnd
	}
	top, bottom := shade(), shade()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	mix := func(a, b uint8, y int) uint8 { return uint8((int(a)*(height-y) + int(b)*y) / height) } //nolint:gosec // between a and b
	for y := range height {
		c := color.RGBA{mix(top.R, bottom.R, y), mix(top.G, bottom.G, y), mix(top.B, bottom.B, y), 255}
		for x := range width {
			img.SetRGBA(x, y, c)
		}
	}
	var out bytes.Buffer
	if format == "" { // go by the name
		format = strings.TrimPrefix(ext, ".")
	}
	switch format {
	case "png":
		_ = png.Encode(&out, img) // writing to memory doesn't fail
	case "gif":
		_ = gif.Encode(&out, img, nil)
	default:
		_ = jpeg.Encode(&out, img, nil)
		if exif := m.newEXIF(jpegEXIF(head)); exif != nil {
			// right after the two bytes that start every JPEG
			made := out.Bytes()
			const marker = 0xe1
			segment := binary.BigEndian.AppendUint16([]byte{0xff, marker}, uint16(len(exif)+2)) //nolint:gosec,mnd // a few hundred bytes
			return append(append(append(bytes.Clone(made[:2]), segment...), exif...), made[2:]...)
		}
	}
	return out.Bytes()
}

// jpegEXIF finds the details inside a JPEG.
func jpegEXIF(data []byte) []byte {
	const header, sizeAt = 4, 2
	at := 2
	for at+header <= len(data) && data[at] == 0xff && data[at+1] != 0xda {
		size := int(binary.BigEndian.Uint16(data[at+sizeAt:]))
		end := at + sizeAt + size
		if end > len(data) || size < sizeAt {
			break
		}
		if body := data[at+header : end]; data[at+1] == 0xe1 && bytes.HasPrefix(body, []byte("Exif\x00\x00")) {
			return body[6:]
		}
		at = end
	}
	return nil
}

const (
	tagOrientation = 0x0112
	tagMake        = 0x010f
	tagModel       = 0x0110
	tagSoftware    = 0x0131
	tagDateTime    = 0x0132
	tagExifFolder  = 0x8769
	tagGPSFolder   = 0x8825
	tagOriginal    = 0x9003
	tagDigitized   = 0x9004
	tagOffset      = 0x9010
	tagOffsetOrig  = 0x9011
	tagOffsetDigit = 0x9012

	typeASCII, typeShort, typeLong, typeRational = 2, 3, 4, 5
	entrySize                                    = 12
)

// exifData holds the few details that importers read.
type exifData struct {
	text        map[uint16]string
	orientation uint16
	hasGPS      bool
}

func (e exifData) date() (time.Time, bool) {
	for _, tag := range []uint16{tagOriginal, tagDigitized, tagDateTime} {
		if t, err := time.Parse(exifLayout, e.text[tag]); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func readEXIF(tiff []byte) exifData {
	e := exifData{text: make(map[uint16]string)}
	const header = 8
	if len(tiff) < header {
		return e
	}
	var order binary.ByteOrder = binary.BigEndian
	if tiff[0] == 'I' {
		order = binary.LittleEndian
	}
	var read func(at uint32, depth int)
	read = func(at uint32, depth int) {
		if depth > 1 || int(at)+2 > len(tiff) {
			return
		}
		for i := range int(order.Uint16(tiff[at:])) {
			from := int(at) + 2 + i*entrySize //nolint:mnd // after the count
			if from+entrySize > len(tiff) {
				return
			}
			entry := tiff[from : from+entrySize]
			tag, kind, count, value := order.Uint16(entry), order.Uint16(entry[2:]), order.Uint32(entry[4:]), order.Uint32(entry[8:])
			switch {
			case tag == tagExifFolder:
				read(value, depth+1)
			case tag == tagGPSFolder:
				if int(value)+2 <= len(tiff) && order.Uint16(tiff[value:]) > 1 {
					e.hasGPS = true
				}
			case tag == tagOrientation:
				e.orientation = order.Uint16(entry[8:])
			case kind == typeASCII && count > 4 && uint64(value)+uint64(count) <= uint64(len(tiff)):
				e.text[tag] = strings.TrimRight(string(tiff[value:value+count]), "\x00 ")
			}
		}
	}
	read(order.Uint32(tiff[4:]), 0)
	return e
}

// newEXIF writes made-up details of the kinds that the original has.
func (m *Anonymizer) newEXIF(original []byte) []byte {
	if original == nil {
		return nil
	}
	old := readEXIF(original)
	type entry struct {
		tag, kind uint16
		count     uint32
		data      []byte
	}
	order := binary.LittleEndian
	ascii := func(tag uint16, s string) entry {
		return entry{tag, typeASCII, uint32(len(s) + 1), append([]byte(s), 0)} //nolint:gosec // short
	}
	made := map[uint16]string{tagMake: "Examplecam", tagModel: "Examplecam 100", tagSoftware: "Example 1.0",
		tagOffset: "-05:00", tagOffsetOrig: "-05:00", tagOffsetDigit: "-05:00"}
	copied := func(tags ...uint16) []entry {
		var entries []entry
		for _, tag := range tags {
			was, ok := old.text[tag]
			if !ok {
				continue
			}
			value, known := made[tag]
			if t, err := time.Parse(exifLayout, was); err == nil {
				value = m.moveTime(t).Format(exifLayout)
			} else if !known {
				continue
			}
			entries = append(entries, ascii(tag, value))
		}
		return entries
	}
	folder := func(entries []entry, at uint32) []byte {
		const next = 4
		out := order.AppendUint16(nil, uint16(len(entries)))      //nolint:gosec // a handful
		extraAt := at + 2 + uint32(len(entries)*entrySize) + next //nolint:gosec
		var extra []byte
		for _, e := range entries {
			out = order.AppendUint16(out, e.tag)
			out = order.AppendUint16(out, e.kind)
			out = order.AppendUint32(out, e.count)
			if len(e.data) <= next {
				out = append(out, append(bytes.Clone(e.data), make([]byte, next-len(e.data))...)...)
				continue
			}
			out = order.AppendUint32(out, extraAt+uint32(len(extra))) //nolint:gosec
			extra = append(extra, e.data...)
		}
		return append(order.AppendUint32(out, 0), extra...)
	}
	pointer := func(tag uint16, at uint32) entry { return entry{tag, typeLong, 1, order.AppendUint32(nil, at)} }

	var first []entry
	if old.orientation > 0 {
		o := order.AppendUint16(nil, old.orientation)
		first = append(append(copied(tagMake, tagModel), entry{tagOrientation, typeShort, 1, o}), copied(tagSoftware, tagDateTime)...)
	} else {
		first = copied(tagMake, tagModel, tagSoftware, tagDateTime)
	}
	second := copied(tagOriginal, tagDigitized, tagOffset, tagOffsetOrig, tagOffsetDigit)
	var third []entry
	if old.hasGPS {
		r := m.stream("gps", string(original))
		degrees := func(limit int) []byte {
			var b []byte
			for _, n := range []int{1 + r.intn(limit), r.intn(60), r.intn(60)} { //nolint:mnd
				b = order.AppendUint32(order.AppendUint32(b, uint32(n)), 1) //nolint:gosec // small and positive
			}
			return b
		}
		third = []entry{ascii(1, "N"), {2, typeRational, 3, degrees(54)}, ascii(3, "W"), {4, typeRational, 3, degrees(108)}} //nolint:mnd
	}
	const start = 8
	first = append(first, pointer(tagExifFolder, 0), pointer(tagGPSFolder, 0))
	if old.hasGPS {
		secondAt := start + uint32(len(folder(first, start)))       //nolint:gosec
		thirdAt := secondAt + uint32(len(folder(second, secondAt))) //nolint:gosec
		first[len(first)-2] = pointer(tagExifFolder, secondAt)
		first[len(first)-1] = pointer(tagGPSFolder, thirdAt)
		return exifFile(order, folder(first, start), folder(second, secondAt), folder(third, thirdAt))
	}
	first = first[:len(first)-1]
	secondAt := start + uint32(len(folder(first, start))) //nolint:gosec
	first[len(first)-1] = pointer(tagExifFolder, secondAt)
	return exifFile(order, folder(first, start), folder(second, secondAt))
}

func exifFile(order binary.AppendByteOrder, folders ...[]byte) []byte {
	const magic, firstAt = 42, 8
	out := append([]byte("Exif\x00\x00II"), order.AppendUint16(nil, magic)...)
	out = order.AppendUint32(out, firstAt)
	return append(out, bytes.Join(folders, nil)...)
}
