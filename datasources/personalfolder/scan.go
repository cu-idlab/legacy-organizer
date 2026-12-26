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

package personalfolder

import (
	"context"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/timelinize/timelinize/datasources/media"
	"github.com/timelinize/timelinize/timeline"
)

// Kind is what a file is to the person whose folder it is.
type Kind string

// Kinds of files.
const (
	KindPhoto    Kind = "photo"
	KindVideo    Kind = "video"
	KindAudio    Kind = "audio"
	KindDocument Kind = "document" // everything else
)

// Reason is why something in a folder is not added to the archive.
type Reason string

// Reasons to leave something out.
const (
	ReasonEmpty      Reason = "empty"      // there is nothing in the file
	ReasonShortcut   Reason = "shortcut"   // it only points to a file or folder somewhere else
	ReasonProgram    Reason = "program"    // software, not something someone made
	ReasonExport     Reason = "export"     // download from a platform, which other data sources understand
	ReasonLibrary    Reason = "library"    // the inner workings of an app like Apple Photos
	ReasonArchive    Reason = "archive"    // a timeline, or a package made of one
	ReasonUnreadable Reason = "unreadable" // the computer wouldn't open it
)

// Skipped is a file or folder that is not added.
type Skipped struct {
	Path   string `json:"path"` // relative to the chosen folder, with forward slashes
	Reason Reason `json:"reason"`
}

// File is a file that will be added.
type File struct {
	Path     string // relative to the chosen folder, with forward slashes
	Size     int64
	Modified time.Time
	Kind     Kind
	Moving   *File // the moving part of a photo from a phone, which is a separate file
}

// Contents is what is in a folder.
type Contents struct {
	Files   []File
	Skipped []Skipped

	// If the folder itself is a download from a platform, the name of that platform.
	Platform string
}

// Files that computers leave behind. People don't know they
// are there, so there is no need to tell them about those.
var systemFiles = map[string]struct{}{
	"thumbs.db": {}, "ehthumbs.db": {}, "ehthumbs_vista.db": {}, "desktop.ini": {}, "icon\r": {}, "autorun.inf": {},
}

var systemFolders = map[string]struct{}{
	"__macosx": {}, "$recycle.bin": {}, "system volume information": {}, "found.000": {}, "lost+found": {},
}

var programExts = map[string]struct{}{
	".exe": {}, ".msi": {}, ".dll": {}, ".sys": {}, ".dmg": {}, ".pkg": {}, ".deb": {}, ".rpm": {}, ".apk": {}, ".appimage": {},
}

// Folders that a Mac shows as if they were a single file.
var libraryExts = map[string]struct{}{
	".photoslibrary": {}, ".photolibrary": {}, ".aplibrary": {}, ".musiclibrary": {}, ".tvlibrary": {}, ".imovielibrary": {}, ".fcpbundle": {}, ".lrdata": {},
}

// Picture formats that the media data source doesn't list.
var morePhotoExts = map[string]struct{}{
	".tif": {}, ".jfif": {}, ".jp2": {}, ".avif": {},
}

// Names of the files that platforms offer to download.
var platformZips = []struct {
	platform string
	name     *regexp.Regexp
}{
	{"Google", regexp.MustCompile(`(?i)^takeout-\d{8}t\d{6}z.*\.(zip|tgz)$`)},
	{"Facebook", regexp.MustCompile(`(?i)^facebook-.+\d.*\.zip$`)},
	{"Instagram", regexp.MustCompile(`(?i)^instagram-.+\d.*\.zip$`)},
	{"Apple", regexp.MustCompile(`(?i)^icloud .+\.zip$`)},
}

// Files and folders that are at the top of such a download after it has been unzipped.
var platformEntries = map[string]string{
	"archive_browser.html":          "Google",
	"your_facebook_activity":        "Facebook",
	"your_instagram_activity":       "Instagram",
	"your_activity_across_facebook": "Facebook",
}

// Scan lists what is in a folder. It doesn't open any files, because
// that could make the computer download them, if they are kept online.
func Scan(ctx context.Context, fsys fs.FS) (Contents, error) {
	var c Contents
	skip := func(fpath string, reason Reason) { c.Skipped = append(c.Skipped, Skipped{fpath, reason}) }

	err := fs.WalkDir(fsys, ".", func(fpath string, d fs.DirEntry, err error) error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if err != nil {
			if fpath == "." {
				return err
			}
			skip(fpath, ReasonUnreadable)
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			reason, platform := folderReason(fsys, fpath, d.Name())
			switch {
			case fpath == "." && platform != "":
				c.Platform = platform
				return fs.SkipAll
			case reason != "":
				skip(fpath, reason)
				return fs.SkipDir
			case isSystemFolder(fpath, d.Name()):
				return fs.SkipDir
			}
			return nil
		}
		if isSystemFile(d.Name()) {
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 {
			skip(fpath, ReasonShortcut)
			return nil
		}
		info, err := d.Info()
		if err != nil {
			skip(fpath, ReasonUnreadable)
			return nil
		}
		if !info.Mode().IsRegular() {
			return nil
		}
		if reason := fileReason(d.Name(), info.Size()); reason != "" {
			skip(fpath, reason)
			return nil
		}
		c.Files = append(c.Files, File{Path: fpath, Size: info.Size(), Modified: info.ModTime(), Kind: kindOf(d.Name())})
		return nil
	})
	if err != nil {
		return Contents{}, err
	}
	c.pairMovingPhotos()
	return c, nil
}

func isSystemFolder(fpath, name string) bool {
	_, ok := systemFolders[strings.ToLower(name)]
	return ok || (fpath != "." && strings.HasPrefix(name, "."))
}

func isSystemFile(name string) bool {
	lower := strings.ToLower(name)
	_, ok := systemFiles[lower]
	return ok || strings.HasPrefix(name, ".") ||
		strings.HasPrefix(name, "~$") || // Microsoft Office makes these while a document is open
		strings.HasSuffix(lower, ".aae") || strings.HasSuffix(lower, ".tmp")
}

// folderReason returns why a folder should be left out, or an empty string. If
// it's a download from a platform, it also returns the name of the platform.
func folderReason(fsys fs.FS, fpath, name string) (Reason, string) {
	if fpath != "." {
		ext := strings.ToLower(path.Ext(name))
		if ext == ".app" {
			return ReasonProgram, ""
		}
		if _, ok := libraryExts[ext]; ok {
			return ReasonLibrary, ""
		}
	}
	for entry, platform := range platformEntries {
		if timeline.FileExistsFS(fsys, path.Join(fpath, entry)) {
			return ReasonExport, platform
		}
	}
	for _, entry := range []string{timeline.DBFilename, timeline.HandoffStartPage} {
		if timeline.FileExistsFS(fsys, path.Join(fpath, entry)) {
			return ReasonArchive, ""
		}
	}
	return "", ""
}

func fileReason(name string, size int64) Reason {
	ext := strings.ToLower(path.Ext(name))
	if ext == ".lnk" {
		return ReasonShortcut
	}
	if _, ok := programExts[ext]; ok {
		return ReasonProgram
	}
	for _, zip := range platformZips {
		if zip.name.MatchString(name) {
			return ReasonExport
		}
	}
	if size == 0 {
		return ReasonEmpty
	}
	return ""
}

func kindOf(name string) Kind {
	ext := strings.ToLower(path.Ext(name))
	if _, ok := morePhotoExts[ext]; ok {
		return KindPhoto
	}
	if _, ok := media.ItemClassByExtension(name); !ok {
		return KindDocument
	}
	switch {
	case media.IsVideoExt(ext):
		return KindVideo
	case media.IsAudioExt(ext):
		return KindAudio
	}
	return KindPhoto
}

// pairMovingPhotos finds the short videos that phones save along with a photo, under the same name.
// Those become a part of the photo. Longer ones are left alone, because someone may well have
// given a home video and a picture of the same occasion the same name.
func (c *Contents) pairMovingPhotos() {
	const maxMovingSize = 20 * 1024 * 1024

	stem := func(fpath string) string {
		return strings.ToLower(strings.TrimSuffix(fpath, path.Ext(fpath)))
	}
	photos := make(map[string]int)
	for i, f := range c.Files {
		switch strings.ToLower(path.Ext(f.Path)) {
		case ".heic", ".heif", ".jpg", ".jpeg":
			photos[stem(f.Path)] = i
		}
	}
	paired := make(map[string]struct{})
	for _, f := range c.Files {
		ext := strings.ToLower(path.Ext(f.Path))
		if (ext != ".mov" && ext != ".mp4") || f.Size > maxMovingSize {
			continue
		}
		if i, ok := photos[stem(f.Path)]; ok && c.Files[i].Moving == nil {
			c.Files[i].Moving = &f
			paired[f.Path] = struct{}{}
		}
	}
	c.Files = slices.DeleteFunc(c.Files, func(f File) bool {
		_, ok := paired[f.Path]
		return ok
	})
}
