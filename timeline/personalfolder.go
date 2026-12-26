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

package timeline

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// PersonalFolderDataSource is the name of the data source for folders that people
// put together themselves. In its items, the intermediate location is a path
// that starts with the name the folder has in the archive.
const PersonalFolderDataSource = "personal_folder"

// PersonalFolder is a folder that someone added to the timeline.
type PersonalFolder struct {
	Name  string    `json:"name"`
	Files int       `json:"files"`
	Added time.Time `json:"added"` // when something was last added to it
}

// PersonalFolderFile is a file in such a folder. There can be
// several with the same path, if the file was changed and added again.
type PersonalFolderFile struct {
	Path    string // relative to the folder, with forward slashes
	JobID   uint64 // the import that added it
	Dated   bool
	Deleted bool
}

const personalFolderFiles = `
	FROM extended_items AS items
	WHERE data_source_name = ? AND classification_name != ? AND (data_file IS NOT NULL OR deleted IS NOT NULL)`

// PersonalFolders returns all folders that have been added.
func (tl *Timeline) PersonalFolders(ctx context.Context) ([]PersonalFolder, error) {
	rows, err := tl.db.ReadPool.QueryContext(ctx, `
		SELECT substr(intermediate_location, 1, instr(intermediate_location, '/') - 1) AS name, count(DISTINCT intermediate_location), max(stored)`+
		personalFolderFiles+` AND deleted IS NULL
		GROUP BY name
		ORDER BY name COLLATE NOCASE`,
		PersonalFolderDataSource, ClassCollection.Name)
	if err != nil {
		return nil, fmt.Errorf("querying folders: %w", err)
	}
	defer rows.Close()

	folders := []PersonalFolder{}
	for rows.Next() {
		var folder PersonalFolder
		var added int64
		if err := rows.Scan(&folder.Name, &folder.Files, &added); err != nil {
			return nil, fmt.Errorf("scanning folder: %w", err)
		}
		folder.Added = time.Unix(added, 0)
		folders = append(folders, folder)
	}
	return folders, rows.Err()
}

// PersonalFolderFiles returns the files in the folder with
// the given name, including those that have been deleted.
func (tl *Timeline) PersonalFolderFiles(ctx context.Context, name string) ([]PersonalFolderFile, error) {
	prefix := name + "/"
	rows, err := tl.db.ReadPool.QueryContext(ctx, `
		SELECT intermediate_location, coalesce(job_id, 0), timestamp IS NOT NULL, deleted IS NOT NULL`+
		personalFolderFiles+` AND substr(intermediate_location, 1, length(?)) = ?`,
		PersonalFolderDataSource, ClassCollection.Name, prefix, prefix)
	if err != nil {
		return nil, fmt.Errorf("querying files: %w", err)
	}
	defer rows.Close()

	var files []PersonalFolderFile
	for rows.Next() {
		var f PersonalFolderFile
		if err := rows.Scan(&f.Path, &f.JobID, &f.Dated, &f.Deleted); err != nil {
			return nil, fmt.Errorf("scanning file: %w", err)
		}
		f.Path = strings.TrimPrefix(f.Path, prefix)
		files = append(files, f)
	}
	return files, rows.Err()
}
