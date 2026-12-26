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

package facebook

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/maruel/natural"
	"github.com/timelinize/timelinize/timeline"
)

// Facebook and Instagram move things around in their exports every year or two, and an
// export can be much older than the app that reads it. What changes is mostly the folder
// that everything is in, the exact name of a file, and the name of the list inside it.
// So we go by the parts that have stayed the same instead of by a list of known versions,
// which would also miss the next one. These are the layouts seen so far:
//
//	2018         posts/your_posts.json, photos_and_videos/, messages/NAME/message.json
//	2019 - 2021  posts/your_posts_1.json, photos_and_videos/, messages/inbox/NAME/message_1.json
//	2022 - 2023  the same, but photos_and_videos/ is now part of posts/
//	2023 - 2024  all of it in your_activity_across_facebook/
//	2024 -       all of it in your_facebook_activity/, and more kinds of message folders
//
// All of them have existed in both JSON and HTML, with the same names of folders and files.
//
// There is a sample of these in testdata/formats, which the tests import. When supporting
// a new layout, add a sample of it, and keep the old ones working.

// contentFolders are the folders that have posts, photos, and videos.
var contentFolders = []string{"posts", "photos_and_videos"}

const messagesFolder = "messages"

// profileFolders are where the profile information is, either in the
// root of the export or in one of the activity folders.
var profileFolders = []string{
	"personal_information/profile_information",
	"profile_information",
}

// a folder has one of these, or none
var profileFilenames = [2]string{"profile_information.json", "profile_information.html"}

// unsupportedPages are in the root of exports from before 2018, which are only in HTML, and
// not at all like the ones since.
var unsupportedPages = []string{"html/messages.htm", "html/timeline.htm", "html/wall.html"}

var (
	postsFilename        = regexp.MustCompile(`^(your|profile)_posts(_.*)?\.(json|html)$`)
	mediaListFilename    = regexp.MustCompile(`^(your_|other_|your_uncategorized_)(photos|videos)(_\d+)?\.(json|html)$`)
	taggedPlacesFilename = regexp.MustCompile(`^places_you_have_been_tagged_in(_\d+)?\.(json|html)$`)
	threadPageFilename   = regexp.MustCompile(`^message(_\d+)?\.html$`)
	checkInsFilename     = regexp.MustCompile(`^check-ins(_\d+)?\.(json|html)$`)
)

// ActivityFolders returns the folders in the root of an export that directly contain
// at least one of the named subfolders, including the root itself (".").
func ActivityFolders(d timeline.DirEntry, subfolders ...string) []string {
	var folders []string
	candidates := []string{"."}

	entries, err := d.ReadDir(".")
	if err == nil {
		for _, entry := range entries {
			if entry.IsDir() {
				candidates = append(candidates, entry.Name())
			}
		}
	}
	for _, candidate := range candidates {
		if slices.ContainsFunc(subfolders, func(subfolder string) bool {
			return d.FileExists(path.Join(candidate, subfolder))
		}) {
			folders = append(folders, candidate)
		}
	}
	return folders
}

// ReadDirNaturally returns the entries of a folder in the export such that file_2 comes
// before file_10. A folder that doesn't exist has no entries.
func ReadDirNaturally(d timeline.DirEntry, folder string) ([]fs.DirEntry, error) {
	entries, err := d.ReadDir(folder)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(entries, func(a, b fs.DirEntry) int {
		switch {
		case natural.Less(a.Name(), b.Name()):
			return -1
		case natural.Less(b.Name(), a.Name()):
			return 1
		}
		return 0
	})
	return entries, nil
}

// ReadExportFile calls fn with the content of a file in the export. An error from fn, or
// from reading the file, is added to the report, so that one bad file doesn't stop the rest
// from being imported. The returned error is only for reasons to stop.
func ReadExportFile(ctx context.Context, d timeline.DirEntry, fpath string, params timeline.ImportParams, fn func(data []byte) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	fpath = path.Join(d.Filename, fpath)
	params.Report.MarkRead(fpath)

	data, err := fs.ReadFile(d.FS, fpath)
	if err == nil {
		err = fn(data)
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	switch {
	case err == nil:
	case errors.Is(err, timeline.ErrUnknownLayout):
		params.Report.Problem(fpath, "this file is laid out in a way that this app doesn't know")
	default:
		params.Report.Problem(fpath, "this file is damaged or incomplete ("+err.Error()+")")
	}
	return nil
}

// reportRecords adds records in a file that could not be (completely) read to the report.
func reportRecords(params timeline.ImportParams, fpath string, damaged, unknown int) {
	params.Report.Problems(fpath, "an entry could only be partly read", damaged)
	params.Report.Problems(fpath, "an entry is laid out in a way that this app doesn't know", unknown)
}

// decodeObject decodes a JSON object. Fields with an unexpected type of value are left
// empty; it returns whether there were any.
func decodeObject(data []byte, into any) (damaged bool, err error) {
	err = json.Unmarshal(data, into)
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		if typeErr.Field == "" {
			return true, timeline.ErrUnknownLayout
		}
		return true, nil
	}
	return false, err
}

// DecodeEntries decodes the entries in a file of an export, which is a page if the export
// is in HTML format, or else JSON; see timeline.DecodeRecords about the rest.
func DecodeEntries[T any](pages *HTMLReader, fpath string, data []byte, fromHTML func(*HTMLPage) []T, recordKeys ...string) (entries []T, damaged int, err error) {
	if !IsHTML(fpath) {
		return timeline.DecodeRecords[T](data, recordKeys...)
	}
	page, err := pages.Page(fpath, data)
	if err != nil {
		return nil, 0, err
	}
	return fromHTML(page), 0, nil
}

// decodeEntry is like DecodeEntries, for files that are one big entry.
func decodeEntry[T any](pages *HTMLReader, fpath string, data []byte, fromHTML func(*HTMLPage) T) (entry T, damaged bool, err error) {
	if !IsHTML(fpath) {
		damaged, err = decodeObject(data, &entry)
		return entry, damaged, err
	}
	page, err := pages.Page(fpath, data)
	if err != nil {
		return entry, false, err
	}
	return fromHTML(page), false, nil
}

func isDataFile(fpath string) bool {
	return path.Ext(fpath) == ".json" || IsHTML(fpath)
}

// HasJSONTwin returns whether this is a page of which the JSON file is right next to it. That
// happens if someone extracts an export in each format into the same folder. We should then
// read only one of them, and JSON is more precise.
func HasJSONTwin(d timeline.DirEntry, fpath string, params timeline.ImportParams) bool {
	if !IsHTML(fpath) || !d.FileExists(strings.TrimSuffix(fpath, ".html")+".json") {
		return false
	}
	params.Report.MarkRead(path.Join(d.Filename, fpath))
	return true
}

// DescribeUnread returns what kind of data a file in a Facebook or Instagram export has,
// or an empty string if it's nothing that belongs in an archive of someone's life.
func DescribeUnread(fpath string) string {
	if path.Base(fpath) == "no-data.txt" {
		return ""
	}
	folders := strings.Split(path.Dir(fpath), "/")
	if strings.Contains(folders[0], "_activity") {
		folders = folders[1:]
	}
	if IsHTML(fpath) && (len(folders) == 0 || folders[0] == ".") || len(folders) > 0 && folders[0] == "files" {
		return "" // the front page, and what makes the pages look nice
	}
	if len(folders) == 0 || folders[0] == "." {
		return "other files"
	}
	if housekeeping.MatchString(folders[0]) {
		return ""
	}
	if folders[0] == messagesFolder && len(folders) == 1 {
		return "" // settings; the messages themselves are in subfolders
	}
	if folders[0] == "connections" && len(folders) > 1 {
		folders = folders[1:]
	}
	kind := strings.ReplaceAll(folders[0], "_", " ")
	if slices.Contains(contentFolders, folders[0]) {
		return "other details of " + kind
	}
	return kind
}

// housekeeping matches folders with settings, and with what the company has
// recorded for its own purposes.
var housekeeping = regexp.MustCompile(`^(about_you|accounts_cent(er|re)|activity_messages|ads_.*|apps_and_websites.*|` +
	`device_information|information_about_you|journalist_registration|link_history|logged_information|login_and_.*|monetization|navigation_bar|news|other_activity|personal_information|account_information|` +
	`preferences|privacy_checkup|profile_information|recent_search(es)?|search_history|security_and_login_information|voting.*|your_topics|your_information_.*)$`)
