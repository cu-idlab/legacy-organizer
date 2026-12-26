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

package googlephotos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/maruel/natural"
	"github.com/timelinize/timelinize/datasources/media"
	"github.com/timelinize/timelinize/timeline"
	"go.uber.org/zap"
)

func (fimp *FileImporter) listFromTakeoutArchive(ctx context.Context, opt timeline.ImportParams, dirEntry timeline.DirEntry) error {
	var checkpoint string
	if opt.Checkpoint != nil {
		err := json.Unmarshal(opt.Checkpoint, &checkpoint)
		if err != nil {
			return fmt.Errorf("decoding checkpoint: %w", err)
		}
	}

	albumFolders, err := fs.ReadDir(dirEntry.FS, dirEntry.Filename)
	if err != nil {
		return fmt.Errorf("getting album list from %s: %w", dirEntry.FullPath(), err)
	}

	// We don't use Walk() because we need to know which files are in a folder to match
	// the media files with their metadata sidecar files (.json). See
	// determineMediaFilenameInArchive for how that's done.
	for _, albumFolder := range albumFolders {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !albumFolder.IsDir() {
			continue
		}

		thisAlbumFolderPath := path.Join(dirEntry.Filename, albumFolder.Name())

		// read album folder contents, then sort in what I think is the same way
		// Google does before truncating long filenames
		albumItems, err := fs.ReadDir(dirEntry.FS, thisAlbumFolderPath)
		if err != nil {
			return fmt.Errorf("reading album directory: %w", err)
		}

		albumMetaFilename, albumMeta, err := readAlbumMetadata(dirEntry, thisAlbumFolderPath, albumItems)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				opt.Log.Warn("album metadata not found; maybe it is in another archive or this folder is not an album",
					zap.String("folder_path", thisAlbumFolderPath),
					zap.Error(err))
			} else {
				opt.Log.Error("could not open album metadata",
					zap.String("folder_path", thisAlbumFolderPath),
					zap.Error(err))
				opt.Report.Problem(thisAlbumFolderPath, "the title of this album could not be read")
			}
		} else {
			opt.Report.MarkRead(path.Join(thisAlbumFolderPath, albumMetaFilename))
		}
		if dayFolder.MatchString(albumMeta.Title) {
			albumMeta = albumArchiveMetadata{} // not an album that somebody made
		}

		sort.Slice(albumItems, func(i, j int) bool {
			iName, jName := albumItems[i].Name(), albumItems[j].Name()
			iNameNoExt, jNameNoExt := strings.TrimSuffix(iName, path.Ext(iName)), strings.TrimSuffix(jName, path.Ext(jName))
			// first sort by length
			if len(iNameNoExt) != len(jNameNoExt) {
				return len(iNameNoExt) < len(jNameNoExt)
			}
			// then use natural sort; i.e. [a1, a20, a10] => [a1, a10, a20]
			return natural.Less(albumItems[i].Name(), albumItems[j].Name())
		})

		fimp.mediaNames = nil
		for _, d := range albumItems {
			if path.Ext(d.Name()) != ".json" {
				fimp.mediaNames = append(fimp.mediaNames, d.Name())
			}
		}

		for _, d := range albumItems {
			if d.Name() == albumMetaFilename {
				continue
			}

			// make pauses more responsive
			if err := opt.Continue(); err != nil {
				return err
			}

			fpath := path.Join(thisAlbumFolderPath, d.Name())
			if checkpoint != "" {
				if fpath != checkpoint {
					opt.Report.MarkRead(fpath) // by the part of the import before the interruption
					continue                   // keep going until we find the checkpoint position
				}
				checkpoint = "" // at the checkpoint; clear it so we process all further items
			}
			if err := fimp.processAlbumItem(ctx, albumMeta, thisAlbumFolderPath, d, opt, dirEntry); err != nil {
				return fmt.Errorf("processing album item '%s': %w", fpath, err)
			}
		}
	}

	if err := opt.Report.AddUnread(dirEntry, describeUnread); err != nil {
		return fmt.Errorf("looking for files that were not imported: %w", err)
	}

	return nil
}

func (fimp *FileImporter) processAlbumItem(ctx context.Context, albumMeta albumArchiveMetadata, folderPath string, d fs.DirEntry, opt timeline.ImportParams, dirEntry timeline.DirEntry) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// skip directories (there shouldn't be any in the first place... since Google Photos doesn't support sub-albums)
	if d.IsDir() {
		return nil
	}

	fpath := path.Join(folderPath, d.Name())

	// skip sidecar movie files ("live photos") because we'll connect them when
	// we process the actual photograph (hopefully they're in the same archive!)
	if media.IsSidecarVideo(dirEntry.FS, fpath) {
		opt.Report.MarkRead(fpath)
		return nil
	}

	var itemMeta mediaArchiveMetadata

	// this could be either the media file itself, or a metadata sidecar file; we
	// need the path to the media file, so start by assuming that's what this is
	mediaFilePath := fpath

	// if this is a JSON sidecar file, get the metadata it contains
	if path.Ext(fpath) == ".json" {
		data, err := fs.ReadFile(dirEntry.FS, fpath)
		if err == nil {
			err = ignoreWrongTypes(json.Unmarshal(data, &itemMeta))
		}
		if err != nil {
			// one bad file shouldn't prevent importing the other ones
			opt.Log.Error("could not read item metadata", zap.String("sidecar_file", fpath), zap.Error(err))
			opt.Report.MarkRead(fpath)
			opt.Report.Problem(fpath, "the details of this photo or video, like its date, are damaged or incomplete")
			return nil
		}

		// Some JSON files in albums (other than the album metadata) are something else,
		// like comments and print orders, so make sure it contained what every photo has.
		// This is not marked as read, so that the report mentions it.
		if itemMeta.Title == "" || (itemMeta.URL == "" && itemMeta.PhotoTakenTime.Timestamp == "") {
			return nil
		}
		opt.Report.MarkRead(fpath)

		// we don't totally trust the timstamp in the metadata file, but we'll
		// take it in case the actual media file doesn't contain any
		itemMeta.parsedPhotoTakenTime, err = itemMeta.timestamp()
		if err != nil && !errors.Is(err, errNoTimestamp) {
			opt.Report.Problem(fpath, "the date of this photo or video is in a format that this app doesn't know")
		}

		mediaFilePath = fimp.determineMediaFilenameInArchive(fpath, itemMeta)
		opt.Log.Debug("mapped sidecar to target media file",
			zap.String("sidecar_file", fpath),
			zap.String("target_file", mediaFilePath))
	} else {
		itemMeta.source = dirEntry
		opt.Report.MarkRead(fpath)
	}

	// the sidecar and the media file may be in different archives
	if itemMeta.source.FS == nil {
		opt.Report.Expect(fimp.retrievalKey(mediaFilePath))
	} else {
		opt.Report.Found(fimp.retrievalKey(mediaFilePath))
	}

	ig := fimp.makeItemGraph(mediaFilePath, itemMeta, albumMeta, opt)

	// ensure item is within configured timeframe before continuing
	if !opt.Timeframe.Contains(ig.Item.Timestamp) {
		opt.Log.Debug("item is outside timeframe", zap.String("filename", fpath))
		return nil
	}

	// Between the JSON file and the actual media file, we typically prefer the
	// filename in the JSON file and everything else that overlaps in the media
	// file, since Google's metadata is known to be wrong sometimes (!?). However,
	// in a rare singular case of corrupted input, I have found non-nil timestamp
	// data that was completely wrong in the mvhd box of an MP4 file, captured on
	// an Android phone, with several other videos even that same hour that were
	// correct / not corrupted. The corrupted timestamp was 4165689599 (confirmed
	// via ffprobe), which apparently equates to 2036-01-01, but should have been
	// 2016-11-27. (The time was also truncated.) I can't explain the corruption.
	// I think in general, photos and videos from Google Takeout aren't from the
	// future, and probably aren't RIGHT at midnight on New Years (okay to be fair,
	// that's not so unlikely) -- maybe we can prefer the metadata timestamp in
	// those cases; though I'm not sure if this heuristic is reliable.
	if path.Ext(fpath) == ".json" {
		// metadata file should have good filename and metadata, but we prefer
		// the embedded timestamp if possible
		ig.Item.Retrieval.FieldUpdatePolicies = map[string]timeline.FieldUpdatePolicy{
			"filename":         timeline.UpdatePolicyOverwriteExisting,
			"metadata":         timeline.UpdatePolicyPreferIncoming, // applied per-key, so keys unique to this file will be kept
			"timestamp":        timeline.UpdatePolicyPreferExisting,
			"timespan":         timeline.UpdatePolicyPreferExisting,
			"timeframe":        timeline.UpdatePolicyPreferExisting,
			"time_offset":      timeline.UpdatePolicyPreferExisting,
			"time_uncertainty": timeline.UpdatePolicyPreferExisting,
			"latlon":           timeline.UpdatePolicyPreferExisting,
			"altitude":         timeline.UpdatePolicyPreferExisting,
		}
	} else {
		// always use the embedded timestamp, unless it looks like it is bad (I've encountered
		// several corrupt or very wrong embedded timestamps that actually cause UI bugs b/c
		// they're so wrong they can't be serialized to JSON) -- the processor will also try to
		// clear them, but in our case there are timestamps that generically "look valid", yet
		// we can know are invalid, and in those cases we can likely lean on the timestamp in
		// the JSON file, so we just need to adjust the update policy for timestamps based on
		// what we can infer about the timestamp
		tsUpdatePolicy := timeline.UpdatePolicyOverwriteExisting
		if isBadTimestamp(ig.Item.Timestamp) {
			tsUpdatePolicy = timeline.UpdatePolicyKeepExisting
			ig.Item.Timestamp = time.Time{}
		}
		ig.Item.Retrieval.FieldUpdatePolicies = map[string]timeline.FieldUpdatePolicy{
			"data":                  timeline.UpdatePolicyOverwriteExisting,
			"original_location":     timeline.UpdatePolicyOverwriteExisting,
			"intermediate_location": timeline.UpdatePolicyOverwriteExisting,
			"filename":              timeline.UpdatePolicyPreferExisting,
			"metadata":              timeline.UpdatePolicyPreferIncoming,
			"timestamp":             tsUpdatePolicy,
			"timespan":              tsUpdatePolicy,
			"timeframe":             tsUpdatePolicy,
			"time_offset":           tsUpdatePolicy,
			"time_uncertainty":      tsUpdatePolicy,
			"latlon":                timeline.UpdatePolicyPreferIncoming,
			"altitude":              timeline.UpdatePolicyPreferIncoming,
		}

		media.ConnectMotionPhoto(opt.Log, dirEntry, mediaFilePath, ig)
	}

	// if item has an "-edited" variant, relate it
	if editedPath := fimp.findEdited(mediaFilePath); editedPath != "" {
		mediaFilePath = editedPath
		edited := fimp.makeItemGraph(mediaFilePath, itemMeta, albumMeta, opt)
		ig.ToItem(timeline.RelEdit, edited.Item)
	}

	ig.Checkpoint = fpath

	opt.Pipeline <- ig

	return nil
}

func (fimp *FileImporter) makeItemGraph(mediaFilePath string, itemMeta mediaArchiveMetadata, albumMeta albumArchiveMetadata, opt timeline.ImportParams) *timeline.Graph {
	item := &timeline.Item{
		Classification: timeline.ClassMedia,
		// timestamp is not set here (we prefer timestamp embedded in file itself first, below)
		Location:             itemMeta.location(),
		IntermediateLocation: mediaFilePath,
		Content: timeline.ItemData{
			Filename: itemMeta.Title,
		},
		Metadata: timeline.Metadata{
			"Description":  itemMeta.Description,
			"Local folder": itemMeta.GooglePhotosOrigin.MobileUpload.DeviceFolder.LocalFolderName,
			"Device type":  itemMeta.GooglePhotosOrigin.MobileUpload.DeviceType,
			"Views":        string(itemMeta.ImageViews),
			"URL":          itemMeta.URL,
		},
	}
	if itemMeta.source.FS != nil {
		// don't send filename since we can't trust the filename we have here;
		// Google Takeout likes to truncate them, and also remove/replace special
		// characters without any indication of the original filename

		item.Content.Data = func(_ context.Context) (io.ReadCloser, error) {
			return itemMeta.source.FS.Open(path.Join(itemMeta.source.Filename, mediaFilePath))
		}

		// add metadata contained in the image file itself; note that this overwrites any overlapping
		// metadata that has already been filled in -- except timestamp which is not in the Metadata
		// field; however, apparently (according to the PhotoStructure devs), the timestamp in the
		// actual photo file is often more accurate than any in a sidecar metadata file, so prefer
		// the embedded timestamp first, and if there isn't one, then use the sidecar data
		_, err := media.ExtractAllMetadata(opt.Log, itemMeta.source.FS, path.Join(itemMeta.source.Filename, mediaFilePath), item, timeline.MetaMergeReplaceEmpty)
		if err != nil {
			opt.Log.Warn("extracting metadata", zap.Error(err))
		}
	}

	// set a timestamp if we only have the metadata file
	if item.Timestamp.IsZero() {
		item.Timestamp = itemMeta.parsedPhotoTakenTime
	}

	// the retrieval key is crucial so that we can store what data we have from an item
	// as we get it, without getting the whole item, even across different imports; it
	// consists of the data source name to avoid conflicts with other DSes, the name of
	// the archive (with the index part removed, of course, since a metadata file in
	// -001.zip might have its media file in -002.zip, but they should have the same
	// retrieval key; this does rely on them not being renamed), and the expected path
	// of the media file within the archive (if we're on the media file, it's just that
	// path, but if we're on the sidecar JSON file, we have to construct it with heuristics
	// since Google's naming convention isn't documented)
	item.Retrieval.SetKey(fimp.retrievalKey(mediaFilePath))

	// since we don't know the filename if we are on the picture file,
	// and we don't know the data if we are on the metadata file, tell
	// the processor that a nil value of these means that we don't know
	// what it is, rather than us asserting that it's intentionally nil
	// (this is crucial to allow us to process takeouts with duplicates
	// without having duplicates in the timeline)
	item.Retrieval.UniqueConstraints = map[string]bool{
		"filename": item.Content.Filename != "",
		"data":     item.Content.Data != nil,
	}

	ig := &timeline.Graph{Item: item}

	// add to album/collection
	if albumMeta.Title != "" || albumMeta.Description != "" {
		// prefer title, but use description if that's all we have for some reason
		albumTitle := albumMeta.Title
		if albumTitle == "" {
			albumTitle = albumMeta.Description
			albumMeta.Description = ""
		}
		ig.ToItem(timeline.RelInCollection, &timeline.Item{
			Classification: timeline.ClassCollection,
			Content: timeline.ItemData{
				Data: timeline.StringData(albumTitle),
			},
			Owner: item.Owner,
			Metadata: timeline.Metadata{
				"Description": albumMeta.Description,
			},
		})
	}

	for _, person := range itemMeta.People {
		ig.ToEntity(timeline.RelIncludes, &timeline.Entity{
			Name: person.Name,
			Attributes: []timeline.Attribute{
				{
					Name:     "google_photos_name",
					Value:    person.Name,
					Identity: true,
				},
			},
		})
	}

	return ig
}

func (fimp *FileImporter) retrievalKey(mediaFilePath string) string {
	return fmt.Sprintf("%s::%s::%s", dataSourceName, fimp.exportIDFromArchiveFilename(), mediaFilePath)
}

// exportIDFromArchiveFilename returns the name of the archive without the positional
// index(es) and without the extension. It assumes a Takeout archive filename that has
// NOT been renamed.
//
// A couple examples: given an import filepath of
// "/foo/takeout-20240516T230250Z-003.zip/Takeout/Google Photos", this returns
// "takeout-20240516T230250Z", which seems to be a unique identifier for the particular
// export this archive is a part of. For newer/larger (~Q3 2025) takeouts, an import
// filepath of "/foo/takeout-20250921T1994402Z-3-009.zip/Takeout/Google Photos" (notice
// this has another component in the archive filename) returns "takeout-20250921T1994402Z",
// which is the export ID.
//
// The archive name is extracted from the import path, trimming the Google Photos subpath
// ("Takeout/Google Photos"). The archive filename is not strictly parsed; it quite naively
// just uses the name up to the second "-", as long as whatever is before the second "-"
// is the same for all archives in the group.)
func (fimp *FileImporter) exportIDFromArchiveFilename() string {
	// For "/foo/takeout-20240516T230250Z-003.zip/Takeout/Google Photos", strip the
	// "Takeout/Google Photos" suffix to terminate the path at the root of the archive
	base := filepath.Base(filepath.Dir(filepath.Dir(fimp.filename)))
	firstDashPos := strings.Index(base, "-")
	if firstDashPos < 0 {
		return base
	}
	secondDashPosRelative := strings.Index(base[firstDashPos+1:], "-")
	if secondDashPosRelative <= 0 {
		return base
	}
	absoluteSecondDashPos := firstDashPos + 1 + secondDashPosRelative
	return base[:absoluteSecondDashPos]
}

const albumMetadataFilename = "metadata.json"

type albumArchiveMetadata struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Access      string `json:"access"`
	Date        struct {
		Timestamp flexString `json:"timestamp"`
		Formatted string     `json:"formatted"`
	} `json:"date"`
	GeoData struct {
		Latitude      float64 `json:"latitude"`
		Longitude     float64 `json:"longitude"`
		Altitude      float64 `json:"altitude"`
		LatitudeSpan  float64 `json:"latitudeSpan"`
		LongitudeSpan float64 `json:"longitudeSpan"`
	} `json:"geoData"`
	SharedAlbumComments []struct {
		Text         string `json:"text,omitempty"`
		CreationTime struct {
			Timestamp flexString `json:"timestamp"`
			Formatted string     `json:"formatted"`
		} `json:"creationTime"`
		ContentOwnerName string `json:"contentOwnerName"`
		Liked            bool   `json:"liked,omitempty"`
	} `json:"sharedAlbumComments"`
}

type mediaArchiveMetadata struct {
	Title        string     `json:"title"`
	Description  string     `json:"description"`
	ImageViews   flexString `json:"imageViews"`
	CreationTime struct {
		Timestamp flexString `json:"timestamp"`
		Formatted string     `json:"formatted"`
	} `json:"creationTime"`
	PhotoTakenTime struct {
		Timestamp flexString `json:"timestamp"`
		Formatted string     `json:"formatted"`
	} `json:"photoTakenTime"`
	GeoData struct {
		Latitude      float64 `json:"latitude"`
		Longitude     float64 `json:"longitude"`
		Altitude      float64 `json:"altitude"`
		LatitudeSpan  float64 `json:"latitudeSpan"`
		LongitudeSpan float64 `json:"longitudeSpan"`
	} `json:"geoData"`
	GeoDataExif struct {
		Latitude      float64 `json:"latitude"`
		Longitude     float64 `json:"longitude"`
		Altitude      float64 `json:"altitude"`
		LatitudeSpan  float64 `json:"latitudeSpan"`
		LongitudeSpan float64 `json:"longitudeSpan"`
	} `json:"geoDataExif"`
	People []struct {
		Name string `json:"name"`
	} `json:"people"`
	URL                string `json:"url"`
	GooglePhotosOrigin struct {
		MobileUpload struct {
			DeviceFolder struct {
				LocalFolderName string `json:"localFolderName"`
			} `json:"deviceFolder"`
			DeviceType string `json:"deviceType"`
		} `json:"mobileUpload"`
		Composition struct {
			Type string `json:"type"`
		} `json:"composition"`
	} `json:"googlePhotosOrigin"`
	PhotoLastModifiedTime struct {
		Timestamp flexString `json:"timestamp"`
		Formatted string     `json:"formatted"`
	} `json:"photoLastModifiedTime"`

	parsedPhotoTakenTime time.Time
	source               timeline.DirEntry // the parent DirEntry (not representing the actual file itself; the one we're starting the import from)
}

func (m mediaArchiveMetadata) location() timeline.Location {
	loc := timeline.Location{}
	if m.GeoData.Latitude != 0 {
		loc.Latitude = &m.GeoData.Latitude
	}
	if m.GeoData.Longitude != 0 {
		loc.Longitude = &m.GeoData.Longitude
	}
	if m.GeoData.Altitude != 0 {
		loc.Altitude = &m.GeoData.Altitude
	}
	if loc.Latitude == nil && m.GeoDataExif.Latitude != 0 {
		loc.Latitude = &m.GeoDataExif.Latitude
	}
	if loc.Longitude == nil && m.GeoDataExif.Longitude != 0 {
		loc.Longitude = &m.GeoDataExif.Longitude
	}
	if loc.Altitude == nil && m.GeoDataExif.Altitude != 0 {
		loc.Altitude = &m.GeoDataExif.Altitude
	}
	return loc
}

var errNoTimestamp = errors.New("no timestamp available")

// timestamp returns a timestamp derived from the metadata. It first
// prefers the PhotoTakenTime, then the CreationTime, then the
// PhotoLastModifiedTime. However, it has been reported by the
// PhotoStructure team that these timestamps can be wildly wrong,
// on the order of hours or days. Image metadata may be more reliable.
func (m mediaArchiveMetadata) timestamp() (time.Time, error) {
	ts := m.PhotoTakenTime.Timestamp
	if ts == "" {
		// if a photo is in multiple albums/folders, this can be different between the two
		ts = m.CreationTime.Timestamp
	}
	if ts == "" {
		ts = m.PhotoLastModifiedTime.Timestamp
	}
	if ts == "" {
		return time.Time{}, errNoTimestamp
	}
	parsed, err := strconv.ParseInt(string(ts), 10, 64)
	if err != nil {
		return time.Time{}, err
	}
	// timestamp represents UTC (no offset), so call UTC() since Unix() defaults to local offset
	return time.Unix(parsed, 0).UTC(), nil
}

// determineMediaFilenameInArchive returns the path to the media file in the archive
// that is associated with the given JSON sidecar metadata filepath.
//
// The result has to be the same whether or not the media file is in the same archive as
// its sidecar, since it's part of the retrieval key, which is what brings them together.
func (fimp *FileImporter) determineMediaFilenameInArchive(jsonFilePath string, itemMeta mediaArchiveMetadata) string {
	// target media file will be in the same directory
	dir := path.Dir(jsonFilePath)

	// the metadata contains the original filename; we use that to compute
	// what we hope is the filename in the archive based on... experience
	// (none of this is documented, but there's some writeups at TODO: link...)
	titleExt := path.Ext(itemMeta.Title)
	titleWithoutExt := []rune(strings.TrimSuffix(itemMeta.Title, titleExt))

	// Google truncates filenames longer than this (sans extension)
	const maxLength = 47
	if len(titleWithoutExt) > maxLength {
		titleWithoutExt = titleWithoutExt[:maxLength]
	}
	name := string(titleWithoutExt) + titleExt

	// If multiple files would have the same name, either because they do, or because it got
	// truncated, Google adds a number to all but the first: "IMG(1).jpg". That's also done for
	// the sidecar files, but the number is at the end there: "IMG.jpg.supplemental-metadata(1).json"
	// (we can't count them instead, since the others may be in another archive).
	if number := sidecarNumber(path.Base(jsonFilePath), itemMeta.Title); number > 0 {
		name = insertBeforeExt(name, fmt.Sprintf("(%d)", number))
	}

	if found := findMedia(fimp.mediaNames, name); found != "" {
		return path.Join(dir, found)
	}

	// the media file isn't here; it may be in another archive, so do our best to get its exact name
	return path.Join(dir, forbiddenCharacters.Replace(name))
}

// forbiddenCharacters replaces the characters that Google is known to replace in filenames.
var forbiddenCharacters = strings.NewReplacer("&", "_", "?", "_", "%", "_", "'", "_", "/", "_")

// findEdited returns the path of the edited variant of a media file, or an empty string
// if it has none in the folder that's being imported.
func (fimp *FileImporter) findEdited(mediaFilePath string) string {
	dir, name := path.Split(mediaFilePath)
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	number := numberSuffix.FindString(stem) // the edited variant of IMG(1).jpg is IMG-edited(1).jpg
	for _, suffix := range editedSuffixes {
		edited := strings.TrimSuffix(stem, number) + suffix + number + ext
		for _, candidate := range fimp.mediaNames {
			if normalizeName(candidate) == normalizeName(edited) {
				return path.Join(dir, candidate)
			}
		}
	}
	return ""
}

// isBadTimestamp tries to detect timestamps that are bad/corrupted, which would generally come from
// embedded metadata like EXIF or XMP, where either there is a parser bug or actual corruption. I have
// encountered both on my data sets, and I've encountered these specific situations.
// The processor will actually strip timestamps that are invalid (like, year is super out-of-range and
// can't be serialized by JSON), but in the case of a corrupt offset (TZ), it will only strip the offset;
// but in our case we can do better than that probably, since the sidecar json file usually has a valid
// and correct timestamp in the rare case the EXIF/XMP data is wrong. So we want to prefer the timestamp
// from the JSON when we detect a timestamp that the processor may still consider valid, but which we
// assume is probably wrong. For example: future year, exactly midnight on new years, or corrupted
// offset. In these cases, the timestamp from JSON should be preferred. In order to prefer the JSON
// timestamp, we need to clear any bad, embedded timestamp, since otherwise it will be preferred.
func isBadTimestamp(t time.Time) bool {
	futureYear := t.Year() > time.Now().Year()
	exactlyMidnightOnNewYears := t.Month() == time.January && t.Day() == 1 && t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0

	const maxTimezoneOffsetSecFromUTC = 50400 // most distant time zone from UTC is apparently +-14 hours
	_, offsetSec := t.Zone()
	offsetCorrupted := offsetSec > maxTimezoneOffsetSecFromUTC || offsetSec < -maxTimezoneOffsetSecFromUTC

	return t.IsZero() || futureYear || exactlyMidnightOnNewYears || offsetCorrupted
}
