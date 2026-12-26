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

package facebook

import (
	"net"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// These functions return the same values for a page as we'd get from its JSON file.

// The content of a post is a list of slots. One with only a list of lines is what the person
// wrote, and in the others, the photos, links, etc. are nested more deeply:
//
//	<div class="_2pin"><div>Happy birthday!</div><div>Updated Sep 13, 2020 5:26:40 am</div></div>
//	<div class="_2pin"><div><div><a href="https://example.com">https://example.com</a></div></div></div>
func htmlPosts(page *HTMLPage) []fbPost {
	var posts []fbPost
	for _, block := range page.Blocks {
		var slots []*html.Node
		for _, node := range block.content {
			slots = append(slots, findNodes(node, isHTMLSlot)...)
		}
		if len(slots) == 0 {
			slots = block.content
		}

		post := fbPost{Title: block.Header, Timestamp: unixSeconds(block.Time)}
		for _, slot := range slots {
			text, attachments := htmlPostSlot(page, slot, block)
			if text != "" {
				if len(post.Data) == 0 {
					post.Data = []fbPostData{{Post: text}}
				} else {
					attachments = append(attachments, fbAttachment{Text: text})
				}
			}
			if len(attachments) > 0 {
				post.Attachments = append(post.Attachments, fbAttachmentGroup{Data: attachments})
			}
		}

		// some posts have nothing left to show, like when what they shared was deleted
		if post.Title != "" || len(post.Data) > 0 || len(post.Attachments) > 0 {
			posts = append(posts, post)
		}
	}
	return posts
}

func htmlPostSlot(page *HTMLPage, slot *html.Node, block HTMLBlock) (text string, attachments []fbAttachment) {
	for _, media := range page.media(slot, block.Header) {
		attachments = append(attachments, fbAttachment{Media: media.archiveMedia(block.Time, page.reader.Zone)})
	}
	if place, ok := htmlPlace(nodeText(slot, skipHTMLMedia)); ok {
		return "", append(attachments, place)
	}
	if len(attachments) > 0 {
		return "", attachments // if there is text, it's about the media, and in there already
	}

	var lines []string
	for node := range slot.ChildNodes() {
		nodeLines := nodeText(node, nil)
		switch link := findNode(node, isRemoteLink); {
		case nodeLines == "" || isHTMLUpdateNote(nodeLines) || findNode(node, isPageLink) != nil:
		case node.DataAtom != atom.Div || isLeafDiv(node):
			lines = append(lines, nodeLines)
		case link != nil:
			var attachment fbAttachment
			attachment.ExternalContext.URL = attr(link, "href")
			attachment.ExternalContext.Name = nodeLines
			attachments = append(attachments, attachment)
		default:
			attachments = append(attachments, fbAttachment{Text: nodeLines})
		}
	}
	return strings.Join(lines, "\n"), attachments
}

func isPageLink(n *html.Node) bool {
	return n.DataAtom == atom.A && isLocalPage(attr(n, "href"))
}

// "Place: Lake House (43.1, -89.4)", with the first word in the language of the account
var htmlPlacePattern = regexp.MustCompile(`^[^:\n]+: (.*?) ?\((-?\d+(?:\.\d+)?), ?(-?\d+(?:\.\d+)?)\)$`)

func htmlPlace(text string) (fbAttachment, bool) {
	var attachment fbAttachment
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		name, isPlace := strings.CutPrefix(line, "Place: ")
		if match := htmlPlacePattern.FindStringSubmatch(line); match != nil {
			name, isPlace = match[1], true
			attachment.Place.Coordinate.Latitude, _ = strconv.ParseFloat(match[2], 64)
			attachment.Place.Coordinate.Longitude, _ = strconv.ParseFloat(match[3], 64)
		}
		if !isPlace {
			continue
		}
		attachment.Place.Name = name
		if i+1 < len(lines) {
			if _, address, ok := strings.Cut(lines[i+1], ": "); ok {
				attachment.Place.Address = address
			}
		}
		return attachment, true
	}
	return attachment, false
}

func htmlPhotosOrVideos(page *HTMLPage) []fbArchiveMedia {
	var medias []fbArchiveMedia
	for _, block := range page.Blocks {
		blockMedia := block.Media()
		for _, media := range blockMedia {
			archiveMedia := media.archiveMedia(block.Time, page.reader.Zone)
			if archiveMedia.Description == "" && block.Header != page.Title {
				archiveMedia.Description = block.Header
			}
			medias = append(medias, archiveMedia)
		}
		if len(blockMedia) == 0 && !slices.ContainsFunc(block.content, func(n *html.Node) bool { return findNode(n, isPageLink) != nil }) {
			medias = append(medias, fbArchiveMedia{}) // for the report; if it links to a page, it's an album, which we get from that page
		}
	}
	return medias
}

func htmlAlbum(page *HTMLPage) fbAlbumMeta {
	return fbAlbumMeta{Name: page.Title, Description: page.Description, Photos: htmlPhotosOrVideos(page)}
}

// archiveMedia returns the media with what the page says about it. Labels in a language
// that we don't know are skipped, but of those that matter, only the date can be.
func (m HTMLMedia) archiveMedia(created time.Time, zone *time.Location) fbArchiveMedia {
	media := fbArchiveMedia{
		URI:               m.URI,
		CreationTimestamp: unixSeconds(created),
		Title:             m.Title,
		Description:       m.Description,
	}
	if len(m.Details) == 0 {
		return media
	}
	var exif fbEXIFData
	exif.Latitude, exif.Longitude = m.Coordinates()
	for _, detail := range m.Details {
		number, _ := strconv.Atoi(detail.Value)
		switch strings.ToLower(detail.Label) {
		case "taken", "date taken":
			taken, err := parseHTMLTime(detail.Value, zone)
			if err == nil {
				exif.TakenTimestamp = unixSeconds(taken)
			}
		case "modified", "date modified":
			modified, err := parseHTMLTime(detail.Value, zone)
			if err == nil {
				exif.ModifiedTimestamp = unixSeconds(modified)
			}
		case "camera make":
			exif.CameraMake = detail.Value
		case "camera model":
			exif.CameraModel = detail.Value
		case "exposure":
			exif.Exposure = detail.Value
		case "f-stop":
			exif.FStop = detail.Value
		case "focal length":
			exif.FocalLength = detail.Value
		case "iso", "iso speed":
			exif.ISO = number
		case "orientation":
			exif.Orientation = number
		case "original width":
			exif.OriginalWidth = number
		case "original height":
			exif.OriginalHeight = number
		case "upload ip", "upload ip address", "ip address":
			exif.UploadIP = detail.Value
		}
	}
	media.MediaMetadata.PhotoMetadata = &fbPhotoMetadata{EXIFData: []fbEXIFData{exif}}
	return media
}

var (
	htmlLatitude  = regexp.MustCompile(`(?i)^(latit|breitengrad|breedtegraad|zeměpisná šířka)`)
	htmlLongitude = regexp.MustCompile(`(?i)^(longit|längengrad|lengtegraad|zeměpisná délka)`)
)

// Coordinates returns where the media was made, or zeros if that isn't known.
func (m HTMLMedia) Coordinates() (latitude, longitude float64) {
	for _, detail := range m.Details {
		number, err := strconv.ParseFloat(detail.Value, 64)
		if err != nil {
			continue
		}
		switch {
		case htmlLatitude.MatchString(detail.Label):
			latitude = number
		case htmlLongitude.MatchString(detail.Label):
			longitude = number
		}
	}
	return latitude, longitude
}

func htmlTaggedPlaces(page *HTMLPage) []fbTaggedPlace {
	places := make([]fbTaggedPlace, 0, len(page.Blocks))
	for _, block := range page.Blocks {
		var place fbTaggedPlace
		for _, detail := range block.Details() {
			label := fbLabelValue{Label: detail.Label, Value: detail.Value}
			if ts, err := parseHTMLTime(detail.Value, page.reader.Zone); err == nil {
				label.TimestampValue = int(ts.Unix())
			}
			place.LabelValues = append(place.LabelValues, label)
		}
		places = append(places, place)
	}
	return places
}

func htmlCheckIns(page *HTMLPage) []fbCheckIn {
	checkIns := make([]fbCheckIn, 0, len(page.Blocks))
	for _, block := range page.Blocks {
		checkIn := fbCheckIn{Timestamp: int(unixSeconds(block.Time))}
		place := fbLabelValue{Label: "Place tags"}
		for _, detail := range block.Details() {
			if detail.Label == "Message" {
				checkIn.LabelValues = append(checkIn.LabelValues, fbLabelValue{Label: detail.Label, Value: detail.Value})
				continue
			}
			place.Dict = append(place.Dict, fbLabel(detail))
		}
		checkIn.LabelValues = append(checkIn.LabelValues, place)
		checkIns = append(checkIns, checkIn)
	}
	return checkIns
}

// The labels in the profile are in the language of the account. We only
// need to know them for what identifies the person.
var (
	htmlNameLabels     = []string{"name", "nombre", "nome", "nom", "naam", "jméno"}
	htmlUsernameLabels = []string{"username", "nombre de usuario", "nome de usuário", "nome de utilizador", "nom d’utilisateur", "nom d'utilisateur", "nutzername", "benutzername", "nome utente", "gebruikersnaam", "uživatelské jméno"}

	facebookProfileLink = regexp.MustCompile(`^https?://(?:www\.|m\.)?facebook\.com/([A-Za-z0-9.]+)/?$`)
)

func htmlProfile(page *HTMLPage) []profileInfo {
	var info profileInfo
	for _, block := range page.Blocks {
		for _, detail := range block.Details() {
			label := strings.ToLower(detail.Label)
			lines := strings.Split(detail.Value, "\n")
			switch {
			case slices.Contains(htmlNameLabels, label) && info.Name.FullName == "":
				info.Name.FullName = lines[0]
			case slices.Contains(htmlUsernameLabels, label):
				info.Username = lines[0]
			case label == "birthday":
				if date, err := time.Parse(time.DateOnly, ParseHTMLDate(lines[0])); err == nil {
					info.Birthday = fbDate{Year: date.Year(), Month: int(date.Month()), Day: date.Day()}
				}
			case label == "gender":
				info.Gender.Pronoun = lines[0]
			case label == "hometown":
				info.Hometown.Name = lines[0]
			case label == "emails" || label == "email" || label == "email addresses":
				for _, line := range lines {
					if strings.Contains(line, "@") && !strings.Contains(line, " ") {
						info.Emails.Emails = append(info.Emails.Emails, line)
					}
				}
			case label == "websites":
				for _, line := range lines {
					info.Websites = append(info.Websites, fbWebsite{Address: line})
				}
			}
			if match := facebookProfileLink.FindStringSubmatch(detail.Value); match != nil && info.Username == "" {
				info.Username = match[1]
			}
		}
	}
	if info.Name.FullName == "" {
		info.Name.FullName = page.reader.Owner // from the header or footer
	}
	return []profileInfo{info}
}

func htmlThread(page *HTMLPage) fbMessengerThread {
	thread := fbMessengerThread{Title: page.Title, Messages: []fbMessage{}}
	var participants, senders []string

	for _, block := range page.Blocks {
		if !block.HasTime && len(block.content) == 0 {
			if names := htmlParticipants(block.Header); names != nil {
				participants = names
			}
			continue // others are about the conversation, like its invitation link
		}

		message := fbMessage{
			SenderName:  block.Header,
			TimestampMS: unixSeconds(block.Time) * time.Second.Milliseconds(),
			Content:     htmlMessageText(block),
			Reactions:   htmlReactions(block),
		}
		for _, media := range block.Media() {
			message.Photos = append(message.Photos, fbArchiveMedia{URI: media.URI})
		}
		thread.Messages = append(thread.Messages, message)
		if message.SenderName != "" && !slices.Contains(senders, message.SenderName) {
			senders = append(senders, message.SenderName)
		}
	}
	spreadTimes(thread.Messages)

	// Only groups have a list of participants. In other conversations it's the owner
	// and one other person, who is also the title.
	if participants == nil {
		participants = senders
		owner := page.reader.Owner
		if len(participants) < 2 && owner != "" && !slices.Contains(participants, owner) {
			participants = append(participants, owner)
		}
		if len(participants) < 2 && page.Title != "" && !slices.Contains(participants, page.Title) {
			participants = append(participants, page.Title)
		}
	}
	for _, name := range participants {
		thread.Participants = append(thread.Participants, fbParticipant{Name: name})
	}
	return thread
}

// spreadTimes puts messages with the same time a millisecond apart. Pages show times without
// fractions of a second, on Instagram even without seconds, and without this the messages would
// lose their order, and of two that have the same text, one would be taken for a duplicate.
func spreadTimes(messages []fbMessage) {
	if len(messages) == 0 {
		return
	}
	ordered := messages
	if messages[0].TimestampMS >= messages[len(messages)-1].TimestampMS { // the newest is first
		ordered = slices.Clone(messages)
		slices.Reverse(ordered)
	}
	var last, count int64
	for i := range ordered {
		ts := ordered[i].TimestampMS
		if ts == 0 {
			continue
		}
		if ts != last {
			last, count = ts, 0
		}
		ordered[i].TimestampMS += count
		if count < time.Second.Milliseconds()-1 {
			count++
		}
	}
	if &ordered[0] != &messages[0] {
		slices.Reverse(ordered)
		copy(messages, ordered)
	}
}

var (
	htmlParticipantsLabel = regexp.MustCompile(`(?i)^(partic|teilnehm|deelnem|účastn)[^:]*:\s*`)
	htmlLastParticipant   = regexp.MustCompile(` (?:and|et|y|e|und|en|a) `)
)

// htmlParticipants returns the names in a text like "Participants: Rosa Ellis, Bob and Ann",
// or nil if it's something else.
func htmlParticipants(text string) []string {
	label := htmlParticipantsLabel.FindString(text)
	if label == "" {
		return nil
	}
	names := strings.Split(text[len(label):], ", ")
	last := names[len(names)-1]
	if matches := htmlLastParticipant.FindAllStringIndex(last, -1); matches != nil {
		match := matches[len(matches)-1]
		names = append(names[:len(names)-1], last[:match[0]], last[match[1]:])
	}
	return names
}

func htmlMessageText(block HTMLBlock) string {
	var text string
	var links []string
	for _, node := range block.content {
		text = strings.TrimSpace(text + "\n" + nodeText(node, func(n *html.Node) bool {
			return n.DataAtom == atom.Ul || skipHTMLMedia(n)
		}))
		for _, link := range findAllNodes(node, isRemoteLink) {
			links = append(links, attr(link, "href"))
		}
	}

	var lines []string
	for line := range strings.SplitSeq(text, "\n") {
		if _, value, ok := strings.Cut(line, ": "); ok && net.ParseIP(value) != nil {
			continue // "IP address: 192.0.2.1", from which the message was sent
		}
		lines = append(lines, line)
	}
	text = strings.TrimSpace(strings.Join(lines, "\n"))

	for _, link := range links {
		if !strings.Contains(text, link) {
			text += "\n\n" + link
		}
	}
	return text
}

func htmlReactions(block HTMLBlock) []fbReaction {
	var reactions []fbReaction
	for _, node := range block.content {
		for _, li := range findAllNodes(node, isTag(atom.Li)) {
			text := nodeText(li, func(n *html.Node) bool { // "(Apr 23, 2022 5:32 pm)"
				inside, ok := strings.CutPrefix(nodeText(n, nil), "(")
				return ok && n.DataAtom == atom.Span && strings.HasSuffix(inside, ")")
			})
			nameStart := strings.IndexFunc(text, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) })
			if nameStart < 0 {
				continue
			}
			reactions = append(reactions, fbReaction{
				Reaction: strings.TrimSpace(text[:nameStart]),
				Actor:    text[nameStart:],
			})
		}
	}
	return reactions
}

func unixSeconds(ts time.Time) int64 {
	if ts.IsZero() {
		return 0
	}
	return ts.Unix()
}
