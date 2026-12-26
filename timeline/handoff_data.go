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
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

// The files in the data folder are for whoever wants to
// do more with the archive than look at it. They are plain
// text, in formats that will still be readable in many years.

type handoffDataItem struct {
	ID         uint64                `json:"id"`
	Type       string                `json:"type,omitempty"`
	Source     string                `json:"source,omitempty"`
	Time       *time.Time            `json:"time,omitempty"`
	Until      *time.Time            `json:"until,omitempty"`
	Approx     bool                  `json:"approximate_time,omitempty"`
	NoZone     bool                  `json:"time_zone_unknown,omitempty"`
	From       uint64                `json:"from,omitempty"`
	To         []uint64              `json:"to,omitempty"`
	Cc         []uint64              `json:"cc,omitempty"`
	People     []uint64              `json:"people_in_it,omitempty"`
	Title      string                `json:"title,omitempty"`
	Caption    string                `json:"caption,omitempty"`
	Text       string                `json:"text,omitempty"`
	TextFormat string                `json:"text_format,omitempty"`
	URL        string                `json:"url,omitempty"`
	Note       string                `json:"note,omitempty"`
	Filename   string                `json:"filename,omitempty"`
	File       string                `json:"file,omitempty"`
	Missing    bool                  `json:"file_missing,omitempty"`
	AttachedTo uint64                `json:"attached_to,omitempty"`
	Albums     []string              `json:"albums,omitempty"`
	Reactions  []handoffDataReaction `json:"reactions,omitempty"`
	Details    map[string]string     `json:"details,omitempty"`
	Page       string                `json:"page,omitempty"`
}

type handoffDataReaction struct {
	From  uint64 `json:"from"`
	Value string `json:"value"`
}

type handoffDataPerson struct {
	ID      uint64      `json:"id"`
	Type    string      `json:"type"`
	Name    string      `json:"name,omitempty"`
	Details [][2]string `json:"details,omitempty"`
}

func (a *handoffArchive) writeData(job *ActiveJob, w *handoffWriter) error {
	if err := w.create(handoffDataDir+"/items.jsonl", func(out io.Writer) error { return a.writeItems(job, out) }); err != nil {
		return fmt.Errorf("writing items: %w", err)
	}
	if err := w.create(handoffDataDir+"/people.jsonl", a.writePeople); err != nil {
		return fmt.Errorf("writing people: %w", err)
	}
	if a.info.Places > 0 {
		if err := w.create(handoffDataDir+"/Places.csv", func(out io.Writer) error { return a.writePlaces(job, out) }); err != nil {
			return fmt.Errorf("writing places: %w", err)
		}
	}
	return w.create(handoffSummaryFile, func(out io.Writer) error {
		enc := json.NewEncoder(out)
		enc.SetIndent("", "  ")
		return enc.Encode(a.info)
	})
}

func (a *handoffArchive) writeItems(job *ActiveJob, out io.Writer) error {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	const batchSize = 500
	for batch := range slices.Chunk(a.items, batchSize) {
		if err := job.Continue(); err != nil {
			return err
		}
		texts, err := a.loadTexts(job.Context(), batch)
		if err != nil {
			return err
		}
		for _, it := range batch {
			if err := enc.Encode(a.dataItem(it, texts[it.id])); err != nil {
				return err
			}
		}
	}
	return nil
}

func (a *handoffArchive) dataItem(it *handoffItem, text string) handoffDataItem {
	d := handoffDataItem{
		ID:       it.id,
		Type:     it.class,
		Source:   it.source,
		Approx:   it.approx,
		NoZone:   it.noZone,
		From:     a.personID(it.attrID),
		To:       a.personIDs(it.to),
		Cc:       a.personIDs(it.cc),
		People:   a.personIDs(it.depicts),
		Title:    it.title,
		Caption:  it.caption,
		Text:     text,
		URL:      it.url,
		Note:     it.note,
		Filename: it.filename,
		Missing:  it.missing,
	}
	if !it.time.IsZero() {
		d.Time = &it.time
	}
	if !it.until.IsZero() {
		d.Until = &it.until
	}
	if text != "" {
		d.TextFormat = it.dataType
	}
	if it.parent != nil {
		d.AttachedTo = it.parent.id
	}
	if it.file != nil {
		d.File = it.file.dest
		for _, album := range it.file.albums {
			d.Albums = append(d.Albums, album.name)
		}
	}
	for _, r := range it.reactions {
		d.Reactions = append(d.Reactions, handoffDataReaction{a.personID(r.attrID), r.value})
	}
	if len(it.details) > 0 {
		d.Details = make(map[string]string, len(it.details))
		for _, detail := range it.details {
			d.Details[detail[0]] = detail[1]
		}
	}
	if it.page != "" {
		d.Page = path.Join(handoffPagesDir, it.page)
	}
	return d
}

func (a *handoffArchive) personID(attrID uint64) uint64 {
	if ent := a.entByAtt[attrID]; ent != nil {
		return ent.id
	}
	return 0
}

func (a *handoffArchive) personIDs(attrIDs []uint64) []uint64 {
	var ids []uint64
	for _, attrID := range attrIDs {
		if id := a.personID(attrID); id != 0 {
			ids = append(ids, id)
		}
	}
	return ids
}

func (a *handoffArchive) writePeople(out io.Writer) error {
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	for _, ent := range a.entities {
		p := handoffDataPerson{ID: ent.id, Type: ent.kind, Name: ent.name}
		for _, attr := range ent.attrs {
			p.Details = append(p.Details, [2]string{attr.name, attr.value})
		}
		if err := enc.Encode(p); err != nil {
			return err
		}
	}
	return nil
}

// writePlaces writes a spreadsheet of all recorded locations. It
// starts with a byte order mark so that Excel gets the text right.
func (a *handoffArchive) writePlaces(job *ActiveJob, out io.Writer) error {
	ctx := job.Context()
	rows, err := a.tx.QueryContext(ctx, `SELECT `+itemDBColumns+` FROM extended_items AS items`+handoffItemFilter+
		` AND classification_name=? ORDER BY items.timestamp, items.id`, ClassLocation.Name)
	if err != nil {
		return err
	}
	defer rows.Close()

	if _, err := io.WriteString(out, "\uFEFF"); err != nil {
		return err
	}
	cw := csv.NewWriter(out)
	if err := cw.Write([]string{"Date and time", "Latitude", "Longitude", "Source"}); err != nil {
		return err
	}
	for rows.Next() {
		ir, err := scanItemRow(rows, nil)
		if err != nil {
			return err
		}
		if !isBareLocation(ir) {
			continue
		}
		var when string
		if ir.Timestamp != nil {
			when = handoffTime(*ir.Timestamp, ir.TimeOffset).Format(time.DateTime)
		}
		err = cw.Write([]string{
			when,
			strconv.FormatFloat(*ir.Latitude, 'f', -1, 64),
			strconv.FormatFloat(*ir.Longitude, 'f', -1, 64),
			deref(ir.DataSourceTitle),
		})
		if err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	cw.Flush()
	return cw.Error()
}

// readMe returns the text file that explains the package, for
// anyone who can't or doesn't want to open the start page.
func (a *handoffArchive) readMe() string {
	title := "AN ARCHIVE"
	if a.name != "" {
		title = "THE ARCHIVE OF " + strings.ToUpper(a.name)
	}
	var folders strings.Builder
	explain := func(show bool, name, what string) {
		if show {
			fmt.Fprintf(&folders, "%s\n    %s\n", name, what)
		}
	}
	used := make(map[string]bool)
	for _, f := range a.files {
		top, _, _ := strings.Cut(f.dest, "/")
		used[top] = true
	}
	explain(used[handoffFoldersDir], handoffFoldersDir, "Folders that were added as they were, with their photos and documents.")
	explain(used[handoffPhotosDir], handoffPhotosDir, "The original photos and videos, by year.")
	explain(used[handoffAudioDir], handoffAudioDir, "Recordings and music, by year.")
	explain(used[handoffDocumentsDir], handoffDocumentsDir, "Other files, by year.")
	explain(used[handoffAttachmentsDir], handoffAttachmentsDir, "Files that were sent with messages and email, by year.")
	explain(true, handoffPagesDir, "What the start page opens. There is no need to look in here.")
	explain(true, handoffDataDir, "The same records in plain text files, for computer programs.")

	text := title + `
Saved ` + a.info.Created.Format(handoffDateFormat) + `

TO LOOK THROUGH IT
Open "` + HandoffStartPage + `". It opens in a web browser, like Safari,
Chrome, or Edge. Nothing needs to be installed, and it works without the Internet.

If you received this as a single .zip file, unzip it first. On a Mac, double-click
it. On Windows, right-click it and choose "Extract All".

PLEASE KEEP IT PRIVATE
This folder is not locked. Anyone who has it can open and read everything in it,
including messages and email.

TO KEEP IT SAFE
Keep everything in this folder together, and keep a second copy somewhere else.

WHAT IS IN THE FOLDER
` + folders.String() + `
FOR COMPUTER EXPERTS
` + handoffDataDir + `/items.jsonl and ` + handoffDataDir + `/people.jsonl have one JSON object per line. The numbers
in "from", "to", "cc", and "people_in_it" are the "id" of people, and the number in
"attached_to" is the "id" of an item. If "time_zone_unknown" is true, the time
is what the clock said, whatever time zone is written after it. All text files are UTF-8.
` + handoffChecksumsFile + ` can be used to check that no file has changed,
by running this in this folder:  sha256sum -c ` + handoffChecksumsFile + `
`
	return strings.ReplaceAll(text, "\n", "\r\n") // so that any version of Notepad can show it
}
