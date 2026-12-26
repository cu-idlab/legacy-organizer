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

package tlzapp

import (
	"io/fs"
	"testing"
	"testing/fstest"
)

func TestTakeoutNotice(t *testing.T) {
	fsys := fstest.MapFS{
		"Takeout/Google Photos/Lake/1.jpg": {},
		"Takeout/Keep/note.json":           {},
		"Takeout/Drive/letter.doc":         {},
		"Takeout/archive_browser.html":     {},
	}
	var folders takeoutFolders
	err := fs.WalkDir(fsys, ".", func(fpath string, d fs.DirEntry, _ error) error {
		folders.visit("takeout-1.zip/"+fpath, d, fpath == "Takeout/Google Photos")
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	const expect = "These parts of the Google export can't be imported yet, so keep the original export: Drive, Keep"
	if actual := folders.notice(); actual != expect {
		t.Errorf("expected %q, got %q", expect, actual)
	}
	if actual := (takeoutFolders{"Google Photos": true}).notice(); actual != "" {
		t.Errorf("expected no notice, got %q", actual)
	}
}
