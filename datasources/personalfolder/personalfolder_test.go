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
	"testing"
	"testing/fstest"
	"time"

	"github.com/timelinize/timelinize/timeline"
	"go.uber.org/zap"
)

func TestSetDate(t *testing.T) {
	embedded := time.Date(2022, 8, 9, 14, 0, 0, 0, time.Local)
	taken := timeline.Metadata{"Date Time Original": "2022:08:09 14:00:00"}

	for name, test := range map[string]struct {
		file     File
		embedded time.Time
		meta     timeline.Metadata
		expected string // empty for no date
	}{
		"camera photo":             {File{Path: "Phone/a.jpg", Kind: KindPhoto}, embedded, taken, "2022-08-09"},
		"camera photo in its year": {File{Path: "Summer 2022/a.jpg", Kind: KindPhoto}, embedded, taken, "2022-08-09"},
		"photo of a print":         {File{Path: "Navy 1944/a.jpg", Kind: KindPhoto}, embedded, taken, "1944-01-01"},
		"scan in a dated folder": {File{Path: "Navy 1944/a.jpg", Kind: KindPhoto}, embedded,
			timeline.Metadata{"Date Time Original": "x", "Model": "Perfection V600"}, "1944-01-01"},
		"scan without a date": {File{Path: "Scans/a.jpg", Kind: KindPhoto}, embedded,
			timeline.Metadata{"Date Time Original": "x", "Model": "Perfection V600"}, ""},
		"only edited":          {File{Path: "Misc/a.jpg", Kind: KindPhoto}, embedded, timeline.Metadata{}, ""},
		"digitized tape":       {File{Path: "Wedding 1988.mp4", Kind: KindVideo}, embedded, timeline.Metadata{}, "1988-01-01"},
		"document":             {File{Path: "Papers/deed.pdf", Kind: KindDocument}, time.Time{}, timeline.Metadata{}, ""},
		"document with a year": {File{Path: "Papers/deed 1957.pdf", Kind: KindDocument}, time.Time{}, timeline.Metadata{}, "1957-01-01"},
	} {
		t.Run(name, func(t *testing.T) {
			imp := importer{fsys: fstest.MapFS{}, name: "Family", log: zap.NewNop(), now: time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)}
			item := &timeline.Item{Timestamp: test.embedded, Metadata: test.meta}
			test.file.Modified = time.Date(2023, 11, 14, 0, 0, 0, 0, time.UTC)
			imp.setDate(test.file, item)

			var got string
			if !item.Timestamp.IsZero() {
				got = item.Timestamp.Format(time.DateOnly)
			}
			if got != test.expected {
				t.Errorf("expected date %q, got %q", test.expected, got)
			}
			if _, ok := item.Metadata["File last changed"]; ok != (test.expected == "") {
				t.Errorf("last change noted: %t", ok)
			}
		})
	}
}

func TestCleanName(t *testing.T) {
	for input, expected := range map[string]string{
		"  Mom's  photos ": "Mom's photos",
		"a/b\\c":           "a-b-c",
		"..":               "",
		"Ohio, 1962.":      "Ohio, 1962",
	} {
		if got := CleanName(input); got != expected {
			t.Errorf("%q: expected %q, got %q", input, expected, got)
		}
	}
}
