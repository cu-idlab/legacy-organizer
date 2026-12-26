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
	"bytes"
	"io/fs"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/timelinize/timelinize/timeline"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// This file reads the web pages of exports in HTML format, which is what Facebook and
// Instagram give unless one asks for JSON. The folders and file names are the same as in
// JSON, and so is most of what's in them. So we only turn a page into the same values that
// its JSON file would have given us, and the rest of the code doesn't know the difference.
//
// A page is a list of blocks, each with a header, content, and a time:
//
//	<div class="_a6-g">                          2021 -, or <section>
//	  <h2 class="_a6-h _a6-i">Rosa Ellis</h2>       or <div>; the sender, or a title or caption
//	  <div class="_a6-p">...</div>
//	  <footer class="_a6-o">Sep 13, 2020 5:26:40 am</footer>
//	</div>
//
//	<div class="pam uiBoxWhite _2lej">           2018 - 2021
//	  <div class="_2lek">Rosa Ellis</div>
//	  <div class="_2let">...</div>
//	  <div class="_2lem">Sep 13, 2020, 5:26 AM</div>
//	</div>
//
// The class names look random, but have been the same for years, and in both services.

var (
	htmlHeaderClasses = []string{"_a6-h", "_2lek", "_2pio"}
	htmlTimeClasses   = []string{"_a6-o", "_2lem"}
	htmlLabelClasses  = []string{"_a6_q", "_2oao"}
)

// HTMLReader reads the pages of one export.
type HTMLReader struct {
	// The time zone of the times in the pages, which don't say it. If nil,
	// it is found out from the first page that is read.
	Zone *time.Location

	// The name of the owner of the account, if known.
	Owner string

	d      timeline.DirEntry
	report *timeline.ImportReport
}

// NewHTMLReader returns a reader for the pages of an export, which will
// report what it can't read. The zone may be nil if it isn't known.
func NewHTMLReader(d timeline.DirEntry, params timeline.ImportParams, zone *time.Location) *HTMLReader {
	return &HTMLReader{Zone: zone, d: d, report: params.Report}
}

// IsHTML returns whether the file is a page of an export in HTML format.
func IsHTML(fpath string) bool {
	return path.Ext(fpath) == ".html"
}

// HTMLPage is a page of an export.
type HTMLPage struct {
	Title       string
	Description string // only albums have one
	Blocks      []HTMLBlock

	path   string // relative to the root of the export
	base   string // what links in the page are relative to, if it says so
	reader *HTMLReader
}

// HTMLBlock is an entry in a page, such as a message or a post.
type HTMLBlock struct {
	Header  string
	Time    time.Time // zero if there is none, or if it couldn't be read
	HasTime bool      // true even if it couldn't be read

	content []*html.Node
	page    *HTMLPage
}

// HTMLMedia is a file that a page shows or links to.
type HTMLMedia struct {
	URI         string // relative to the root of the export, like in JSON
	Title       string // for example, the name of the album
	Description string

	Details []HTMLDetail
}

// HTMLDetail is a value with a label, usually from a table. The
// label is in the language of the account.
type HTMLDetail struct {
	Label, Value string
}

// Page reads a page. The path is relative to the root of the export.
func (r *HTMLReader) Page(fpath string, data []byte) (*HTMLPage, error) {
	doc, err := html.Parse(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}

	page := &HTMLPage{path: fpath, reader: r}
	if base := findNode(doc, isTag(atom.Base)); base != nil {
		page.base = attr(base, "href")
	}
	if title := findNode(doc, isTag(atom.Title)); title != nil {
		page.Title = nodeText(title, nil)
	}
	if description := findNode(doc, func(n *html.Node) bool { return hasClass(n, "_3b0e") }); description != nil {
		page.Description = nodeText(description, nil)
	}

	info := parseHTMLPageInfo(doc)
	if r.Zone == nil {
		r.Zone = r.guessZone(info)
	}
	if r.Owner == "" {
		r.Owner = info.owner
	}

	var unreadableTimes int
	for _, node := range findNodes(doc, isHTMLBlock) {
		block, timeText := newHTMLBlock(page, node)
		if timeText != "" {
			block.HasTime = true
			block.Time, err = parseHTMLTime(timeText, r.Zone)
			if err != nil {
				unreadableTimes++
			}
		}
		page.Blocks = append(page.Blocks, block)
	}
	if len(page.Blocks) == 0 && !isEmptyHTMLPage(doc) {
		return nil, timeline.ErrUnknownLayout
	}
	r.report.Problems(fpath, "an entry has its date in a form or language that this app doesn't know, so it was brought in without one", unreadableTimes)

	// the parser accepts anything, so it doesn't notice if a file is cut off
	const endLength = 100
	if !bytes.Contains(data[max(0, len(data)-endLength):], []byte("</html>")) {
		r.report.Problem(fpath, "the end of this file is missing")
	}
	return page, nil
}

func isHTMLBlock(n *html.Node) bool {
	return hasClass(n, "_a6-g") || hasClass(n, "_2lej") || hasClass(n, "pam") && (hasClass(n, "uiBoxWhite") || hasClass(n, "_3-95"))
}

// isEmptyHTMLPage returns whether a page without blocks is one that has nothing to
// show, as opposed to one that we don't understand.
func isEmptyHTMLPage(doc *html.Node) bool {
	main := findNode(doc, func(n *html.Node) bool {
		return n.DataAtom == atom.Main || attr(n, "role") == "main" || hasClass(n, "_a706") || hasClass(n, "_4t5n")
	})
	const longestNote = 300 // something like "you have no posts"
	return main != nil && len(nodeText(main, nil)) <= longestNote && findNode(main, func(n *html.Node) bool {
		return slices.Contains([]atom.Atom{atom.Img, atom.Video, atom.Audio, atom.Table}, n.DataAtom)
	}) == nil
}

func newHTMLBlock(page *HTMLPage, node *html.Node) (block HTMLBlock, timeText string) {
	block.page = page
	for child := range node.ChildNodes() {
		switch {
		case block.Header == "" && len(block.content) == 0 && hasAnyClass(child, htmlHeaderClasses):
			block.Header = nodeText(child, nil)
		case hasAnyClass(child, htmlTimeClasses) || child.DataAtom == atom.Footer:
			timeText = nodeText(child, nil)
		case child.Type == html.ElementNode, strings.TrimSpace(child.Data) != "":
			block.content = append(block.content, child)
		}
	}
	return block, timeText
}

// Media returns the files that the block shows or links to, with the details about each.
func (b HTMLBlock) Media() []HTMLMedia {
	media := make([]HTMLMedia, 0, len(b.content))
	for _, node := range b.content {
		media = append(media, b.page.media(node, b.Header)...)
	}
	return media
}

// Details returns the values in the block that have a label.
func (b HTMLBlock) Details() []HTMLDetail {
	var details []HTMLDetail
	for _, node := range b.content {
		for _, row := range findAllNodes(node, isTag(atom.Tr)) {
			if detail, ok := parseHTMLRow(row); ok {
				details = append(details, detail)
			}
		}
	}
	return details
}

func (p *HTMLPage) media(root *html.Node, blockHeader string) []HTMLMedia {
	var media []HTMLMedia
	var sameSlot bool // what follows is still about the last of the media
	add := func(href string) {
		uri := p.resolve(href)
		sameSlot = true
		if !slices.ContainsFunc(media, func(m HTMLMedia) bool { return m.URI == uri }) {
			media = append(media, HTMLMedia{URI: uri})
		}
	}

	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if isHTMLSlot(n) {
			sameSlot = false
		}
		switch {
		case isHTMLComment(n):
			return
		case n.DataAtom == atom.Img:
			if src := attr(n, "src"); isLocalFile(src) {
				add(src)
			}
			return
		case n.DataAtom == atom.Video, n.DataAtom == atom.Audio:
			src := attr(n, "src")
			if source := findNode(n, isTag(atom.Source)); src == "" && source != nil {
				src = attr(source, "src")
			}
			if isLocalFile(src) {
				add(src)
			}
			return // there's only a link to the same file in it
		case n.DataAtom == atom.A:
			href := attr(n, "href")
			if isLocalPage(href) {
				return // if there's a photo in this, it's the cover of an album
			}
			if isLocalFile(href) {
				add(href)
				return // there's only a preview of the same file in it
			}
		case n.DataAtom == atom.Tr:
			if detail, ok := parseHTMLRow(n); ok && findNode(n, isMediaNode) == nil {
				if sameSlot {
					last := &media[len(media)-1]
					last.Details = append(last.Details, detail)
				}
				return
			}
		case isLeafDiv(n) && sameSlot:
			text := nodeText(n, skipHTMLMedia)
			last := &media[len(media)-1]
			switch {
			case text == "" || isHTMLUpdateNote(text):
			case hasClass(n, "_3-95"):
				last.Description = joinTexts("\n", last.Description, text)
			case text != blockHeader && last.Title == "":
				last.Title = text
			}
			if findNode(n, isMediaNode) == nil {
				return
			}
		}
		for child := range n.ChildNodes() {
			walk(child)
		}
	}
	walk(root)
	return media
}

// resolve returns the path in the export of a file that the page links to.
func (p *HTMLPage) resolve(href string) string {
	href, _, _ = strings.Cut(href, "?")
	candidates := []string{path.Join(path.Dir(p.path), p.base, href)}
	if p.base == "" && !strings.HasPrefix(href, ".") {
		candidates[0] = path.Clean(href) // most pages without a base have links relative to the root
	}
	candidates = append(candidates, path.Clean(href), path.Join(path.Dir(p.path), href))
	for _, candidate := range candidates {
		if unescaped, err := url.PathUnescape(candidate); err == nil && unescaped != candidate {
			candidates = append(candidates, unescaped)
		}
	}
	candidates = slices.DeleteFunc(candidates, func(candidate string) bool {
		return !fs.ValidPath(candidate) // it's outside of the export
	})
	if len(candidates) == 0 {
		return path.Clean(href)
	}
	for _, candidate := range candidates {
		if p.reader.d.FS != nil && p.reader.d.FileExists(candidate) {
			return candidate
		}
	}
	return candidates[0] // probably in another part of the export
}

// isHTMLSlot returns whether this is the part of a block that is about one thing, such
// as the text of a post, a photo with its details, or a place.
func isHTMLSlot(n *html.Node) bool {
	return n.DataAtom == atom.Div && hasClass(n, "_2pin")
}

// parseHTMLRow returns the label and value in a row of a table. They are in a cell
// each, or if the value is long, both in the same.
func parseHTMLRow(row *html.Node) (HTMLDetail, bool) {
	var cells []*html.Node
	for child := range row.ChildNodes() {
		if child.Type == html.ElementNode {
			cells = append(cells, child)
		}
	}
	const labelAndValue = 2
	switch {
	case len(cells) == 0 || cells[0].DataAtom != atom.Th && !hasAnyClass(cells[0], htmlLabelClasses):
		return HTMLDetail{}, false
	case len(cells) == labelAndValue:
		return HTMLDetail{Label: nodeText(cells[0], nil), Value: nodeText(cells[1], nil)}, true
	case findNode(cells[0], func(n *html.Node) bool { return n != cells[0] && isHTMLBlock(n) }) != nil,
		findNode(cells[0], isTag(atom.Tr)) != nil:
		return HTMLDetail{}, false // more rows
	}
	label, value, _ := strings.Cut(nodeText(cells[0], nil), "\n")
	return HTMLDetail{Label: label, Value: strings.TrimSpace(value)}, true
}

// isHTMLComment returns whether this is a comment that someone else made on a photo.
func isHTMLComment(n *html.Node) bool {
	return hasClass(n, "uiBoxGray") || hasClass(n, "pas") && hasClass(n, "_3-94")
}

func isMediaNode(n *html.Node) bool {
	return n.DataAtom == atom.Img && isLocalFile(attr(n, "src")) ||
		n.DataAtom == atom.Video || n.DataAtom == atom.Audio ||
		n.DataAtom == atom.A && isLocalFile(attr(n, "href"))
}

// skipHTMLMedia is for getting only the text next to media.
func skipHTMLMedia(n *html.Node) bool {
	if isMediaNode(n) || isHTMLComment(n) {
		return true
	}
	if n.DataAtom == atom.Tr {
		_, isDetail := parseHTMLRow(n)
		return isDetail
	}
	return false
}

var urlScheme = regexp.MustCompile(`^([a-zA-Z][a-zA-Z0-9+.-]*:|//|#|/)`)

func isLocalFile(href string) bool {
	return href != "" && !urlScheme.MatchString(href) && !isLocalPage(href) &&
		!strings.HasPrefix(href, "files/") // icons of the page
}

func isLocalPage(href string) bool {
	return !urlScheme.MatchString(href) && path.Ext(href) == ".html"
}

func isRemoteLink(n *html.Node) bool {
	href := attr(n, "href")
	return n.DataAtom == atom.A && (strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://"))
}

func isLeafDiv(n *html.Node) bool {
	return n.DataAtom == atom.Div && findNode(n, func(c *html.Node) bool { return c != n && c.DataAtom == atom.Div }) == nil
}

// nodeText returns the text as it looks on the page, with a line for each
// block element. Elements for which skip returns true are left out.
func nodeText(root *html.Node, skip func(*html.Node) bool) string {
	var sb strings.Builder
	var needBreak, afterBreak bool

	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			text := n.Data
			if afterBreak {
				text = strings.TrimPrefix(text, " ") // they write every line break as "<br /> "
			}
			if text == "" {
				return
			}
			if needBreak && sb.Len() > 0 && strings.TrimSpace(text) != "" {
				sb.WriteByte('\n')
			}
			if needBreak && strings.TrimSpace(text) == "" {
				return
			}
			needBreak, afterBreak = false, false
			sb.WriteString(text)
			return
		}
		if n != root && skip != nil && skip(n) {
			return
		}
		isBlock := false
		switch n.DataAtom {
		case atom.Script, atom.Style:
			return
		case atom.Br:
			sb.WriteByte('\n')
			afterBreak = true
			return
		case atom.Img:
			// old emoji are pictures
			if !isLocalFile(attr(n, "src")) {
				sb.WriteString(attr(n, "alt"))
			}
			return
		case atom.Div, atom.P, atom.Li, atom.Ul, atom.Ol, atom.Tr, atom.Td, atom.Th, atom.Table,
			atom.Section, atom.Footer, atom.Header, atom.H1, atom.H2, atom.H3:
			isBlock = true
		}
		needBreak = needBreak || isBlock
		for child := range n.ChildNodes() {
			walk(child)
		}
		needBreak = needBreak || isBlock
	}
	walk(root)

	lines := strings.Split(sb.String(), "\n")
	for i, line := range lines {
		lines[i] = strings.TrimRight(line, " \t\r")
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// joinTexts joins the texts that aren't empty or repeated.
func joinTexts(separator string, texts ...string) string {
	var unique []string
	for _, text := range texts {
		if text != "" && !slices.Contains(unique, text) {
			unique = append(unique, text)
		}
	}
	return strings.Join(unique, separator)
}

func isTag(tag atom.Atom) func(*html.Node) bool {
	return func(n *html.Node) bool { return n.DataAtom == tag }
}

func attr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if a.Key == name {
			return a.Val
		}
	}
	return ""
}

func hasClass(n *html.Node, class string) bool {
	return n.Type == html.ElementNode && slices.Contains(strings.Fields(attr(n, "class")), class)
}

func hasAnyClass(n *html.Node, classes []string) bool {
	return slices.ContainsFunc(classes, func(class string) bool { return hasClass(n, class) })
}

// findNode returns the first node that matches, which can be the root itself, or nil.
func findNode(root *html.Node, match func(*html.Node) bool) *html.Node {
	if match(root) {
		return root
	}
	for n := range root.Descendants() {
		if match(n) {
			return n
		}
	}
	return nil
}

// findAllNodes returns all nodes that match, also those inside of others.
func findAllNodes(root *html.Node, match func(*html.Node) bool) []*html.Node {
	var found []*html.Node
	if match(root) {
		found = append(found, root)
	}
	for n := range root.Descendants() {
		if match(n) {
			found = append(found, n)
		}
	}
	return found
}

// findNodes returns the nodes that match, except for those inside of others.
func findNodes(root *html.Node, match func(*html.Node) bool) []*html.Node {
	if match(root) {
		return []*html.Node{root}
	}
	var found []*html.Node
	for child := range root.ChildNodes() {
		found = append(found, findNodes(child, match)...)
	}
	return found
}
