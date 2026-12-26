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
	"testing"
	"testing/fstest"

	"github.com/timelinize/timelinize/timeline"
)

func TestScan(t *testing.T) {
	file := &fstest.MapFile{Data: []byte("x")}
	contents, err := Scan(context.Background(), fstest.MapFS{
		"scan001.TIF":                             file,
		"home movie.avi":                          file,
		"tape.mp3":                                file,
		"Letters/letter.docx":                     file,
		"Letters/notes.unknown":                   file,
		"Phone/IMG_1.HEIC":                        file,
		"Phone/IMG_1.MOV":                         file,
		"Letters/~$letter.docx":                   file,
		"Letters/Thumbs.db":                       file,
		".DS_Store":                               file,
		"._scan001.TIF":                           file,
		"blank.txt":                               &fstest.MapFile{},
		"setup.exe":                               file,
		"to desktop.lnk":                          file,
		"alias":                                   &fstest.MapFile{Mode: fs.ModeSymlink, Data: []byte("scan001.TIF")},
		"takeout-20261220T101500Z-001.zip":        file,
		"FB/your_facebook_activity/posts/1.json":  file,
		"Mac.photoslibrary/originals/A/A1.jpeg":   file,
		"Old archive/" + timeline.DBFilename:      file,
		"For Ann/" + timeline.HandoffStartPage:    file,
		"For Ann/Photos/1962.jpg":                 file,
		"Pictures of the photoslibrary/shelf.jpg": file,
	})
	if err != nil {
		t.Fatal(err)
	}
	if contents.Platform != "" {
		t.Errorf("mistaken for a download from %s", contents.Platform)
	}

	expectFiles := map[string]Kind{
		"scan001.TIF":           KindPhoto,
		"home movie.avi":        KindVideo,
		"tape.mp3":              KindAudio,
		"Letters/letter.docx":   KindDocument,
		"Letters/notes.unknown": KindDocument,
		"Phone/IMG_1.HEIC":      KindPhoto,
		"Pictures of the photoslibrary/shelf.jpg": KindPhoto,
	}
	for _, f := range contents.Files {
		if kind, ok := expectFiles[f.Path]; !ok || kind != f.Kind {
			t.Errorf("%s: unexpected file or kind: %s", f.Path, f.Kind)
		}
		delete(expectFiles, f.Path)
		if moving := f.Moving != nil; moving != (f.Path == "Phone/IMG_1.HEIC") {
			t.Errorf("%s: moving part: %t", f.Path, moving)
		}
	}
	for fpath := range expectFiles {
		t.Errorf("%s: missing", fpath)
	}

	expectSkipped := map[string]Reason{
		"blank.txt":                        ReasonEmpty,
		"setup.exe":                        ReasonProgram,
		"to desktop.lnk":                   ReasonShortcut,
		"alias":                            ReasonShortcut,
		"takeout-20261220T101500Z-001.zip": ReasonExport,
		"FB":                               ReasonExport,
		"Mac.photoslibrary":                ReasonLibrary,
		"Old archive":                      ReasonArchive,
		"For Ann":                          ReasonArchive,
	}
	for _, s := range contents.Skipped {
		if expectSkipped[s.Path] != s.Reason {
			t.Errorf("%s: unexpectedly skipped: %s", s.Path, s.Reason)
		}
		delete(expectSkipped, s.Path)
	}
	for fpath := range expectSkipped {
		t.Errorf("%s: should have been listed as skipped", fpath)
	}
}

func TestScanPlatformDownload(t *testing.T) {
	contents, err := Scan(context.Background(), fstest.MapFS{
		"archive_browser.html":  &fstest.MapFile{Data: []byte("x")},
		"Google Photos/pic.jpg": &fstest.MapFile{Data: []byte("x")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if contents.Platform != "Google" || len(contents.Files) > 0 {
		t.Errorf("got platform %q and %d files", contents.Platform, len(contents.Files))
	}
}
