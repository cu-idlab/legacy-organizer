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
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/timelinize/timelinize/datasources/media"
	"github.com/timelinize/timelinize/timeline"
	"golang.org/x/text/unicode/norm"
)

// The layouts of Google Photos exports seen so far:
//
//	until ~2020  albums' metadata.json has everything in "albumData", and photos that are not in
//	             an album are in a folder for the day ("2016-08-14", "2016-08-14 #2"); the
//	             metadata of IMG.jpg is in IMG.jpg.json, and that of IMG(1).jpg in IMG.jpg(1).json
//	2020 - 2024  folders for the year instead ("Photos from 2016")
//	2024 -       the metadata of IMG.jpg is in IMG.jpg.supplemental-metadata.json, which gets cut
//	             off if it's too long, and that of IMG(1).jpg in IMG.jpg.supplemental-metadata(1).json
//
// In all of them, the names of folders and some files are in the language of the account.
// There is a sample of these in testdata/formats, which the tests import.

// takeoutFolder is the root folder of all Google Takeout exports.
const takeoutFolder = "Takeout"

// photosFolders are the names of the Google Photos folder in different languages.
var photosFolders = []string{
	"Google Photos",
	"Google Foto",
	"Google Fotos",
	"Google Fotoğraflar",
	"Google Foto's",
	"Fotky Google",
	"Zdjęcia Google",
	"Google Фото",
	"Google Снимки",
	"Google フォト",
	"Google 相册", //nolint:gosmopolitan // what Google calls it
	"Google 相簿", //nolint:gosmopolitan // what Google calls it
	"Google 포토",
}

// editedSuffixes are what's added to the name of an edited photo in different languages.
var editedSuffixes = []string{
	"-edited",
	"-modifié",
	"-modificato", //nolint:misspell // Italian
	"-bearbeitet",
	"-editado",
	"-bewerkt",
	"-edytowane",
	"-編集済み", //nolint:gosmopolitan // what Google calls it
}

var (
	// numberSuffix matches the number that's added if there would be multiple files with a name.
	numberSuffix = regexp.MustCompile(`\((\d+)\)$`)

	// dayFolder matches the name of folders that are only for the photos of some day(s).
	dayFolder = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}(( - |-)\d{4}-\d{2}-\d{2})?( #\d+)?$`)
)

// normalizeName makes names comparable: there are different ways to encode
// accented letters, and spaces that only look like one.
func normalizeName(name string) string {
	return strings.ReplaceAll(norm.NFC.String(name), "\u00a0", " ")
}

// isPhotosFolder returns whether this is the Google Photos folder in a Takeout export.
func isPhotosFolder(d timeline.DirEntry) bool {
	fullPath := d.FullPath()
	if filepath.Base(filepath.Dir(fullPath)) != takeoutFolder {
		return false
	}
	name := normalizeName(filepath.Base(fullPath))
	if slices.Contains(photosFolders, name) {
		return true
	}

	// if it's in a language we don't know, see if it has photos with metadata next to them
	if !strings.Contains(name, "Google") {
		return false
	}
	folders, err := d.ReadDir(".")
	if err != nil {
		return false
	}
	return slices.ContainsFunc(folders, func(folder fs.DirEntry) bool {
		if !folder.IsDir() {
			return false
		}
		files, err := d.ReadDir(folder.Name())
		if err != nil {
			return false
		}
		return slices.ContainsFunc(files, func(file fs.DirEntry) bool {
			if path.Ext(file.Name()) != ".json" {
				return false
			}
			return slices.ContainsFunc(files, func(other fs.DirEntry) bool {
				_, isMedia := media.ItemClassByExtension(other.Name())
				return isMedia && strings.HasPrefix(file.Name(), other.Name()+".")
			})
		})
	})
}

// readAlbumMetadata reads the file with the title and description of the album, whose
// name depends on the language: metadata.json, métadonnées.json, Metadaten.json...
// It returns the name of the file, or fs.ErrNotExist if there is none.
func readAlbumMetadata(d timeline.DirEntry, albumFolderPath string, files []fs.DirEntry) (string, albumArchiveMetadata, error) {
	var candidates []string
	for _, file := range files {
		// the names of other JSON files usually have the extension of the photo in them
		if stem, isJSON := strings.CutSuffix(file.Name(), ".json"); isJSON && !strings.Contains(stem, ".") {
			candidates = append(candidates, file.Name())
		}
	}
	slices.SortStableFunc(candidates, func(a, b string) int {
		switch {
		case a == albumMetadataFilename:
			return -1
		case b == albumMetadataFilename:
			return 1
		}
		return 0
	})

	var firstErr error
	for _, name := range candidates {
		data, err := fs.ReadFile(d.FS, path.Join(d.Filename, albumFolderPath, name))
		if err == nil {
			var file struct {
				albumArchiveMetadata
				AlbumData *albumArchiveMetadata `json:"albumData"`

				// photos have this, and albums don't
				PhotoTakenTime any `json:"photoTakenTime"`
			}
			err = ignoreWrongTypes(json.Unmarshal(data, &file))
			if err == nil {
				if file.AlbumData != nil {
					return name, *file.AlbumData, nil
				}
				if file.PhotoTakenTime == nil && (name == albumMetadataFilename || file.Title != "" && file.isAlbum()) {
					return name, file.albumArchiveMetadata, nil
				}
				continue
			}
		}
		if name == albumMetadataFilename {
			firstErr = fmt.Errorf("reading album metadata file %s: %w", name, err)
		}
	}
	if firstErr != nil {
		return "", albumArchiveMetadata{}, firstErr
	}
	return "", albumArchiveMetadata{}, fs.ErrNotExist
}

// isAlbum returns whether this has anything that only the metadata of albums has.
func (a albumArchiveMetadata) isAlbum() bool {
	return a.Access != "" || a.Date.Timestamp != "" || len(a.SharedAlbumComments) > 0
}

// ignoreWrongTypes returns nil if the error only means that some fields have a type of
// value that's not expected. The JSON decoder leaves those empty, and the others are fine.
func ignoreWrongTypes(err error) error {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) && typeErr.Field != "" {
		return nil
	}
	return err
}

// flexString is a string that may also be encoded as a number.
type flexString string

// UnmarshalJSON decodes a string or number.
func (s *flexString) UnmarshalJSON(b []byte) error {
	var str string
	if err := json.Unmarshal(b, &str); err == nil {
		*s = flexString(str)
		return nil
	}
	var num json.Number
	if err := json.Unmarshal(b, &num); err != nil {
		return err
	}
	*s = flexString(num)
	return nil
}

// insertBeforeExt adds a suffix to the name of a file, before the extension.
func insertBeforeExt(fpath, suffix string) string {
	ext := path.Ext(fpath)
	return strings.TrimSuffix(fpath, ext) + suffix + ext
}

// sidecarNumber returns the number that was added to the name of the metadata file
// because multiple photos have the same name, or 0 if there is none.
func sidecarNumber(jsonFilename, title string) int {
	stem := strings.TrimSuffix(jsonFilename, ".json")
	match := numberSuffix.FindStringSubmatch(stem)
	if match == nil || stem == title {
		return 0
	}
	number, err := strconv.Atoi(match[1])
	if err != nil {
		return 0
	}
	return number
}

// findMedia returns the one name that's the same as the given name, except that characters
// which can't be in filenames are replaced with an underscore. Google doesn't document which
// ones that are. It returns an empty string if there isn't exactly one.
func findMedia(names []string, name string) string {
	wanted := []rune(normalizeName(name))
	var found string
	for _, candidate := range names {
		if candidate == name {
			return candidate
		}
		runes := []rune(normalizeName(candidate))
		if len(runes) != len(wanted) {
			continue
		}
		matches := true
		for i := range runes {
			if runes[i] != wanted[i] && runes[i] != '_' {
				matches = false
				break
			}
		}
		if matches {
			if found != "" {
				return ""
			}
			found = candidate
		}
	}
	return found
}

// describeUnread returns what kind of data a file has.
func describeUnread(fpath string) string {
	if path.Ext(fpath) == ".json" {
		return "comments, print orders, and other details"
	}
	return "other files"
}
