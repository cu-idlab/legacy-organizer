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
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

//go:embed handoff
var handoffAssets embed.FS

var handoffTemplates = template.Must(template.New("").Funcs(template.FuncMap{
	"count": handoffCount,
	"many":  handoffMany,
	"bytes": humanBytes,
}).ParseFS(handoffAssets, "handoff/*.html"))

const (
	handoffDateFormat     = "January 2, 2006"
	handoffTimeFormat     = "3:04 PM"
	handoffDateTimeFormat = handoffDateFormat + ", " + handoffTimeFormat
)

// How much goes on a page, so that old computers can show it.
const (
	handoffPhotosPerPage   = 240
	handoffPostsPerPage    = 100
	handoffMessagesPerPage = 500
	handoffEmailsPerPage   = 200
	handoffOthersPerPage   = 500
)

// handoffPage is what the templates get.
type handoffPage struct {
	Title   string
	Name    string // of the person whose archive it is; may be empty
	Info    HandoffInfo
	Section string // file name of the page in the menu that this one belongs to
	Menu    []handoffMenuEntry
	Pages   string // path to the folder of pages from this page
	Root    string // path to the package from this page
	Up      *handoffMenuEntry
	Content any

	Previous, Next string // file names, if it is split into multiple pages
	Number, Total  int
}

type handoffMenuEntry struct {
	Title, Page, Summary string
}

// handoffPagesWriter writes the web pages of a package.
type handoffPagesWriter struct {
	a      *handoffArchive
	w      *handoffWriter
	job    *ActiveJob
	menu   []handoffMenuEntry
	search handoffSearchWriter
}

func (a *handoffArchive) writePages(job *ActiveJob, w *handoffWriter) error {
	a.info.Created = time.Now()
	pw := &handoffPagesWriter{a: a, w: w, job: job}
	pw.search.w = w
	pw.makeMenu()

	for _, asset := range []string{"style.css", "script.js"} {
		content, err := handoffAssets.ReadFile("handoff/" + asset)
		if err != nil {
			return err
		}
		if err := w.createFrom(path.Join(handoffPagesDir, asset), content); err != nil {
			return err
		}
	}

	for _, write := range []func() error{
		pw.writeGallery,
		pw.writeAlbums,
		pw.writeFolders,
		pw.writePosts,
		pw.writeConversations,
		pw.writeEmails,
		pw.writePeople,
		pw.writeOther,
		pw.writeSearch,
		pw.writeAbout,
		pw.writeStart,
	} {
		if err := write(); err != nil {
			return fmt.Errorf("writing pages: %w", err)
		}
	}
	return nil
}

func (pw *handoffPagesWriter) makeMenu() {
	info := pw.a.info
	add := func(show bool, title, page, summary string) {
		if show {
			pw.menu = append(pw.menu, handoffMenuEntry{title, page, summary})
		}
	}
	add(len(pw.a.gallery) > 0, "Photos and videos", "photos.html", info.gallerySummary())
	add(info.Folders > 0, "Folders", "folders.html", handoffMany(info.FolderFiles, "file")+" in "+handoffMany(info.Folders, "folder"))
	add(info.Albums > 0, "Albums", "albums.html", handoffMany(info.Albums, "album"))
	add(info.Posts > 0, "Posts", "posts.html", handoffMany(info.Posts, "post"))
	add(info.Messages > 0, "Messages", "messages.html",
		handoffMany(info.Messages, "message")+" in "+handoffMany(info.Conversations, "conversation"))
	add(info.Emails > 0, "Email", "email.html", handoffMany(info.Emails, "email"))
	add(info.People > 0, "People", "people.html", handoffMany(info.People, "person"))
	add(info.Other > 0 || info.Places > 0, "Everything else", "other.html", handoffMany(info.Other+info.Places, "record"))
}

func (info HandoffInfo) gallerySummary() string {
	var parts []string
	if info.Photos > 0 {
		parts = append(parts, handoffMany(info.Photos, "photo"))
	}
	if info.Videos > 0 {
		parts = append(parts, handoffMany(info.Videos, "video"))
	}
	if info.Audio > 0 {
		parts = append(parts, handoffMany(info.Audio, "recording"))
	}
	return handoffList(parts)
}

// page writes a page to the pages folder using the named template.
func (pw *handoffPagesWriter) page(filename, tmpl string, p handoffPage) error {
	p.Root = "../"
	return pw.render(path.Join(handoffPagesDir, filename), tmpl, p)
}

func (pw *handoffPagesWriter) render(filename, tmpl string, p handoffPage) error {
	p.Name = pw.a.name
	p.Menu = pw.menu
	p.Info = pw.a.info
	return pw.w.create(filename, func(out io.Writer) error {
		return handoffTemplates.ExecuteTemplate(out, tmpl, p)
	})
}

// paginated writes items to as many pages as it takes. The file names start with
// base. The content of each page is made by content, which is given the file name.
func paginated[T any](pw *handoffPagesWriter, base, tmpl string, p handoffPage, items []T, perPage int,
	content func(filename string, items []T) (any, error)) error {
	filename := func(number int) string {
		if number == 1 {
			return base + ".html"
		}
		return fmt.Sprintf("%s-%d.html", base, number)
	}
	p.Total = (len(items) + perPage - 1) / perPage
	for chunk := range slices.Chunk(items, perPage) {
		if err := pw.job.Continue(); err != nil {
			return err
		}
		p.Number++
		p.Previous, p.Next = "", ""
		if p.Number > 1 {
			p.Previous = filename(p.Number - 1)
		}
		if p.Number < p.Total {
			p.Next = filename(p.Number + 1)
		}
		var err error
		if p.Content, err = content(filename(p.Number), chunk); err != nil {
			return err
		}
		if err := pw.page(filename(p.Number), tmpl, p); err != nil {
			return err
		}
	}
	return nil
}

// handoffYear is a group of things from the same year.
type handoffYear[T any] struct {
	Title string
	Base  string // file name of its first page, without extension
	Items []T
}

func (y handoffYear[T]) Page() string { return y.Base + ".html" }

// groupByYear splits sorted items by year. Those without a date come last.
func groupByYear[T any](prefix string, items []T, when func(T) time.Time) []handoffYear[T] {
	byYear := make(map[int]*handoffYear[T])
	var undated handoffYear[T]
	for _, item := range items {
		t := when(item)
		if t.IsZero() {
			undated.Items = append(undated.Items, item)
			continue
		}
		year := byYear[t.Year()]
		if year == nil {
			title := strconv.Itoa(t.Year())
			year = &handoffYear[T]{Title: title, Base: prefix + title}
			byYear[t.Year()] = year
		}
		year.Items = append(year.Items, item)
	}
	years := make([]handoffYear[T], 0, len(byYear)+1)
	for _, year := range byYear {
		years = append(years, *year)
	}
	slices.SortFunc(years, func(x, y handoffYear[T]) int { return strings.Compare(x.Title, y.Title) })
	if len(undated.Items) > 0 {
		undated.Title, undated.Base = handoffNoDateDir, prefix+"no-date"
		years = append(years, undated)
	}
	return years
}

// handoffTile is a year or an album to choose from.
type handoffTile struct {
	Title, Page, Summary, Preview string
}

// handoffFileView is a file as shown on a page.
type handoffFileView struct {
	ID       string // to link to it
	Kind     string // "photo", "video", "audio", or "file"
	Name     string
	Href     string // the original
	View     string // what to show when it is opened; same as Href if a browser can show that
	Preview  string
	Alt      string
	Date     string
	Caption  string
	Sources  string
	People   string
	Albums   []handoffMenuEntry
	Folders  []handoffMenuEntry
	Moving   string // moving version of the photo
	Size     string
	Missing  bool
	Location string // where the original is, for finding it in the folder
}

func (pw *handoffPagesWriter) fileView(f *handoffFile, it *handoffItem) handoffFileView {
	v := handoffFileView{
		Kind:     "file",
		Name:     f.displayName(),
		Href:     "../" + handoffURL(f.dest),
		Preview:  f.preview,
		Size:     humanBytes(f.size),
		Location: f.dest,
		Date:     it.dateText(),
	}
	if it.filename != "" {
		v.Name = it.filename
	}
	v.View = v.Href
	if f.viewable != "" {
		v.View = f.viewable
	}
	switch {
	case f.isType("image/"):
		v.Kind = "photo"
	case f.isType("video/"):
		v.Kind = "video"
	case f.isType("audio/"):
		v.Kind = "audio"
	}

	var sources []string
	var people []string
	for _, item := range f.items {
		if v.Caption == "" {
			v.Caption = item.caption
		}
		if !slices.Contains(sources, item.source) {
			sources = append(sources, item.source)
		}
		for _, attrID := range item.depicts {
			if name := pw.a.nameOf(attrID); name != "" && !slices.Contains(people, name) {
				people = append(people, name)
			}
		}
		for _, child := range item.children {
			if child.motion && child.file != nil {
				v.Moving = "../" + handoffURL(child.file.dest)
			}
		}
	}
	v.Sources, v.People = handoffList(sources), handoffList(people)
	for _, album := range f.albums {
		v.Albums = append(v.Albums, handoffMenuEntry{Title: album.name, Page: album.page})
	}

	for _, folder := range f.folders {
		v.Folders = append(v.Folders, handoffMenuEntry{Title: folder.title(), Page: folder.page})
	}

	// describe it only with what we know
	switch {
	case v.Caption != "":
		v.Alt = v.Caption
	case v.Date != "":
		v.Alt = strings.ToUpper(v.Kind[:1]) + v.Kind[1:] + " from " + v.Date
	default:
		v.Alt = strings.ToUpper(v.Kind[:1]) + v.Kind[1:] + " without a date, " + v.Name
	}
	return v
}

func (pw *handoffPagesWriter) writeGallery() error {
	for i, album := range pw.a.albums {
		album.page = fmt.Sprintf("album-%d.html", i+1)
	}
	for i, folder := range pw.a.folders {
		folder.page = fmt.Sprintf("folder-%d.html", i+1)
	}
	if len(pw.a.gallery) == 0 {
		return nil
	}

	years := groupByYear("photos-", pw.a.gallery, func(f *handoffFile) time.Time { return f.best().time })
	tiles := make([]handoffTile, 0, len(years))
	for _, year := range years {
		tiles = append(tiles, galleryTile(year.Title, year.Page(), year.Items))
	}
	if err := pw.page("photos.html", "tiles.html", handoffPage{Title: "Photos and videos", Section: "photos.html", Content: tiles}); err != nil {
		return err
	}

	for _, year := range years {
		p := handoffPage{Title: "Photos and videos: " + year.Title, Section: "photos.html", Up: &handoffMenuEntry{Title: "All years", Page: "photos.html"}}
		err := paginated(pw, year.Base, "gallery.html", p, year.Items, handoffPhotosPerPage, func(filename string, files []*handoffFile) (any, error) {
			views := make([]handoffFileView, 0, len(files))
			for i, f := range files {
				v := pw.fileView(f, f.best())
				v.ID = fmt.Sprintf("p%d", i+1)
				f.page = filename + "#" + v.ID
				for _, it := range f.items {
					if it.page == "" {
						it.page = f.page
					}
				}
				views = append(views, v)
				albums := make([]string, 0, len(f.albums)+len(f.folders))
				for _, album := range f.albums {
					albums = append(albums, album.name)
				}
				for _, folder := range f.folders {
					albums = append(albums, folder.title())
				}
				label := "Photo"
				if v.Kind != "photo" {
					label = strings.ToUpper(v.Kind[:1]) + v.Kind[1:]
				}
				err := pw.search.add(handoffSearchEntry{
					Page: f.page, Kind: label, Date: v.Date, Title: v.Name,
					Text: strings.Join(slices.Concat([]string{v.Caption, v.People}, albums), " "),
				})
				if err != nil {
					return nil, err
				}
			}
			return views, nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func galleryTile(title, page string, files []*handoffFile) handoffTile {
	tile := handoffTile{Title: title, Page: page}
	var photos, videos, audio int
	for _, f := range files {
		if tile.Preview == "" {
			tile.Preview = f.preview
		}
		switch {
		case f.isType("video/"):
			videos++
		case f.isType("audio/"):
			audio++
		default:
			photos++
		}
	}
	tile.Summary = HandoffInfo{Photos: photos, Videos: videos, Audio: audio}.gallerySummary()
	return tile
}

func (pw *handoffPagesWriter) writeAlbums() error {
	if len(pw.a.albums) == 0 {
		return nil
	}
	tiles := make([]handoffTile, 0, len(pw.a.albums))
	for _, album := range pw.a.albums {
		if album.name == "" {
			album.name = "Album without a name"
		}
		tile := galleryTile(album.name, album.page, album.files)
		tile.Summary += ", from " + album.source
		tiles = append(tiles, tile)
	}
	if err := pw.page("albums.html", "tiles.html", handoffPage{Title: "Albums", Section: "albums.html", Content: tiles}); err != nil {
		return err
	}
	for _, album := range pw.a.albums {
		p := handoffPage{Title: "Album: " + album.name, Section: "albums.html", Up: &handoffMenuEntry{Title: "All albums", Page: "albums.html"}}
		err := paginated(pw, strings.TrimSuffix(album.page, ".html"), "gallery.html", p, album.files, handoffPhotosPerPage, func(_ string, files []*handoffFile) (any, error) {
			views := make([]handoffFileView, 0, len(files))
			for i, f := range files {
				v := pw.fileView(f, f.best())
				v.ID = fmt.Sprintf("p%d", i+1)
				views = append(views, v)
			}
			return views, nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (pw *handoffPagesWriter) writeFolders() error {
	if len(pw.a.folders) == 0 {
		return nil
	}
	tiles := make([]handoffTile, 0, len(pw.a.folders))
	for _, folder := range pw.a.folders {
		tile := handoffTile{Title: folder.title(), Page: folder.page, Summary: handoffMany(len(folder.items), "file")}
		for _, it := range folder.items {
			if it.file.preview != "" {
				tile.Preview = it.file.preview
				break
			}
		}
		tiles = append(tiles, tile)
	}
	if err := pw.page("folders.html", "tiles.html", handoffPage{Title: "Folders", Section: "folders.html", Content: tiles}); err != nil {
		return err
	}
	for _, folder := range pw.a.folders {
		p := handoffPage{Title: "Folder: " + folder.title(), Section: "folders.html", Up: &handoffMenuEntry{Title: "All folders", Page: "folders.html"}}
		err := paginated(pw, strings.TrimSuffix(folder.page, ".html"), "gallery.html", p, folder.items, handoffPhotosPerPage, func(filename string, items []*handoffItem) (any, error) {
			views := make([]handoffFileView, 0, len(items))
			for i, it := range items {
				v := pw.fileView(it.file, it)
				v.ID = fmt.Sprintf("p%d", i+1)
				views = append(views, v)
				if it.page != "" {
					continue // it's in the gallery, so it can already be found
				}
				it.page = filename + "#" + v.ID
				err := pw.search.add(handoffSearchEntry{Page: it.page, Kind: "File", Date: v.Date, Title: v.Name, Text: folder.title()})
				if err != nil {
					return nil, err
				}
			}
			return views, nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// handoffItemView is a post, message, email, or another item as shown on a page.
type handoffItemView struct {
	ID        string
	Day       string // set if it is the first of its day on the page
	Date      string
	Author    string
	Own       bool // written by the person whose archive it is
	To, Cc    string
	Title     string
	Caption   string
	Text      string
	Where     string // of an event
	URL       string
	Formatted string // page with the original formatting
	Files     []handoffFileView
	Reactions []string
	Source    string
	Kind      string
}

func (pw *handoffPagesWriter) itemView(it *handoffItem, texts map[uint64]string) (handoffItemView, error) {
	v := handoffItemView{
		ID:      fmt.Sprintf("i%d", it.id),
		Date:    it.dateText(),
		Own:     it.attrID != 0 && pw.a.entByAtt[it.attrID] != nil && pw.a.entByAtt[it.attrID].id == handoffOwnerID,
		Author:  pw.a.nameOf(it.attrID),
		To:      pw.a.namesOf(it.to),
		Cc:      pw.a.namesOf(it.cc),
		Title:   it.title,
		Caption: it.caption,
		Text:    strings.TrimSpace(texts[it.id]),
		URL:     it.url,
		Source:  it.source,
		Kind:    it.kindText(),
	}
	if v.Text != "" && strings.HasPrefix(it.dataType, "text/html") {
		formatted, plain, err := sanitizeHandoffHTML(v.Text)
		if err != nil {
			return v, err
		}
		v.Text = plain
		v.Formatted = fmt.Sprintf("formatted/%d.html", it.id)
		if err := pw.w.createFrom(path.Join(handoffPagesDir, v.Formatted), formatted); err != nil {
			return v, err
		}
	}
	for _, detail := range it.details {
		if detail[0] == "Location" {
			v.Where = detail[1]
		}
	}
	for _, r := range it.reactions {
		who := pw.a.nameOf(r.attrID)
		if who == "" {
			who = "Someone"
		}
		v.Reactions = append(v.Reactions, strings.TrimSpace(who+" reacted "+r.value))
	}
	pw.addFiles(&v, it, texts)
	return v, nil
}

// addFiles adds the item's own file, if it has one, and everything attached to it.
func (pw *handoffPagesWriter) addFiles(v *handoffItemView, it *handoffItem, texts map[uint64]string) {
	switch {
	case it.missing:
		v.Files = append(v.Files, handoffFileView{Kind: "file", Name: it.filename, Missing: true})
	case it.file != nil && it.file.role != roleBody && !it.motion:
		v.Files = append(v.Files, pw.fileView(it.file, it))
	}
	for _, child := range it.children {
		if text := strings.TrimSpace(texts[child.id]); text != "" {
			if strings.HasPrefix(child.dataType, "text/html") {
				if _, plain, err := sanitizeHandoffHTML(text); err == nil {
					text = plain
				}
			}
			// some exports store longer posts in pieces, and often repeat a piece
			if !strings.Contains(v.Text, text) {
				v.Text = strings.TrimSpace(v.Text + "\n\n" + text)
			}
		}
		pw.addFiles(v, child, texts)
	}
}

// itemViews prepares items for a page, and adds them to the search.
func (pw *handoffPagesWriter) itemViews(filename string, items []*handoffItem) ([]handoffItemView, error) {
	all := slices.Clone(items)
	for i := 0; i < len(all); i++ {
		all = append(all, all[i].children...)
	}
	texts, err := pw.a.loadTexts(pw.job.Context(), all)
	if err != nil {
		return nil, err
	}
	views := make([]handoffItemView, 0, len(items))
	var lastDay string
	for _, it := range items {
		v, err := pw.itemView(it, texts)
		if err != nil {
			return nil, err
		}
		if !it.time.IsZero() {
			if day := it.time.Format("Monday, " + handoffDateFormat); day != lastDay {
				v.Day, lastDay = day, day
			}
		}
		pw.setPage(it, filename+"#"+v.ID)
		views = append(views, v)

		text := []string{v.Text, v.Caption, v.Where, v.URL}
		for _, f := range v.Files {
			text = append(text, f.Name, f.Caption)
		}
		title := v.Title
		if v.Author != "" {
			title = strings.TrimSuffix(v.Author+": "+title, ": ")
		}
		if v.To != "" {
			title += " (to " + v.To + ")"
		}
		err = pw.search.add(handoffSearchEntry{Page: it.page, Kind: v.Kind, Date: v.Date, Title: title, Text: strings.Join(text, " ")})
		if err != nil {
			return nil, err
		}
	}
	return views, nil
}

func (pw *handoffPagesWriter) setPage(it *handoffItem, page string) {
	it.page = page
	for _, child := range it.children {
		pw.setPage(child, page)
	}
}

// writeByYear writes an index of years, and the pages of each.
func (pw *handoffPagesWriter) writeByYear(title, noun, section, tmpl string, items []*handoffItem, perPage int) error {
	if len(items) == 0 {
		return nil
	}
	base := strings.TrimSuffix(section, ".html")
	years := groupByYear(base+"-", items, func(it *handoffItem) time.Time { return it.time })
	tiles := make([]handoffTile, 0, len(years))
	for _, year := range years {
		tiles = append(tiles, handoffTile{Title: year.Title, Page: year.Page(), Summary: handoffMany(len(year.Items), noun)})
	}
	if err := pw.page(section, "list.html", handoffPage{Title: title, Section: section, Content: tiles}); err != nil {
		return err
	}
	for _, year := range years {
		p := handoffPage{Title: title + ": " + year.Title, Section: section, Up: &handoffMenuEntry{Title: "All years", Page: section}}
		err := paginated(pw, year.Base, tmpl, p, year.Items, perPage, func(filename string, items []*handoffItem) (any, error) {
			return pw.itemViews(filename, items)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (pw *handoffPagesWriter) writePosts() error {
	return pw.writeByYear("Posts", "post", "posts.html", "posts.html", pw.a.posts, handoffPostsPerPage)
}

func (pw *handoffPagesWriter) writeEmails() error {
	return pw.writeByYear("Email", "email", "email.html", "emails.html", pw.a.emails, handoffEmailsPerPage)
}

func (convo *handoffConversation) title() string {
	names := make([]string, 0, len(convo.people))
	for _, ent := range convo.people {
		if ent.name != "" {
			names = append(names, ent.name)
		}
	}
	if len(names) == 0 {
		return "Unknown person"
	}
	return handoffList(names)
}

func (pw *handoffPagesWriter) writeConversations() error {
	if len(pw.a.conversations) == 0 {
		return nil
	}
	tiles := make([]handoffTile, 0, len(pw.a.conversations))
	for i, convo := range pw.a.conversations {
		convo.page = fmt.Sprintf("conversation-%d.html", i+1)
		var sources []string
		for _, it := range convo.items {
			if !slices.Contains(sources, it.source) {
				sources = append(sources, it.source)
			}
		}
		summary := handoffMany(len(convo.items), "message") + " from " + handoffList(sources)
		if span := handoffYears(convo.items[0].time, convo.items[len(convo.items)-1].time); span != "" {
			summary += ", " + span
		}
		tiles = append(tiles, handoffTile{Title: convo.title(), Page: convo.page, Summary: summary})
	}
	if err := pw.page("messages.html", "list.html", handoffPage{Title: "Messages", Section: "messages.html", Content: tiles}); err != nil {
		return err
	}
	for _, convo := range pw.a.conversations {
		p := handoffPage{Title: "Messages with " + convo.title(), Section: "messages.html", Up: &handoffMenuEntry{Title: "All conversations", Page: "messages.html"}}
		err := paginated(pw, strings.TrimSuffix(convo.page, ".html"), "conversation.html", p, convo.items, handoffMessagesPerPage, func(filename string, items []*handoffItem) (any, error) {
			return pw.itemViews(filename, items)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

type handoffPersonView struct {
	ID, Name, Preview string
	Details           [][2]string
	Conversations     []handoffMenuEntry
	Emails            int
}

func (pw *handoffPagesWriter) writePeople() error {
	if pw.a.info.People == 0 {
		return nil
	}
	views := make([]handoffPersonView, 0, pw.a.info.People)
	for _, ent := range pw.a.entities {
		if ent.id == handoffOwnerID || ent.kind != EntityPerson || ent.name == "" {
			continue
		}
		v := handoffPersonView{ID: fmt.Sprintf("person%d", ent.id), Name: ent.name, Emails: ent.emails}
		if f := pw.a.fileFor[ent.picture]; ent.picture != "" && f != nil {
			v.Preview = f.preview
		}
		var text []string
		for _, attr := range ent.attrs {
			if attr.value != ent.name {
				v.Details = append(v.Details, [2]string{handoffLabel(attr.name), attr.value})
				text = append(text, attr.value)
			}
		}
		for _, convo := range ent.convos {
			v.Conversations = append(v.Conversations, handoffMenuEntry{Title: "Messages with " + convo.title(), Page: convo.page, Summary: handoffMany(len(convo.items), "message")})
		}
		views = append(views, v)
		if err := pw.search.add(handoffSearchEntry{Page: "people.html#" + v.ID, Kind: "Person", Title: v.Name, Text: strings.Join(text, " ")}); err != nil {
			return err
		}
	}
	return pw.page("people.html", "people.html", handoffPage{Title: "People", Section: "people.html", Content: views})
}

func (pw *handoffPagesWriter) writeOther() error {
	if len(pw.a.other) == 0 {
		if pw.a.info.Places == 0 {
			return nil
		}
		return pw.page("other.html", "other.html", handoffPage{Title: "Everything else", Section: "other.html"})
	}
	p := handoffPage{Title: "Everything else", Section: "other.html"}
	return paginated(pw, "other", "other.html", p, pw.a.other, handoffOthersPerPage, func(filename string, items []*handoffItem) (any, error) {
		return pw.itemViews(filename, items)
	})
}

func (pw *handoffPagesWriter) writeSearch() error {
	if err := pw.search.flush(); err != nil {
		return err
	}
	return pw.page("search.html", "search.html", handoffPage{Title: "Search", Section: "search.html", Content: pw.search.shards})
}

func (pw *handoffPagesWriter) writeAbout() error {
	return pw.page("about.html", "about.html", handoffPage{Title: "About this archive", Section: "about.html"})
}

func (pw *handoffPagesWriter) writeStart() error {
	p := handoffPage{Title: "Archive", Section: "start"}
	p.Pages = handoffPagesDir + "/"
	if err := pw.render(HandoffStartPage, "start.html", p); err != nil {
		return err
	}
	return pw.w.createFrom(handoffReadMe, []byte(pw.a.readMe()))
}

// handoffSearchEntry is something that can be found. The names are short because there can be many.
type handoffSearchEntry struct {
	Page  string `json:"p"`
	Kind  string `json:"k"`
	Date  string `json:"d,omitempty"`
	Title string `json:"t,omitempty"`
	Text  string `json:"x,omitempty"`
}

// handoffSearchWriter writes what can be searched to a number of scripts. (Browsers
// don't let a page that was opened from a folder read any other kind of file.)
type handoffSearchWriter struct {
	w      *handoffWriter
	buf    bytes.Buffer
	shards int
}

func (sw *handoffSearchWriter) add(entry handoffSearchEntry) error {
	entry.Text = strings.Join(strings.Fields(entry.Text), " ")
	line, err := json.Marshal(entry) // escapes everything that is special to HTML and JavaScript
	if err != nil {
		return err
	}
	if sw.buf.Len() == 0 {
		sw.buf.WriteString("archiveSearch([\n")
	} else {
		sw.buf.WriteString(",\n")
	}
	sw.buf.Write(line)
	const shardSize = 2 * 1024 * 1024
	if sw.buf.Len() > shardSize {
		return sw.flush()
	}
	return nil
}

func (sw *handoffSearchWriter) flush() error {
	if sw.buf.Len() == 0 {
		return nil
	}
	sw.buf.WriteString("\n]);\n")
	sw.shards++
	err := sw.w.createFrom(fmt.Sprintf("%s/search/%d.js", handoffPagesDir, sw.shards), sw.buf.Bytes())
	sw.buf.Reset()
	return err
}

func (a *handoffArchive) nameOf(attrID uint64) string {
	if ent := a.entByAtt[attrID]; ent != nil {
		return ent.name
	}
	return ""
}

func (a *handoffArchive) namesOf(attrIDs []uint64) string {
	names := make([]string, 0, len(attrIDs))
	for _, attrID := range attrIDs {
		if name := a.nameOf(attrID); name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return handoffList(names)
}

func (it *handoffItem) dateText() string {
	switch {
	case it.time.IsZero():
		return ""
	case !it.before.IsZero():
		return handoffFrameText(it.time, it.before)
	case it.approx:
		return "around " + it.time.Format(handoffDateFormat)
	case !it.until.IsZero():
		if it.time.Format(time.DateOnly) == it.until.Format(time.DateOnly) {
			return it.time.Format(handoffDateTimeFormat) + " to " + it.until.Format(handoffTimeFormat)
		}
		return it.time.Format(handoffDateTimeFormat) + " to " + it.until.Format(handoffDateTimeFormat)
	}
	return it.time.Format(handoffDateTimeFormat)
}

// handoffFrameText describes a time that is only known to be
// between two others, as precisely as they are and no more.
func handoffFrameText(from, before time.Time) string {
	const decade = 10
	switch {
	case from.YearDay() == 1 && before.Equal(from.AddDate(1, 0, 0)):
		return strconv.Itoa(from.Year())
	case from.YearDay() == 1 && from.Year()%decade == 0 && before.Equal(from.AddDate(decade, 0, 0)):
		return strconv.Itoa(from.Year()) + "s"
	case from.YearDay() == 1 && before.YearDay() == 1 && before.Year() > from.Year():
		return fmt.Sprintf("%d to %d", from.Year(), before.Year()-1)
	case from.Day() == 1 && before.Equal(from.AddDate(0, 1, 0)):
		return from.Format("January 2006")
	case !before.After(from.AddDate(0, 0, 1)):
		return from.Format(handoffDateFormat)
	}
	return "around " + from.Format(handoffDateFormat)
}

func (it *handoffItem) kindText() string {
	switch it.class {
	case ClassSocial.Name:
		return "Post"
	case "":
		return "Record"
	}
	return handoffLabel(it.class)
}

// handoffLabel turns a name like "phone_number" into "Phone number".
func handoffLabel(name string) string {
	name = strings.ReplaceAll(name, "_", " ")
	if name == "" {
		return ""
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

func handoffYears(from, to time.Time) string {
	switch {
	case from.IsZero() || to.IsZero():
		return ""
	case from.Year() == to.Year():
		return strconv.Itoa(from.Year())
	}
	return fmt.Sprintf("%d to %d", from.Year(), to.Year())
}

// handoffCount writes a number with commas.
func handoffCount(n int) string {
	s := strconv.Itoa(n)
	const group = 3
	for i := len(s) - group; i > 0; i -= group {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func handoffMany(n int, noun string) string {
	switch {
	case n == 1:
	case noun == "person":
		noun = "people"
	default:
		noun += "s"
	}
	return handoffCount(n) + " " + noun
}

func handoffList(parts []string) string {
	switch n := len(parts); n {
	case 0:
		return ""
	case 1:
		return parts[0]
	case 2:
		return parts[0] + " and " + parts[1]
	default:
		return strings.Join(parts[:n-1], ", ") + ", and " + parts[n-1]
	}
}

// handoffURL makes a relative URL of a path with forward slashes.
func handoffURL(name string) string {
	segments := strings.Split(name, "/")
	for i := range segments {
		segments[i] = url.PathEscape(segments[i])
	}
	return strings.Join(segments, "/")
}

// sanitizeHandoffHTML returns a version of an HTML document, such as an email, that is safe to open:
// it can't run scripts, and it doesn't load anything from the Internet, which would tell the sender
// that it was opened. It also returns the text in it.
func sanitizeHandoffHTML(content string) ([]byte, string, error) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(content))
	if err != nil {
		return nil, "", fmt.Errorf("parsing HTML: %w", err)
	}
	doc.Find("script, noscript, iframe, frame, frameset, object, embed, applet, form, base, link, meta, template, video, audio, svg, math").Remove()
	doc.Find("*").Each(func(_ int, sel *goquery.Selection) {
		node := sel.Get(0)
		node.Attr = slices.DeleteFunc(node.Attr, func(attr html.Attribute) bool {
			key := strings.ToLower(attr.Key)
			if strings.HasPrefix(key, "on") || key == "srcdoc" || key == "ping" || key == "background" || key == "srcset" || key == "poster" {
				return true
			}
			switch key {
			case "src":
				return !strings.HasPrefix(strings.ToLower(strings.TrimSpace(attr.Val)), "data:image/")
			case "href", "action", "formaction", "xlink:href":
				u, err := url.Parse(strings.TrimSpace(attr.Val))
				return err != nil || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "mailto" && u.Scheme != "tel")
			}
			return false
		})
	})
	doc.Find("head").PrependHtml(`<meta charset="utf-8">` +
		`<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:">` +
		`<meta name="referrer" content="no-referrer">`)
	formatted, err := doc.Html()
	if err != nil {
		return nil, "", fmt.Errorf("rendering HTML: %w", err)
	}
	if !strings.HasPrefix(strings.ToLower(formatted), "<!doctype") {
		formatted = "<!DOCTYPE html>\n" + formatted
	}

	doc.Find("style, title").Remove()
	var text strings.Builder
	for _, node := range doc.Nodes {
		handoffNodeText(&text, node)
	}
	return []byte(formatted), tidyHandoffText(text.String()), nil
}

func handoffNodeText(out *strings.Builder, node *html.Node) {
	if node.Type == html.TextNode {
		// line breaks in the source mean nothing
		text := strings.Join(strings.Fields(node.Data), " ")
		if text == "" {
			if node.Data != "" {
				out.WriteByte(' ')
			}
			return
		}
		if strings.TrimLeft(node.Data, " \t\r\n") != node.Data {
			out.WriteByte(' ')
		}
		out.WriteString(text)
		if strings.TrimRight(node.Data, " \t\r\n") != node.Data {
			out.WriteByte(' ')
		}
		return
	}
	var before, after string
	if node.Type == html.ElementNode {
		switch node.DataAtom { //nolint:exhaustive // all others are inline
		case atom.Br:
			before = "\n"
		case atom.P, atom.H1, atom.H2, atom.H3, atom.H4, atom.H5, atom.H6, atom.Blockquote, atom.Ul, atom.Ol, atom.Table, atom.Pre:
			before, after = "\n\n", "\n\n"
		case atom.Div, atom.Tr, atom.Li, atom.Hr:
			before, after = "\n", "\n"
		case atom.Td, atom.Th:
			after = " "
		}
	}
	out.WriteString(before)
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		handoffNodeText(out, child)
	}
	out.WriteString(after)
}

// tidyHandoffText removes repeated spaces and more than one empty line in a row.
func tidyHandoffText(text string) string {
	var lines []string
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.Join(strings.Fields(line), " ")
		if line == "" && (len(lines) == 0 || lines[len(lines)-1] == "") {
			continue
		}
		lines = append(lines, line)
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}
