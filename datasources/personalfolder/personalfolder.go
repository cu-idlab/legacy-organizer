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

// Package personalfolder implements a data source for folders that people put together themselves:
// scanned photos, letters, home movies, recipes, and anything else that didn't come from a platform.
//
// Nothing describes such files except for the files themselves, and the names of the files and folders. So this
// data source keeps the folders as they are, looks for dates in names, and leaves a file without a date
// if it can't find one. In particular, it doesn't use the date a file was modified, since that is
// usually when it was scanned or copied. It is only used when someone chooses to add a folder;
// it never recognizes anything, so that it doesn't compete with other data sources.
package personalfolder

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/timelinize/timelinize/datasources/media"
	"github.com/timelinize/timelinize/timeline"
	"github.com/zeebo/blake3"
	"go.uber.org/zap"
)

func init() {
	err := timeline.RegisterDataSource(timeline.DataSource{
		Name:            timeline.PersonalFolderDataSource,
		Title:           "Personal folder",
		Icon:            "folder.svg",
		NewOptions:      func() any { return new(Options) },
		NewFileImporter: func() timeline.FileImporter { return new(FileImporter) },
	})
	if err != nil {
		timeline.Log.Fatal("registering data source", zap.Error(err))
	}
}

// Options configures the data source.
type Options struct {
	// What to call the folder in the archive. It must be a valid name; see CleanName.
	Name string `json:"name"`

	// The ID of the entity the files belong to.
	OwnerEntityID uint64 `json:"owner_entity_id"`
}

// FileImporter adds a personal folder.
type FileImporter struct{}

// Recognize never recognizes anything; see the package documentation.
func (FileImporter) Recognize(context.Context, timeline.DirEntry, timeline.RecognizeParams) (timeline.Recognition, error) {
	return timeline.Recognition{}, nil
}

// FileImport adds everything in the folder.
func (FileImporter) FileImport(ctx context.Context, dirEntry timeline.DirEntry, params timeline.ImportParams) error {
	opt := params.DataSourceOptions.(*Options)
	if !dirEntry.IsDir() {
		return errors.New("not a folder")
	}
	name := CleanName(opt.Name)
	if name == "" {
		return errors.New("the folder needs a name")
	}

	contents, err := Scan(ctx, dirEntry.FS)
	if err != nil {
		return fmt.Errorf("listing files: %w", err)
	}
	if contents.Platform != "" {
		return fmt.Errorf("this is a download from %s, not a personal folder", contents.Platform)
	}

	imp := importer{
		fsys:  dirEntry.FS,
		name:  name,
		owner: timeline.Entity{ID: opt.OwnerEntityID},
		log:   params.Log,
		now:   time.Now(),
	}
	for _, f := range contents.Files {
		if err := params.Continue(); err != nil {
			return err
		}
		ig, err := imp.graph(f)
		if err != nil {
			// the rest of the folder is still worth having; the result says what is missing
			params.Log.Error("could not read file", zap.String("file", f.Path), zap.Error(err))
			continue
		}
		select {
		case params.Pipeline <- ig:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// CleanName makes a name for a folder in the archive out of what someone typed
// or what the folder is called. It returns an empty string if nothing is left.
func CleanName(name string) string {
	name = strings.Map(func(r rune) rune {
		switch {
		case r == '/' || r == '\\':
			return '-' // the name is the first part of a path
		case r < ' ':
			return ' '
		}
		return r
	}, name)
	const maxLen = 80
	if runes := []rune(name); len(runes) > maxLen {
		name = string(runes[:maxLen])
	}
	return strings.Trim(strings.Join(strings.Fields(name), " "), " .-:")
}

type importer struct {
	fsys  fs.FS
	name  string
	owner timeline.Entity
	log   *zap.Logger
	now   time.Time
}

func (imp importer) graph(f File) (*timeline.Graph, error) {
	item, err := imp.item(f)
	if err != nil {
		return nil, err
	}
	ig := &timeline.Graph{Item: item}

	if f.Moving != nil {
		moving, err := imp.item(*f.Moving)
		if err != nil {
			imp.log.Error("could not read moving part of photo", zap.String("file", f.Moving.Path), zap.Error(err))
		} else {
			ig.ToItem(media.RelMotionPhoto, moving)
		}
	}

	folder := path.Dir(item.IntermediateLocation)
	ig.ToItem(timeline.RelInCollection, &timeline.Item{
		ID:                   folder + "/",
		Classification:       timeline.ClassCollection,
		Owner:                imp.owner,
		IntermediateLocation: folder,
		Content:              timeline.ItemData{Data: timeline.StringData(folderTitle(folder))},
	})
	return ig, nil
}

// folderTitle returns how to show a path in the archive to people.
func folderTitle(folder string) string { return strings.ReplaceAll(folder, "/", " / ") }

func (imp importer) item(f File) (*timeline.Item, error) {
	version, err := fingerprint(imp.fsys, f)
	if err != nil {
		return nil, err
	}
	location := path.Join(imp.name, f.Path)
	item := &timeline.Item{
		// The same file in the same place is the same item. If it has been edited since it was added, then it's
		// another item, so that adding the folder again gets the new version without losing the old one.
		ID:                   location + "#" + version,
		Classification:       timeline.ClassMedia,
		Owner:                imp.owner,
		IntermediateLocation: location,
		Content: timeline.ItemData{
			Filename:   path.Base(f.Path),
			MediaType:  mediaTypes[strings.ToLower(path.Ext(f.Path))],
			KeepAsFile: true,
			Data: func(context.Context) (io.ReadCloser, error) {
				return imp.fsys.Open(f.Path)
			},
		},
		Metadata: timeline.Metadata{"Folder": folderTitle(path.Dir(location))},
	}
	if f.Kind == KindDocument {
		item.Classification = timeline.ClassDocument
	} else {
		imp.readMetadata(f, item)
	}
	imp.setDate(f, item)
	return item, nil
}

func (imp importer) readMetadata(f File, item *timeline.Item) {
	defer func() {
		// this reads many formats, and one odd file should not cost someone the whole folder
		if r := recover(); r != nil {
			imp.log.Error("panic reading metadata", zap.String("file", f.Path), zap.Any("panic", r))
		}
	}()
	if _, err := media.ExtractAllMetadata(imp.log, imp.fsys, f.Path, item, timeline.MetaMergeAppend); err != nil {
		imp.log.Debug("reading metadata", zap.String("file", f.Path), zap.Error(err))
	}
}

var reScanner = regexp.MustCompile(`(?i)scan|perfection|expression \d|officejet|laserjet|deskjet|envy|imagerunner|workforce|photosmart|pixma`)

// Before this year, hardly anyone had a digital camera.
const digitalCameraYear = 1995

// setDate decides which date the item gets, if any. When called, the
// item has the date from inside the file, if there was one.
func (imp importer) setDate(f File, item *timeline.Item) {
	embedded := item.Timestamp
	if embedded.Year() < 1900 || embedded.After(imp.now.AddDate(0, 0, 1)) {
		embedded = time.Time{} // the clock wasn't set
	}
	scanned := false
	if f.Kind == KindPhoto && !embedded.IsZero() {
		_, taken := item.Metadata["Date Time Original"]
		scanned = !taken // it's only when the file was made or edited
		for _, key := range []string{"Make", "Model", "Software"} {
			if s, ok := item.Metadata[key].(string); ok && reScanner.MatchString(s) {
				scanned = true
			}
		}
	}

	written := dateFromPath(path.Join(imp.name, f.Path), imp.now)

	useWritten := !written.isZero()
	if useWritten && !embedded.IsZero() && !scanned {
		wall := time.Date(embedded.Year(), embedded.Month(), embedded.Day(), embedded.Hour(), embedded.Minute(), embedded.Second(), 0, wallClock)
		earlier := !written.end.After(wall)
		switch {
		case !earlier:
			useWritten = false // it agrees with what the file says, which is more precise, or it makes no sense
		case f.Kind == KindPhoto:
			// a photo in a folder named "Christmas 1962" was taken of an old print, but
			// one in "New Year 2020" could have been taken a few days later
			useWritten = written.end.Year() <= digitalCameraYear
		default:
			// old films and tapes get the date they were digitized
			useWritten = wall.Sub(written.end) > 365*24*time.Hour
		}
	}

	switch {
	case useWritten:
		item.Timestamp = written.start
		if written.end.After(written.start) {
			item.Timeframe = written.end
		}
		kind := "folder"
		if written.file {
			kind = "file"
		}
		item.AddMetadata(timeline.Metadata{"Date taken from": fmt.Sprintf("The name of the %s, %q", kind, written.name)}, timeline.MetaMergeReplace)
	case !embedded.IsZero() && !scanned:
		item.Timestamp = embedded
	default:
		// this doesn't tell when it's from, but it can still be a clue
		item.Timestamp = time.Time{}
		item.AddMetadata(timeline.Metadata{"File last changed": f.Modified.Format("January 2, 2006")}, timeline.MetaMergeReplace)
	}
}

// fingerprint tells versions of a file apart. Only parts of large files are read, since those will
// be read in full by the processor, and can be on a slow drive; editing a video changes
// its size, and its beginning or end.
func fingerprint(fsys fs.FS, f File) (string, error) {
	const (
		partSize = 1024 * 1024
		readAll  = 32 * partSize
	)
	file, err := fsys.Open(f.Path)
	if err != nil {
		return "", err
	}
	defer file.Close()

	h := blake3.New()
	fmt.Fprintf(h, "%d\n", f.Size)
	if seeker, ok := file.(io.ReadSeeker); ok && f.Size > readAll {
		if _, err := io.CopyN(h, seeker, partSize); err != nil {
			return "", err
		}
		if _, err := seeker.Seek(-partSize, io.SeekEnd); err != nil {
			return "", err
		}
	}
	if _, err := io.Copy(h, file); err != nil {
		return "", err
	}
	const size = 16
	return hex.EncodeToString(h.Sum(nil)[:size]), nil
}

// Types of files that can't be told from their content, or that not every
// computer knows. Other types are left to the processor to figure out.
var mediaTypes = map[string]string{
	".tif":     "image/tiff",
	".tiff":    "image/tiff",
	".jp2":     "image/jp2",
	".avif":    "image/avif",
	".pdf":     "application/pdf",
	".doc":     "application/msword",
	".docx":    "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xls":     "application/vnd.ms-excel",
	".xlsx":    "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".ppt":     "application/vnd.ms-powerpoint",
	".pptx":    "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".odt":     "application/vnd.oasis.opendocument.text",
	".ods":     "application/vnd.oasis.opendocument.spreadsheet",
	".odp":     "application/vnd.oasis.opendocument.presentation",
	".rtf":     "application/rtf",
	".wpd":     "application/vnd.wordperfect",
	".wps":     "application/vnd.ms-works",
	".pages":   "application/vnd.apple.pages",
	".numbers": "application/vnd.apple.numbers",
	".key":     "application/vnd.apple.keynote",
	".epub":    "application/epub+zip",
	".eml":     "message/rfc822",
	".ged":     "text/vnd.familysearch.gedcom",
	".csv":     "text/csv",
	".zip":     "application/zip",
}
