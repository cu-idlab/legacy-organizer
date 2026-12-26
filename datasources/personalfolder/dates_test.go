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
	"time"
)

func TestDateFromPath(t *testing.T) {
	now := time.Date(2026, 12, 26, 0, 0, 0, 0, time.UTC)

	for _, test := range []struct {
		path  string
		start string // empty if no date should be found
		end   string
	}{
		// files
		{"Beach 1962-07-04.jpg", "1962-07-04", "1962-07-05"},
		{"19620704_beach.jpg", "1962-07-04", "1962-07-05"},
		{"July 4th, 1962.jpg", "1962-07-04", "1962-07-05"},
		{"4 July 1962.jpg", "1962-07-04", "1962-07-05"},
		{"12-25-1971 tree.jpg", "1971-12-25", "1971-12-26"},
		{"25.12.1971.jpg", "1971-12-25", "1971-12-26"},
		{"Aug 1985 picnic.jpg", "1985-08-01", "1985-09-01"},
		{"Christmas 1962.jpg", "1962-01-01", "1963-01-01"},
		{"letter_1944.pdf", "1944-01-01", "1945-01-01"},

		// folders
		{"Christmas 1962/scan001.jpg", "1962-01-01", "1963-01-01"},
		{"1962/07/04/scan001.jpg", "1962-07-04", "1962-07-05"},
		{"1962/July/scan001.jpg", "1962-07-01", "1962-08-01"},
		{"1962-07/scan001.jpg", "1962-07-01", "1962-08-01"},
		{"1960s/scan001.jpg", "1960-01-01", "1970-01-01"},
		{"1958-1964/scan001.jpg", "1958-01-01", "1965-01-01"},
		{"Navy 1943-45/scan001.jpg", "1943-01-01", "1946-01-01"},

		// the closest one is best, unless the other is more precise and agrees
		{"1960s/Christmas 1962/scan001.jpg", "1962-01-01", "1963-01-01"},
		{"Reunion 1985/Grandpa 1931.jpg", "1931-01-01", "1932-01-01"},
		{"1962-07-04/Beach 1962.jpg", "1962-07-04", "1962-07-05"},

		// months and days in either order
		{"3-4-1962.jpg", "1962-01-01", "1963-01-01"},

		// numbers that aren't dates
		{"IMG_1987.jpg", "", ""},
		{"DSC_2004.jpg", "", ""},
		{"Class of 1975.jpg", "", ""},
		{"1950 North Elm Street.jpg", "", ""},
		{"Mom 5551962123.jpg", "", ""},
		{"scan0042.jpg", "", ""},
		{"Recipes/Pie.docx", "", ""},
		{"Plans 2087.docx", "", ""},
		{"Christmas 1962/1987.jpg", "1962-01-01", "1963-01-01"},
		{"February 30, 1962.jpg", "1962-01-01", "1963-01-01"},
	} {
		d := dateFromPath(test.path, now)
		if test.start == "" {
			if !d.isZero() {
				t.Errorf("%s: expected no date, got %s to %s", test.path, d.start, d.end)
			}
			continue
		}
		if d.isZero() {
			t.Errorf("%s: expected %s, got no date", test.path, test.start)
			continue
		}
		if start, end := d.start.Format(time.DateOnly), d.end.Format(time.DateOnly); start != test.start || end != test.end {
			t.Errorf("%s: expected %s to %s, got %s to %s", test.path, test.start, test.end, start, end)
		}
	}
}

func TestDateFromPathWithTime(t *testing.T) {
	d := dateFromPath("Screenshot 2019-03-02 at 14.05.09.png", time.Now())
	if got := d.start.Format(time.DateTime); got != "2019-03-02 14:05:09" || !d.start.Equal(d.end) {
		t.Errorf("got %s to %s", d.start, d.end)
	}
}
