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

// Package icloud implements a data source for Apple account data exports (iCloud backups, exported from your account).
package icloud

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/maruel/natural"
	"github.com/timelinize/timelinize/datasources/media"
	"github.com/timelinize/timelinize/timeline"
	"go.uber.org/zap"
)

func init() {
	err := timeline.RegisterDataSource(timeline.DataSource{
		Name:            "icloud",
		Title:           "iCloud",
		Icon:            "icloud.svg",
		Description:     "An export of data from Apple iCloud.",
		NewOptions:      func() any { return new(Options) },
		NewFileImporter: func() timeline.FileImporter { return new(FileImporter) },
	})
	if err != nil {
		timeline.Log.Fatal("registering data source", zap.Error(err))
	}
}

// Options configures the data source.
type Options struct {
	// The ID of the owner entity. REQUIRED if entity is to be related in DB.
	OwnerEntityID uint64 `json:"owner_entity_id"`

	// Whether to import recently deleted items.
	RecentlyDeleted bool `json:"recently_deleted"`
}

// FileImporter implements the timeline.FileImporter interface.
type FileImporter struct{}

// The folders of a photos export. They have been seen both directly in the root of the
// archive, and in a folder there that has the name of the archive.
const (
	photosFolder          = "Photos"
	recentlyDeletedFolder = "Recently Deleted"
	albumsFolder          = "Albums"
	memoriesFolder        = "Memories"
)

// The names of archives may have a number added by the browser, if they have been
// downloaded more than once: "iCloud Photos Part 1 of 4(1).zip"
var (
	photosArchiveName = regexp.MustCompile(`^iCloud Photos( Part \d+ of \d+)?( ?\(\d+\))?(\.zip)?$`)
	contactsName      = regexp.MustCompile(`^iCloud Contacts( ?\(\d+\))?\.zip$`)
	otherArchiveName  = regexp.MustCompile(`^(iCloud (Drive|Notes|Mail|Bookmarks|Calendars|Reminders|Calendars and Reminders)|` +
		`Apple (ID )?[Aa]ccount and device information|Apple Media Services information)( Part \d+ of \d+)?( ?\(\d+\))?\.zip$`)
	photoDetailsName = regexp.MustCompile(`^Photo Details([- ]?\(?\d+\)?)?\.csv$`)
)

// Recognize returns whether the file or folder is supported.
func (FileImporter) Recognize(_ context.Context, dirEntry timeline.DirEntry, _ timeline.RecognizeParams) (timeline.Recognition, error) {
	switch name := dirEntry.Name(); {
	case photosArchiveName.MatchString(name):
		return timeline.Recognition{Confidence: 1}, nil
	case contactsName.MatchString(name):
		return timeline.Recognition{Notice: "Apple contacts can't be imported in this form. Unzip it, and choose the .vcf files that are inside."}, nil
	case otherArchiveName.MatchString(name):
		return timeline.Recognition{Notice: "Only the photos in an Apple export can be imported, not this part, so keep it. " +
			"If there are documents or photos inside, you can unzip it and choose those."}, nil
	case dirEntry.IsDir() && len(photoRoots(dirEntry, path.Ext(name) == ".zip")) > 0:
		return timeline.Recognition{Confidence: .95}, nil // it has been renamed or unzipped
	}
	return timeline.Recognition{}, nil
}

// photoRoots returns the folders that have the photos and albums folders in them: either
// the root of the export, or folders in it. If the latter are not wanted, it doesn't look there.
func photoRoots(d timeline.DirEntry, subfolders bool) []string {
	isRoot := func(folder string) bool {
		entries, err := d.ReadDir(path.Join(folder, photosFolder))
		return err == nil && slices.ContainsFunc(entries, func(entry fs.DirEntry) bool {
			return photoDetailsName.MatchString(entry.Name())
		})
	}
	if isRoot(".") {
		return []string{"."}
	}
	if !subfolders {
		return nil
	}
	entries, err := d.ReadDir(".")
	if err != nil {
		return nil
	}
	var roots []string
	for _, entry := range entries {
		if entry.IsDir() && isRoot(entry.Name()) {
			roots = append(roots, entry.Name())
		}
	}
	return roots
}

// FileImport imports data from a file or folder.
func (fi *FileImporter) FileImport(ctx context.Context, dirEntry timeline.DirEntry, params timeline.ImportParams) error {
	dsOpt := params.DataSourceOptions.(*Options)

	roots := photoRoots(dirEntry, true)
	if len(roots) == 0 {
		// there may be a part with photos but without the list of them
		roots = append(roots, ".")
		if entries, err := dirEntry.ReadDir("."); err == nil {
			for _, entry := range entries {
				if entry.IsDir() {
					roots = append(roots, entry.Name())
				}
			}
		}
	}

	for _, root := range roots {
		imp := &importer{
			d:       dirEntry,
			root:    root,
			params:  params,
			options: *dsOpt,
			owner:   timeline.Entity{ID: dsOpt.OwnerEntityID},
			listed:  make(map[string]struct{}),
		}
		if err := imp.importPhotos(ctx); err != nil {
			return err
		}
		for _, folder := range []string{albumsFolder, memoriesFolder} {
			if err := imp.importCollections(ctx, folder); err != nil {
				return err
			}
		}
	}

	if err := params.Report.AddUnread(dirEntry, describeUnread); err != nil {
		return fmt.Errorf("looking for files that were not imported: %w", err)
	}
	return nil
}

// importer imports the photos and albums in one folder.
type importer struct {
	d       timeline.DirEntry
	root    string
	params  timeline.ImportParams
	options Options
	owner   timeline.Entity
	listed  map[string]struct{} // paths of photos that the CSV files mention
}

const yes = "yes"

func (imp *importer) importPhotos(ctx context.Context) error {
	entries, err := imp.readDir(photosFolder)
	if err != nil {
		return err
	}

	// TODO: parallelize this for faster imports
	for _, entry := range entries {
		if entry.IsDir() || !photoDetailsName.MatchString(entry.Name()) {
			continue
		}
		csvPath := path.Join(imp.root, photosFolder, entry.Name())
		rows, err := imp.readCSV(csvPath)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := imp.importPhoto(csvPath, row); err != nil {
				return err
			}
		}
	}

	// import what's not in the lists too, because it may be described in another part of
	// the export, or in a file that couldn't be read
	folders := []string{photosFolder}
	if imp.options.RecentlyDeleted {
		folders = append(folders, recentlyDeletedFolder)
	}
	for _, folder := range folders {
		entries, err := imp.readDir(folder)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			imgPath := imp.path(folder, entry.Name())
			if _, ok := imp.listed[imgPath]; ok || entry.IsDir() {
				continue
			}
			if _, supported := media.ItemClassByExtension(entry.Name()); !supported {
				continue
			}
			item := imp.photoItem(imgPath)
			if item == nil {
				continue
			}
			imp.extractMetadata(imgPath, item)
			imp.sendPhoto(imgPath, item)
		}
	}
	return nil
}

func (imp *importer) importPhoto(csvPath string, row csvRow) error {
	if err := imp.params.Continue(); err != nil {
		return err
	}
	imgName := row.get("imgName", "imageName")
	if imgName == "" {
		imp.params.Report.Problem(csvPath, "an entry is laid out in a way that this app doesn't know")
		return nil
	}

	folder := photosFolder
	deleted := strings.EqualFold(row.get("deleted"), yes)
	if deleted {
		folder = recentlyDeletedFolder
	}
	imgPath := imp.path(folder, imgName)
	imp.listed[imgPath] = struct{}{}

	// skip deleted items if preferred
	if deleted && !imp.options.RecentlyDeleted {
		imp.params.Report.MarkRead(imgPath)
		return nil
	}

	if _, supported := media.ItemClassByExtension(imgName); !supported {
		return nil // if it's here, the report will mention it
	}
	if !timeline.FileExistsFS(imp.d.FS, imgPath) {
		imp.params.Report.Expect(reportKey(imgPath)) // it should be in another part
		return nil
	}

	item := imp.photoItem(imgPath)
	if item == nil {
		return nil
	}
	item.Metadata = timeline.Metadata{
		"iCloud file checksum": row.get("fileChecksum"),
		"View count":           row.get("viewCount"),
		"iCloud import date":   row.get("importDate"),
	}
	if strings.EqualFold(row.get("favorite"), yes) {
		item.Metadata["Favorited"] = true
	}
	if strings.EqualFold(row.get("hidden"), yes) {
		item.Metadata["Hidden"] = true
	}
	if deleted {
		item.Metadata["Deleted"] = true
	}
	imp.extractMetadata(imgPath, item)

	// the date in the photo is better, but it doesn't always have one
	if created := row.get("originalCreationDate"); created != "" && item.Timestamp.IsZero() {
		ts, err := timeline.ParseTimeInAnyLayout(created, dateLayouts...)
		if err != nil {
			imp.params.Report.Problem(csvPath, "a date is in a format that this app doesn't know, like \""+created+"\"")
		}
		item.Timestamp = ts
	}

	imp.sendPhoto(imgPath, item)
	return nil
}

// dateLayouts are the ways in which dates have been seen in Photo Details.csv.
var dateLayouts = []string{
	"Monday January 2,2006 3:04 PM MST",
	"Monday, January 2, 2006 3:04 PM MST",
	"2006-01-02T15:04:05Z07:00",
	"2006-01-02 15:04:05",
}

func (imp *importer) sendPhoto(imgPath string, item *timeline.Item) {
	ig := &timeline.Graph{Item: item}
	media.ConnectMotionPhoto(imp.params.Log, imp.d.FS, imgPath, ig)
	imp.params.Pipeline <- ig
}

// photoItem returns an item for the photo or video, or nil if it should be skipped because
// it's part of a live photo, in which case we connect it when we process the image file.
func (imp *importer) photoItem(imgPath string) *timeline.Item {
	imp.params.Report.MarkRead(imgPath)
	imp.params.Report.Found(reportKey(imgPath))
	if media.IsSidecarVideo(imp.d.FS, imgPath) {
		return nil
	}
	class, _ := media.ItemClassByExtension(imgPath)
	return &timeline.Item{
		Classification:       class,
		Owner:                imp.owner,
		IntermediateLocation: imgPath,
		Content: timeline.ItemData{
			Filename: path.Base(imgPath),
			Data: func(_ context.Context) (io.ReadCloser, error) {
				return imp.d.FS.Open(imgPath) // this already has the DirEntry Filename
			},
		},
	}
}

// reportKey returns a key for a photo that is the same in every part of an export.
func reportKey(imgPath string) string {
	return "icloud/" + path.Base(path.Dir(imgPath)) + "/" + path.Base(imgPath)
}

// extractMetadata gets as much metadata as possible from the picture.
func (imp *importer) extractMetadata(imgPath string, item *timeline.Item) {
	_, err := media.ExtractAllMetadata(imp.params.Log, imp.d.FS, imgPath, item, timeline.MetaMergeAppend)
	if err != nil {
		imp.params.Log.Warn("extracting metadata",
			zap.String("file", imgPath),
			zap.Error(err))
	}
}

// importCollections imports the albums or memories in a folder. Each is a CSV file.
func (imp *importer) importCollections(ctx context.Context, folder string) error {
	entries, err := imp.readDir(folder)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.EqualFold(path.Ext(entry.Name()), ".csv") {
			continue
		}
		csvPath := path.Join(imp.root, folder, entry.Name())

		// this is an automatic album that isn't particularly interesting or relevant; skip it
		if entry.Name() == "RAW.csv" {
			imp.params.Report.MarkRead(path.Join(imp.d.Filename, csvPath))
			continue
		}

		rows, err := imp.readCSV(csvPath)
		if err != nil {
			return err
		}
		if err := imp.importCollection(ctx, csvPath, rows); err != nil {
			return err
		}
	}
	return nil
}

func (imp *importer) importCollection(ctx context.Context, csvPath string, rows []csvRow) error {
	coll := &timeline.Item{
		Classification: timeline.ClassCollection,
		Content: timeline.ItemData{
			Data: timeline.StringData(strings.TrimSuffix(path.Base(csvPath), path.Ext(csvPath))),
		},
		Owner: imp.owner,
	}

	for pos, row := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := imp.params.Continue(); err != nil {
			return err
		}

		// the name of this column has changed, but there never were others
		imgName := row.get("imgName", "imageName", "Images")
		if imgName == "" {
			imgName = strings.TrimSpace(row.values[0])
		}
		if imgName == "" {
			continue
		}
		if _, supported := media.ItemClassByExtension(imgName); !supported {
			imp.params.Report.Problem(csvPath, "an entry isn't a photo or video that this app knows")
			continue
		}
		imgPath := imp.path(photosFolder, imgName)
		if !timeline.FileExistsFS(imp.d.FS, imgPath) {
			imp.params.Report.Problem(csvPath, "a photo or video in this album isn't in the same part of the export, so it was left out of the album")
			continue
		}

		item := imp.photoItem(imgPath)
		if item == nil {
			continue
		}
		imp.extractMetadata(imgPath, item)
		ig := &timeline.Graph{Item: item}
		ig.ToItemWithValue(timeline.RelInCollection, coll, pos)
		imp.params.Pipeline <- ig
	}
	return nil
}

// path returns the path in the file system of a file in one of the folders.
func (imp *importer) path(folder, name string) string {
	return path.Join(imp.d.Filename, imp.root, folder, name)
}

// readDir reads one of the folders, which are all optional, in natural order.
func (imp *importer) readDir(folder string) ([]fs.DirEntry, error) {
	entries, err := imp.d.ReadDir(path.Join(imp.root, folder))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(entries, func(a, b fs.DirEntry) int {
		switch {
		case natural.Less(a.Name(), b.Name()):
			return -1
		case natural.Less(b.Name(), a.Name()):
			return 1
		}
		return 0
	})
	return entries, nil
}

// csvRow is a row in a CSV file with a header. It has at least one value.
type csvRow struct {
	columns map[string]int // lowercase name => index
	values  []string
}

// get returns the value of the first of the columns that there is, or an empty string.
func (row csvRow) get(names ...string) string {
	for _, name := range names {
		if i, ok := row.columns[strings.ToLower(name)]; ok && i < len(row.values) {
			return strings.TrimSpace(row.values[i])
		}
	}
	return ""
}

// readCSV returns the rows of a CSV file, without the header. If the file can't be
// (completely) read, it adds that to the report and returns the rows before the problem.
func (imp *importer) readCSV(csvPath string) ([]csvRow, error) {
	fpath := path.Join(imp.d.Filename, csvPath)
	imp.params.Report.MarkRead(fpath)

	data, err := fs.ReadFile(imp.d.FS, fpath)
	if err != nil {
		imp.params.Report.Problem(csvPath, "this file could not be read ("+err.Error()+")")
		return nil, imp.params.Continue()
	}
	csvr := csv.NewReader(bytes.NewReader(bytes.TrimPrefix(data, []byte("\ufeff"))))
	csvr.FieldsPerRecord = -1
	csvr.LazyQuotes = true

	columns := make(map[string]int)
	var rows []csvRow
	for {
		values, err := csvr.Read()
		if errors.Is(err, io.EOF) {
			return rows, nil
		}
		if err != nil {
			imp.params.Report.Problem(csvPath, "this file is damaged or incomplete ("+err.Error()+")")
			return rows, nil
		}
		if len(columns) == 0 {
			for i, name := range values {
				columns[strings.ToLower(strings.TrimSpace(name))] = i
			}
			continue
		}
		rows = append(rows, csvRow{columns, values})
	}
}

// describeUnread returns what kind of data a file has.
func describeUnread(fpath string) string {
	if slices.Contains(strings.Split(path.Dir(fpath), "/"), recentlyDeletedFolder) {
		return "recently deleted photos and videos"
	}
	return "files of a kind that this app doesn't know"
}
