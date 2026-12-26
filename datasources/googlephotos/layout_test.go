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
	"testing"
	"testing/fstest"

	"github.com/timelinize/timelinize/timeline"
)

func TestIsPhotosFolder(t *testing.T) {
	photos := fstest.MapFS{"Album/IMG_1.jpg": {}, "Album/IMG_1.jpg.supplemental-metadata.json": {}}
	other := fstest.MapFS{"Data/activity.json": {}}

	for _, test := range []struct {
		root   string
		fsys   fstest.MapFS
		expect bool
	}{
		{root: "/a/takeout-1.zip/Takeout/Google Photos", fsys: other, expect: true},
		{root: "/a/takeout-1.zip/Takeout/Google\u00a0Fotos", fsys: other, expect: true}, // non-breaking space
		{root: "/a/takeout-1.zip/Takeout/Google Something", fsys: photos, expect: true}, // language we don't know
		{root: "/a/takeout-1.zip/Takeout/Google Fit", fsys: other},
		{root: "/a/takeout-1.zip/Takeout/Drive", fsys: photos},
		{root: "/a/Google Photos", fsys: photos},
	} {
		if actual := isPhotosFolder(timeline.DirEntry{FS: test.fsys, FSRoot: test.root, Filename: "."}); actual != test.expect {
			t.Errorf("%q: expected %v, got %v", test.root, test.expect, actual)
		}
	}
}
