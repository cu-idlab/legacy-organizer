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
	"slices"
	"testing"

	"github.com/timelinize/timelinize/datasources/personalfolder"
	"github.com/timelinize/timelinize/timeline"
)

func TestComparePersonalFolder(t *testing.T) {
	const thisJob, earlierJob = 2, 1

	scanned := personalfolder.Contents{Files: []personalfolder.File{
		{Path: "new.jpg", Kind: personalfolder.KindPhoto, Moving: &personalfolder.File{Path: "new.mov"}},
		{Path: "same.jpg", Kind: personalfolder.KindPhoto},
		{Path: "edited.docx", Kind: personalfolder.KindDocument},
		{Path: "deleted.jpg", Kind: personalfolder.KindPhoto},
		{Path: "damaged.jpg", Kind: personalfolder.KindPhoto},
	}}
	stored := []timeline.PersonalFolderFile{
		{Path: "new.jpg", JobID: thisJob, Dated: true},
		{Path: "new.mov", JobID: thisJob, Dated: true},
		{Path: "same.jpg", JobID: earlierJob},
		{Path: "edited.docx", JobID: earlierJob},
		{Path: "edited.docx", JobID: thisJob},
		{Path: "deleted.jpg", JobID: earlierJob, Deleted: true},
		{Path: "since moved away.jpg", JobID: earlierJob, Dated: true},
	}

	result := comparePersonalFolder(scanned, true, stored, thisJob)
	if result.Added != 3 || result.Already != 1 || result.Undated != 2 || result.Deleted != 1 || result.Unplugged {
		t.Errorf("unexpected result: %+v", result)
	}
	if result.Failed.Count != 1 || !slices.Equal(result.Failed.Paths, []string{"damaged.jpg"}) {
		t.Errorf("unexpected failures: %+v", result.Failed)
	}

	result = comparePersonalFolder(personalfolder.Contents{}, false, stored, thisJob)
	if result.Added != 3 || result.Undated != 1 || result.Failed.Count != 0 || !result.Unplugged {
		t.Errorf("unexpected result for a folder that can't be opened: %+v", result)
	}
}
