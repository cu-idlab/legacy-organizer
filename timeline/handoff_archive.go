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
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/maruel/natural"
)

// the person whose timeline it is always has this row ID
const handoffOwnerID = 1

// data sources use this relation for the moving part of a photo
const relMotionLabel = "motion"

// handoffArchive is everything that goes in a package, except for the text of
// items, which can be a lot; that is loaded when it is needed (see loadTexts).
type handoffArchive struct {
	tl   *Timeline
	tx   *sql.Tx // so that all of it is from the same moment
	name string
	info HandoffInfo

	items    []*handoffItem // sorted by time, those without a time last; does not include bare locations
	itemByID map[uint64]*handoffItem
	entities []*handoffEntity // sorted by name
	entByID  map[uint64]*handoffEntity
	entByAtt map[uint64]*handoffEntity // by attribute ID
	files    []*handoffFile
	fileFor  map[string]*handoffFile // by path in the repository

	// what the pages show
	gallery       []*handoffFile // photos, videos, and audio
	albums        []*handoffAlbum
	folders       []*handoffFolder
	posts         []*handoffItem
	conversations []*handoffConversation
	emails        []*handoffItem
	other         []*handoffItem
}

type handoffItem struct {
	id         uint64
	source     string // title of the data source
	class      string
	time       time.Time // zero if not known
	until      time.Time // zero if it isn't a span of time
	before     time.Time // if set, all that's known is that it's from between time and this
	noZone     bool      // if the time zone isn't known
	approx     bool      // if the time isn't exact
	attrID     uint64
	filename   string
	dataType   string
	dataFile   string // path in the repository
	hash       []byte
	inDB       bool // whether the content is in the database, as text
	title      string
	caption    string
	url        string
	note       string
	details    [][2]string // the rest of the metadata
	file       *handoffFile
	parent     *handoffItem
	children   []*handoffItem
	to, cc     []uint64 // attribute IDs
	depicts    []uint64 // attribute IDs
	reactions  []handoffReaction
	page       string // the page it is on, relative to the pages folder
	missing    bool   // the item has details about a file, but there is no file
	collection bool
	motion     bool   // the moving part of a photo, such as a Live Photo
	folder     string // path of the personal folder it is in, with forward slashes; empty if it isn't in one
}

type handoffReaction struct {
	attrID uint64
	value  string
}

type handoffEntity struct {
	id       uint64
	kind     string
	name     string
	picture  string
	attrs    []handoffAttribute
	messages int
	emails   int
	convos   []*handoffConversation
}

type handoffAttribute struct{ name, value string }

type handoffAlbum struct {
	id          uint64
	name        string
	description string
	source      string
	files       []*handoffFile
	page        string
}

// handoffFolder is a folder that someone put together themselves. Each folder within one is its own handoffFolder.
type handoffFolder struct {
	path  string // with forward slashes
	items []*handoffItem
	page  string
}

func (folder *handoffFolder) title() string { return strings.ReplaceAll(folder.path, "/", " / ") }

type handoffConversation struct {
	key    string
	people []*handoffEntity // everyone in it, except for the owner of the timeline (unless nobody else is)
	items  []*handoffItem
	page   string
}

// role is what a file is to the archive, and determines the folder it goes in.
// If a file has several, the lowest wins.
type handoffRole int

const (
	roleGallery handoffRole = iota
	roleDocument
	roleAttachment // sent in a message or email
	roleBody       // the text of a message or email that is too long for the database
	roleProfile    // profile picture
)

// handoffFile is an original file. Exact copies of a file are only one handoffFile.
type handoffFile struct {
	src      string // full path
	repoPath string
	hash     []byte
	size     int64
	role     handoffRole
	items    []*handoffItem // best one first
	dest     string         // path in the package, with forward slashes
	preview  string         // small version, relative to the pages folder; empty if there is none
	viewable string         // version that browsers can show, relative to the pages folder; empty if there is none or no need
	page     string         // page of the gallery it is on
	albums   []*handoffAlbum
	folders  []*handoffFolder
}

func (f *handoffFile) best() *handoffItem { return f.items[0] }

func (f *handoffFile) displayName() string {
	if len(f.items) > 0 && f.best().filename != "" {
		return f.best().filename
	}
	return f.repoPath[strings.LastIndexByte(f.repoPath, '/')+1:]
}

func (f *handoffFile) isType(prefix string) bool {
	return len(f.items) > 0 && strings.HasPrefix(f.best().dataType, prefix)
}

func (a *handoffArchive) close() { _ = a.tx.Rollback() }

func (tl *Timeline) loadHandoffArchive(ctx context.Context) (_ *handoffArchive, err error) {
	a := &handoffArchive{
		tl:       tl,
		itemByID: make(map[uint64]*handoffItem),
		entByID:  make(map[uint64]*handoffEntity),
		entByAtt: make(map[uint64]*handoffEntity),
		fileFor:  make(map[string]*handoffFile),
	}
	if a.name, err = tl.handoffOwnerName(ctx); err != nil {
		return nil, err
	}
	if a.tx, err = tl.db.ReadPool.BeginTx(ctx, &sql.TxOptions{ReadOnly: true}); err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			a.close()
		}
	}()
	if err = a.loadEntities(ctx); err != nil {
		return nil, fmt.Errorf("loading people: %w", err)
	}
	if err = a.loadItems(ctx); err != nil {
		return nil, fmt.Errorf("loading items: %w", err)
	}
	if err = a.loadRelationships(ctx); err != nil {
		return nil, fmt.Errorf("loading relationships: %w", err)
	}
	if err = a.findFiles(); err != nil {
		return nil, err
	}
	a.arrange()
	a.arrangeFolders()
	a.nameFiles()
	a.summarize()
	return a, nil
}

func (a *handoffArchive) loadEntities(ctx context.Context) error {
	rows, err := a.tx.QueryContext(ctx, `
		SELECT entities.id, entity_types.name, entities.name, entities.picture_file,
			coalesce(entities.hidden, 0) != 0 OR entities.deleted IS NOT NULL,
			attributes.id, attributes.name, attributes.value, attributes.alt_value
		FROM entities
		JOIN entity_types ON entity_types.id = entities.type_id
		LEFT JOIN entity_attributes ON entity_attributes.entity_id = entities.id
		LEFT JOIN attributes ON attributes.id = entity_attributes.attribute_id
		ORDER BY entities.id, attributes.id`)
	if err != nil {
		return err
	}
	defer rows.Close()

	for rows.Next() {
		var id uint64
		var kind string
		var name, picture, attrName, altValue *string
		var hidden bool
		var attrID *uint64
		var attrValue any
		if err := rows.Scan(&id, &kind, &name, &picture, &hidden, &attrID, &attrName, &attrValue, &altValue); err != nil {
			return err
		}
		ent, ok := a.entByID[id]
		if !ok {
			ent = &handoffEntity{id: id, kind: kind, name: strings.TrimSpace(deref(name)), picture: deref(picture)}
			a.entByID[id] = ent
			// messages from people who have been hidden are still messages, so their name is
			// needed, but the list of people doesn't include them
			if !hidden {
				a.entities = append(a.entities, ent)
			}
		}
		if attrID == nil || attrName == nil {
			continue
		}
		if _, taken := a.entByAtt[*attrID]; !taken {
			a.entByAtt[*attrID] = ent
		}
		attr := handoffAttribute{name: *attrName, value: handoffAttributeValue(*attrName, attrValue, deref(altValue))}
		if attr.value != "" && !strings.HasPrefix(attr.name, "_") && !slices.Contains(ent.attrs, attr) {
			ent.attrs = append(ent.attrs, attr)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	// someone without a name is known by their phone number, email address, etc.
	for _, ent := range a.entByID {
		for _, attr := range ent.attrs {
			if ent.name != "" {
				break
			}
			if attr.name != AttributeGender && !strings.HasPrefix(attr.name, "birth_") {
				ent.name = attr.value
			}
		}
	}
	slices.SortStableFunc(a.entities, func(x, y *handoffEntity) int {
		return strings.Compare(strings.ToLower(x.name), strings.ToLower(y.name))
	})
	return nil
}

func handoffAttributeValue(name string, value any, alt string) string {
	if strings.HasSuffix(name, "_date") {
		// dates are stored as Unix timestamps, as if in UTC
		var sec int64
		switch v := value.(type) {
		case int64:
			sec = v
		case float64:
			sec = int64(v)
		case string:
			var err error
			if sec, err = strconv.ParseInt(v, 10, 64); err != nil {
				return strings.TrimSpace(v)
			}
		default:
			return ""
		}
		return time.Unix(sec, 0).UTC().Format(handoffDateFormat)
	}
	if alt = strings.TrimSpace(alt); alt != "" {
		return alt
	}
	switch v := value.(type) {
	case nil:
		return ""
	case []byte:
		return strings.TrimSpace(string(v))
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

const handoffItemFilter = ` WHERE items.deleted IS NULL AND coalesce(items.hidden, 0) = 0 `

func (a *handoffArchive) loadItems(ctx context.Context) error {
	rows, err := a.tx.QueryContext(ctx, `SELECT `+itemDBColumns+` FROM extended_items AS items`+handoffItemFilter+
		`ORDER BY items.timestamp IS NULL, items.timestamp, items.id`)
	if err != nil {
		return err
	}
	defer rows.Close()

	sources := make(map[string]int)
	for rows.Next() {
		ir, err := scanItemRow(rows, nil)
		if err != nil {
			return err
		}
		it := newHandoffItem(ir)
		sources[it.source]++
		if !it.time.IsZero() {
			// they are sorted by time, but time zones could matter
			year := it.time.Year()
			if a.info.FirstYear == 0 || year < a.info.FirstYear {
				a.info.FirstYear = year
			}
			a.info.LastYear = max(a.info.LastYear, year)
		}
		if isBareLocation(ir) {
			// there can be millions of these, and they're not much
			// to look at; they are written to a spreadsheet instead
			a.info.Places++
			continue
		}
		a.items = append(a.items, it)
		a.itemByID[it.id] = it
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for title, count := range sources {
		a.info.Sources = append(a.info.Sources, HandoffSource{Title: title, Items: count})
	}
	slices.SortFunc(a.info.Sources, func(x, y HandoffSource) int {
		if x.Items != y.Items {
			return y.Items - x.Items
		}
		return strings.Compare(x.Title, y.Title)
	})
	return nil
}

func isBareLocation(ir ItemRow) bool {
	return deref(ir.Classification) == ClassLocation.Name &&
		ir.DataText == nil && ir.DataFile == nil && ir.DataID == nil && ir.Latitude != nil && ir.Longitude != nil
}

func newHandoffItem(ir ItemRow) *handoffItem {
	it := &handoffItem{
		id:       ir.ID,
		source:   deref(ir.DataSourceTitle),
		class:    deref(ir.Classification),
		attrID:   deref(ir.AttributeID),
		filename: strings.TrimSpace(deref(ir.Filename)),
		dataType: strings.ToLower(deref(ir.DataType)),
		dataFile: deref(ir.DataFile),
		hash:     ir.DataHash,
		inDB:     ir.DataText != nil || ir.DataID != nil,
		note:     strings.TrimSpace(deref(ir.Note)),
	}
	if it.source == "" {
		it.source = "Added by hand"
	}
	if deref(ir.DataSourceName) == PersonalFolderDataSource {
		it.folder = path.Dir(deref(ir.IntermediateLocation))
	}
	it.collection = it.class == ClassCollection.Name
	if ir.Timestamp != nil {
		it.time = handoffTime(*ir.Timestamp, ir.TimeOffset)
		it.noZone = ir.TimeOffset == nil
	}
	switch {
	case ir.Timespan != nil:
		it.until = handoffTime(*ir.Timespan, ir.TimeOffset)
	case ir.Timeframe != nil:
		it.approx = true
		it.before = handoffTime(*ir.Timeframe, ir.TimeOffset)
	}
	const day = 24 * 60 * 60 * 1000 // in milliseconds
	if deref(ir.TimeUncertainty) >= day || deref(ir.TimeUncertainty) < 0 {
		it.approx = true
	}

	var meta map[string]any
	if len(ir.Metadata) > 0 {
		if err := json.Unmarshal(ir.Metadata, &meta); err != nil {
			meta = map[string]any{"Details": string(ir.Metadata)}
		}
	}
	for key, val := range meta {
		s := strings.TrimSpace(handoffMetadataValue(val))
		if s == "" {
			continue
		}
		switch key {
		case "Title", "Subject":
			it.title = s
		case "Description", "Caption":
			it.caption = s
		case "URL":
			it.url = s
		default:
			it.details = append(it.details, [2]string{key, s})
		}
	}
	slices.SortFunc(it.details, func(x, y [2]string) int { return strings.Compare(x[0], y[0]) })
	return it
}

// handoffTime returns the time to show. If the time zone isn't known, then what the clock said
// was stored as if it was in the time zone of this computer, so that is how to get it back.
func handoffTime(t time.Time, offset *int) time.Time {
	if offset == nil {
		return t.Local()
	}
	return t
}

func handoffMetadataValue(val any) string {
	switch v := val.(type) {
	case nil:
		return ""
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(v)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return fmt.Sprint(v)
		}
		return string(b)
	}
}

func (a *handoffArchive) loadRelationships(ctx context.Context) error {
	rows, err := a.tx.QueryContext(ctx, `
		SELECT relations.label, relations.subordinating, relationships.value,
			relationships.from_item_id, relationships.from_attribute_id,
			relationships.to_item_id, relationships.to_attribute_id
		FROM relationships
		JOIN relations ON relations.id = relationships.relation_id
		ORDER BY relationships.id`)
	if err != nil {
		return err
	}
	defer rows.Close()

	albums := make(map[uint64]*handoffAlbum)
	albumByName := make(map[string]*handoffAlbum)
	members := make(map[*handoffAlbum][]*handoffItem)

	for rows.Next() {
		var label string
		var subordinating bool
		var value any
		var fromItemID, fromAttrID, toItemID, toAttrID *uint64
		if err := rows.Scan(&label, &subordinating, &value, &fromItemID, &fromAttrID, &toItemID, &toAttrID); err != nil {
			return err
		}
		// these are nil if there is no such item, or if it's been deleted or hidden
		from, to := a.itemByID[deref(fromItemID)], a.itemByID[deref(toItemID)]

		switch {
		case from != nil && to != nil && label == RelInCollection.Label && to.folder != "":
			// not an album; see arrangeFolders
		case from != nil && to != nil && label == RelInCollection.Label:
			album := albums[to.id]
			if album == nil {
				// the same album is sometimes stored more than once
				key := to.source + "\x00" + strconv.FormatUint(to.id, 10)
				if text, err := a.collectionName(ctx, to.id); err != nil {
					return err
				} else if text != "" {
					key = to.source + "\x00" + text
				}
				if album = albumByName[key]; album == nil {
					_, name, _ := strings.Cut(key, "\x00")
					album = &handoffAlbum{id: to.id, name: name, source: to.source, description: to.caption}
					albumByName[key] = album
					a.albums = append(a.albums, album)
				}
				albums[to.id] = album
			}
			members[album] = append(members[album], from)
		case from != nil && to != nil && subordinating:
			if to.parent == nil && to != from && !isHandoffAncestor(to, from) {
				to.parent = from
				to.motion = label == relMotionLabel
				from.children = append(from.children, to)
			}
		case from != nil && toAttrID != nil && label == RelCCed.Label:
			from.cc = append(from.cc, *toAttrID)
		case from != nil && toAttrID != nil && label == RelSent.Label:
			from.to = append(from.to, *toAttrID)
		case from != nil && toAttrID != nil && (label == RelIncludes.Label || label == RelAttachment.Label):
			from.depicts = append(from.depicts, *toAttrID)
		case to != nil && fromAttrID != nil && label == RelReacted.Label:
			to.reactions = append(to.reactions, handoffReaction{*fromAttrID, handoffAttributeValue("", value, "")})
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	// now that albums are known, turn their items into files (see arrange)
	for _, album := range a.albums {
		for _, it := range members[album] {
			album.files = append(album.files, &handoffFile{items: []*handoffItem{it}})
		}
	}
	return nil
}

// isHandoffAncestor returns true if it is an ancestor of other, or the same.
func isHandoffAncestor(it, other *handoffItem) bool {
	for ; other != nil; other = other.parent {
		if other == it {
			return true
		}
	}
	return false
}

func (a *handoffArchive) collectionName(ctx context.Context, itemID uint64) (string, error) {
	var text *string
	err := a.tx.QueryRowContext(ctx, `SELECT data_text FROM items WHERE id=?`, itemID).Scan(&text)
	return strings.TrimSpace(deref(text)), err
}

// findFiles finds the original files, and merges those that are exact copies.
func (a *handoffArchive) findFiles() error {
	byHash := make(map[string]*handoffFile)

	add := func(it *handoffItem, repoPath string, hash []byte, role handoffRole) (*handoffFile, error) {
		f := a.fileFor[repoPath]
		if f == nil && len(hash) > 0 {
			f = byHash[string(hash)]
		}
		if f == nil {
			src := a.tl.FullPath(repoPath)
			info, err := os.Stat(src)
			if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.Mode().IsRegular()) {
				return nil, nil
			}
			if err != nil {
				return nil, fmt.Errorf("looking for original file: %w", err)
			}
			f = &handoffFile{src: src, repoPath: repoPath, hash: hash, size: info.Size(), role: role}
			a.files = append(a.files, f)
			if len(hash) > 0 {
				byHash[string(hash)] = f
			}
		}
		a.fileFor[repoPath] = f
		f.role = min(f.role, role)
		if it != nil {
			f.items = append(f.items, it)
			it.file = f
		}
		return f, nil
	}

	for _, it := range a.items {
		if it.dataFile == "" {
			// details about a photo, etc., without the photo
			it.missing = !it.inDB && !it.collection && (it.filename != "" || it.class == ClassMedia.Name)
			continue
		}
		f, err := add(it, it.dataFile, it.hash, it.fileRole())
		if err != nil {
			return err
		}
		it.missing = f == nil
	}
	for _, ent := range a.entities {
		if ent.picture != "" {
			if _, err := add(nil, ent.picture, nil, roleProfile); err != nil {
				return err
			}
		}
	}

	// the best item to describe a file with is a photo in a photo library,
	// then the earliest one, since copies tend to be dated when they were shared
	for _, f := range a.files {
		slices.SortStableFunc(f.items, func(x, y *handoffItem) int {
			if xr, yr := x.fileRole(), y.fileRole(); xr != yr {
				return int(xr - yr)
			}
			if x.time.IsZero() != y.time.IsZero() {
				if y.time.IsZero() {
					return -1
				}
				return 1
			}
			if x.approx != y.approx {
				if y.approx {
					return -1
				}
				return 1
			}
			if xm, ym := x.class == ClassMedia.Name, y.class == ClassMedia.Name; xm != ym {
				if xm {
					return -1
				}
				return 1
			}
			return x.time.Compare(y.time)
		})
	}

	// exports often describe a photo a second time, for example in an album, without
	// including it again; if we have the photo, then nothing is missing
	type nameKey struct{ source, filename string }
	present := make(map[nameKey][]*handoffItem)
	for _, it := range a.items {
		if it.file != nil && it.filename != "" {
			key := nameKey{it.source, strings.ToLower(it.filename)}
			present[key] = append(present[key], it)
		}
	}
	for _, it := range a.items {
		if !it.missing || it.filename == "" || it.parent != nil {
			continue
		}
		for _, other := range present[nameKey{it.source, strings.ToLower(it.filename)}] {
			if it.time.IsZero() || other.time.IsZero() || it.time.Sub(other.time).Abs() <= 24*time.Hour {
				it.missing = false
				it.file = other.file // so that albums find it
				break
			}
		}
	}
	return nil
}

// fileRole returns what the item's file is to the archive.
func (it *handoffItem) fileRole() handoffRole {
	isText := strings.HasPrefix(it.dataType, "text/")
	for root := it; root != nil; root = root.parent {
		if root.class == ClassMessage.Name || root.class == ClassEmail.Name {
			if root == it && isText {
				return roleBody
			}
			return roleAttachment
		}
	}
	switch {
	case isText && (it.class == ClassSocial.Name || it.class == ClassNote.Name || it.class == ClassCollection.Name):
		return roleBody
	case strings.HasPrefix(it.dataType, "image/"), strings.HasPrefix(it.dataType, "video/"), strings.HasPrefix(it.dataType, "audio/"):
		return roleGallery
	}
	return roleDocument
}

// arrange sorts items into what the pages show.
func (a *handoffArchive) arrange() {
	for _, f := range a.files {
		if f.role == roleGallery && !f.best().motion {
			a.gallery = append(a.gallery, f)
		}
	}
	slices.SortStableFunc(a.gallery, compareHandoffFiles)

	convos := make(map[string]*handoffConversation)
	for _, it := range a.items {
		if it.parent != nil || it.collection {
			continue
		}
		switch {
		case it.class == ClassMessage.Name:
			a.addToConversation(convos, it)
		case it.class == ClassEmail.Name:
			a.emails = append(a.emails, it)
			for _, ent := range a.participants(it) {
				ent.emails++
			}
		case it.class == ClassSocial.Name:
			a.posts = append(a.posts, it)
		case it.folder != "" && it.file != nil:
			// shown in its folder, and in the gallery if it's a photo, etc.
		case it.file != nil && it.file.role == roleGallery, it.missing && it.class == ClassMedia.Name:
			// shown in the gallery, or listed as missing
		default:
			a.other = append(a.other, it)
		}
	}
	// most recent first, like the apps they come from
	slices.SortStableFunc(a.conversations, func(x, y *handoffConversation) int {
		return y.items[len(y.items)-1].time.Compare(x.items[len(x.items)-1].time)
	})

	for _, album := range a.albums {
		var files []*handoffFile
		for _, member := range album.files {
			f := member.best().file
			if f == nil || f.role != roleGallery || slices.Contains(f.albums, album) {
				continue
			}
			f.albums = append(f.albums, album)
			files = append(files, f)
		}
		slices.SortStableFunc(files, compareHandoffFiles)
		album.files = files
	}
	a.albums = slices.DeleteFunc(a.albums, func(album *handoffAlbum) bool { return len(album.files) == 0 })
	slices.SortStableFunc(a.albums, func(x, y *handoffAlbum) int {
		return strings.Compare(strings.ToLower(x.name), strings.ToLower(y.name))
	})
}

// arrangeFolders sorts the files of personal folders into those folders. All kinds
// of files are kept together, in the order that a computer would show them, since the
// names of files and folders may be all there is to explain what they are.
func (a *handoffArchive) arrangeFolders() {
	byPath := make(map[string]*handoffFolder)
	for _, it := range a.items {
		if it.folder == "" || it.file == nil || it.collection || it.motion {
			continue
		}
		folder := byPath[it.folder]
		if folder == nil {
			folder = &handoffFolder{path: it.folder}
			byPath[it.folder] = folder
			a.folders = append(a.folders, folder)
		}
		folder.items = append(folder.items, it)
		if !slices.Contains(it.file.folders, folder) {
			it.file.folders = append(it.file.folders, folder)
		}
	}
	slices.SortFunc(a.folders, func(x, y *handoffFolder) int {
		// compare each part, so that folders come right before those within them
		return slices.CompareFunc(strings.Split(x.path, "/"), strings.Split(y.path, "/"), compareNatural)
	})
	for _, folder := range a.folders {
		slices.SortStableFunc(folder.items, func(x, y *handoffItem) int { return compareNatural(x.filename, y.filename) })
	}
}

// compareNatural compares names so that "Photo 2" comes before "Photo 10".
func compareNatural(x, y string) int {
	x, y = strings.ToLower(x), strings.ToLower(y)
	switch {
	case x == y:
		return 0
	case natural.Less(x, y):
		return -1
	}
	return 1
}

func compareHandoffFiles(x, y *handoffFile) int {
	xt, yt := x.best().time, y.best().time
	switch {
	case xt.IsZero() && yt.IsZero():
		return strings.Compare(x.displayName(), y.displayName())
	case xt.IsZero():
		return 1
	case yt.IsZero():
		return -1
	}
	return xt.Compare(yt)
}

// participants returns everyone who sent or received an item, without
// repetition, and without the owner of the timeline unless there's nobody else.
func (a *handoffArchive) participants(it *handoffItem) []*handoffEntity {
	var ents []*handoffEntity
	for _, attrID := range slices.Concat([]uint64{it.attrID}, it.to, it.cc) {
		if ent := a.entByAtt[attrID]; ent != nil && !slices.Contains(ents, ent) {
			ents = append(ents, ent)
		}
	}
	others := slices.DeleteFunc(slices.Clone(ents), func(ent *handoffEntity) bool { return ent.id == handoffOwnerID })
	if len(others) > 0 {
		ents = others
	}
	slices.SortFunc(ents, func(x, y *handoffEntity) int {
		if x.id < y.id {
			return -1
		}
		return 1
	})
	return ents
}

func (a *handoffArchive) addToConversation(convos map[string]*handoffConversation, it *handoffItem) {
	people := a.participants(it)
	var key strings.Builder
	for _, ent := range people {
		fmt.Fprintf(&key, "%d,", ent.id)
	}
	convo := convos[key.String()]
	if convo == nil {
		convo = &handoffConversation{key: key.String(), people: people}
		convos[key.String()] = convo
		a.conversations = append(a.conversations, convo)
		for _, ent := range people {
			ent.convos = append(ent.convos, convo)
		}
	}
	convo.items = append(convo.items, it)
	for _, ent := range people {
		ent.messages++
	}
}

func (a *handoffArchive) summarize() {
	a.info.Name = a.name
	a.info.Albums = len(a.albums)
	a.info.Folders = len(a.folders)
	for _, folder := range a.folders {
		a.info.FolderFiles += len(folder.items)
	}
	a.info.Posts = len(a.posts)
	a.info.Conversations = len(a.conversations)
	a.info.Emails = len(a.emails)
	a.info.Other = len(a.other)
	a.info.Files = len(a.files)
	for _, convo := range a.conversations {
		a.info.Messages += len(convo.items)
	}
	for _, ent := range a.entities {
		if ent.id != handoffOwnerID && ent.kind == EntityPerson && ent.name != "" {
			a.info.People++
		}
	}
	for _, f := range a.files {
		a.info.FileBytes += f.size
	}
	for _, f := range a.gallery {
		switch {
		case f.isType("video/"):
			a.info.Videos++
		case f.isType("audio/"):
			a.info.Audio++
		default:
			a.info.Photos++
		}
		if f.best().time.IsZero() {
			a.info.NoDate++
		}
	}
	for _, it := range a.items {
		if it.missing {
			a.info.MissingFiles = append(a.info.MissingFiles, it.describeMissing())
		}
	}
}

func (it *handoffItem) describeMissing() string {
	name := it.filename
	if name == "" {
		name = "A file without a name"
	}
	name += ", from " + it.source
	if !it.time.IsZero() {
		name += ", " + it.time.Format(handoffDateFormat)
	}
	return name
}

// loadTexts returns the text of the given items, by item ID. Text that is
// too long for the database is read from its file.
func (a *handoffArchive) loadTexts(ctx context.Context, items []*handoffItem) (map[uint64]string, error) {
	texts := make(map[uint64]string, len(items))
	for batch := range slices.Chunk(items, 500) { //nolint:mnd // SQLite limits the number of variables
		ids := make([]any, 0, len(batch))
		for _, it := range batch {
			switch {
			case it.inDB:
				ids = append(ids, it.id)
			case it.file != nil && it.fileRole() == roleBody:
				content, err := os.ReadFile(it.file.src)
				if err != nil {
					return nil, fmt.Errorf("reading text: %w", err)
				}
				texts[it.id] = string(content)
			}
		}
		if len(ids) == 0 {
			continue
		}
		if err := a.queryTexts(ctx, ids, texts); err != nil {
			return nil, err
		}
	}
	return texts, nil
}

func (a *handoffArchive) queryTexts(ctx context.Context, ids []any, texts map[uint64]string) error {
	//nolint:gosec // only placeholders are added to the query
	rows, err := a.tx.QueryContext(ctx, `
		SELECT items.id, coalesce(items.data_text, CAST(item_data.content AS TEXT), '')
		FROM items
		LEFT JOIN item_data ON item_data.id = items.data_id
		WHERE items.id IN (?`+strings.Repeat(",?", len(ids)-1)+`)`, ids...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id uint64
		var text string
		if err := rows.Scan(&id, &text); err != nil {
			return err
		}
		texts[id] = text
	}
	return rows.Err()
}

func deref[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}
