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
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mholt/archives"
)

// ImportReport collects what an import could not bring in, so that the person who
// started it can be told. Exports change their layout over the years, and an old (or
// very new) one may hold files that a data source doesn't know. Skipping those is
// fine; skipping them silently is not, because the person may delete the export
// thinking that everything in it is safe.
//
// The methods may be called by multiple goroutines, and on a nil report, in which
// case they do nothing.
type ImportReport struct {
	mu       sync.Mutex
	problems []importProblem
	unread   []importUnread

	// what is being imported; see SetSource
	source string

	// see Expect and Found
	expected map[string]string // key => source
	found    map[string]struct{}

	// files that the current data source has read; see MarkRead and AddUnread
	read map[string]struct{}
}

type importProblem struct {
	Source string `json:"source,omitempty"`
	What   string `json:"what"`
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

type importUnread struct {
	Source string         `json:"source"`
	Kinds  map[string]int `json:"kinds"` // kind of data => number of files
}

// SetSource sets which file or folder is being imported. What gets recorded from now on
// is about that. The importer does this, so data sources don't need to.
func (r *ImportReport) SetSource(dirEntry DirEntry) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	// if it's a folder in an archive, the name of the archive says more
	parts := strings.Split(filepath.ToSlash(dirEntry.FullPath()), "/")
	r.source = parts[len(parts)-1]
	for _, part := range slices.Backward(parts) {
		if archives.PathIsArchive(part) {
			r.source = part
			break
		}
	}
	r.read = nil
}

// Expect records that the export mentions a file, like the photo in a post. Large exports
// are split into parts, so the file may be in another part than what mentions it. If Found
// isn't called with the same key by the end of the import, the report says it's missing.
func (r *ImportReport) Expect(key string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.found[key]; ok {
		return
	}
	if r.expected == nil {
		r.expected = make(map[string]string)
	}
	if _, ok := r.expected[key]; !ok {
		r.expected[key] = r.source
	}
}

// Found records that a file is there; see Expect.
func (r *ImportReport) Found(key string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.found == nil {
		r.found = make(map[string]struct{})
	}
	r.found[key] = struct{}{}
	delete(r.expected, key)
}

// Problem records that something the data source does support couldn't be read,
// for example because a file is damaged or laid out in a way that isn't known yet.
// "What" is usually a filename, and reason a few plain words that are shown as they
// are. Recording the same problem again only counts it.
func (r *ImportReport) Problem(what, reason string) {
	r.Problems(what, reason, 1)
}

// Problems is like Problem, for something that happened count times.
func (r *ImportReport) Problems(what, reason string, count int) {
	if r == nil || count < 1 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, p := range r.problems {
		if p.Source == r.source && p.What == what && p.Reason == reason {
			r.problems[i].Count += count
			return
		}
	}
	r.problems = append(r.problems, importProblem{Source: r.source, What: what, Reason: reason, Count: count})
}

// NotSupported records that the export contains this many files of a kind of data
// that isn't supported.
func (r *ImportReport) NotSupported(kind string, files int) {
	if r == nil || files < 1 {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, u := range r.unread {
		if u.Source == r.source {
			u.Kinds[kind] += files
			return
		}
	}
	r.unread = append(r.unread, importUnread{Source: r.source, Kinds: map[string]int{kind: files}})
}

// MarkRead records that the file with this path in the export has been read, so
// that AddUnread doesn't list it.
func (r *ImportReport) MarkRead(fpath string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.read == nil {
		r.read = make(map[string]struct{})
	}
	r.read[path.Clean(fpath)] = struct{}{}
}

// AddUnread walks the whole export and records the files that MarkRead has not been
// called for. The describe function returns what kind of data a file has, in plain
// words, or an empty string if nobody would miss it. This starts a new list of read
// files, so it should be called once, when the data source is done with the export.
func (r *ImportReport) AddUnread(dirEntry DirEntry, describe func(fpath string) string) error {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	read := r.read
	r.read = nil
	r.mu.Unlock()

	return fs.WalkDir(dirEntry.FS, dirEntry.Filename, func(fpath string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if fpath != dirEntry.Filename && strings.HasPrefix(d.Name(), ".") || d.Name() == "__MACOSX" {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if _, ok := read[fpath]; ok || d.IsDir() {
			return nil
		}
		if kind := describe(fpath); kind != "" {
			r.NotSupported(kind, 1)
		}
		return nil
	})
}

// String returns the report in plain language, or an empty string if everything was
// brought in.
func (r *ImportReport) String() string {
	if r == nil {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	const maxProblems = 20

	var sb strings.Builder
	problems := slices.Clone(r.problems)
	missing := make(map[string]int)
	for _, source := range r.expected {
		missing[source]++
	}
	for _, source := range slices.Sorted(maps.Keys(missing)) {
		problems = append(problems, importProblem{
			What:   source,
			Reason: "a photo or video that it mentions isn't there; if the export has more parts, import those too",
			Count:  missing[source],
		})
	}
	if len(problems) > 0 {
		sb.WriteString("Some of this could not be read, so keep the original export:")
		for i, p := range problems {
			if i == maxProblems {
				fmt.Fprintf(&sb, "\n• and %d more, which are in the log", len(problems)-maxProblems)
				break
			}
			sb.WriteString("\n• " + p.What)
			if p.Source != "" && p.Source != p.What {
				sb.WriteString(" in " + p.Source)
			}
			sb.WriteString(": " + p.Reason)
			if p.Count > 1 {
				fmt.Fprintf(&sb, " (%d times)", p.Count)
			}
		}
	}
	for _, u := range r.unread {
		if sb.Len() > 0 {
			sb.WriteString("\n\n")
		}
		fmt.Fprintf(&sb, "Not brought in from %s, because this app doesn't read it yet: ", u.Source)
		for i, kind := range slices.Sorted(maps.Keys(u.Kinds)) {
			if i > 0 {
				sb.WriteString(", ")
			}
			files := "files"
			if u.Kinds[kind] == 1 {
				files = "file"
			}
			fmt.Fprintf(&sb, "%s (%d %s)", kind, u.Kinds[kind], files)
		}
		sb.WriteString(".")
	}
	return sb.String()
}

type importReportJSON struct {
	Problems []importProblem   `json:"problems,omitempty"`
	Unread   []importUnread    `json:"unread,omitempty"`
	Missing  map[string]string `json:"missing,omitempty"`
}

// MarshalJSON encodes the report so that an interrupted import can continue it.
func (r *ImportReport) MarshalJSON() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return json.Marshal(importReportJSON{Problems: r.problems, Unread: r.unread, Missing: r.expected})
}

// UnmarshalJSON decodes a report encoded by MarshalJSON.
func (r *ImportReport) UnmarshalJSON(b []byte) error {
	var decoded importReportJSON
	if err := json.Unmarshal(b, &decoded); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.problems, r.unread, r.expected = decoded.Problems, decoded.Unread, decoded.Missing
	return nil
}

// ErrUnknownLayout means that JSON was read, but isn't laid out in any way that is known.
var ErrUnknownLayout = errors.New("unknown layout")

// DecodeRecords decodes a list of records from the JSON of an export, in any of the
// ways that exports have been seen to store one:
//
//   - a list: [{...}, {...}]
//   - a list in an object, under a name that tends to change: {"videos_v2": [{...}]}
//   - only the record itself, if there is just one: {...}
//
// The record keys are names of fields that tell the last two apart: if an object has any
// of them, it's a record. If none of these fit, the error is ErrUnknownLayout.
//
// A record with an unexpected type of value in some field is returned without that field.
// The number of records which that happened to, or which weren't readable at all, is
// returned as well.
func DecodeRecords[T any](data []byte, recordKeys ...string) (records []T, damaged int, err error) {
	raws, err := rawRecords(data, recordKeys)
	if err != nil {
		return nil, 0, err
	}
	for _, raw := range raws {
		var record T
		if err := json.Unmarshal(raw, &record); err != nil {
			damaged++
			// the decoder skips values of the wrong type and finishes the rest
			var typeErr *json.UnmarshalTypeError
			if !errors.As(err, &typeErr) || typeErr.Field == "" {
				continue
			}
		}
		records = append(records, record)
	}
	return records, damaged, nil
}

func rawRecords(data []byte, recordKeys []string) ([]json.RawMessage, error) {
	var list []json.RawMessage
	if err := json.Unmarshal(data, &list); err == nil {
		return list, nil
	}

	var object map[string]json.RawMessage
	if err := json.Unmarshal(data, &object); err != nil {
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) {
			return nil, ErrUnknownLayout
		}
		return nil, err
	}
	for _, key := range recordKeys {
		if _, ok := object[key]; ok {
			return []json.RawMessage{data}, nil
		}
	}

	found := len(object) == 0
	for _, key := range slices.Sorted(maps.Keys(object)) {
		var inner []json.RawMessage
		if err := json.Unmarshal(object[key], &inner); err == nil {
			found = true
			list = append(list, inner...)
			continue
		}
		var single map[string]json.RawMessage
		if err := json.Unmarshal(object[key], &single); err != nil {
			continue
		}
		for _, recordKey := range recordKeys {
			if _, ok := single[recordKey]; ok {
				found = true
				list = append(list, object[key])
				break
			}
		}
	}
	if !found {
		return nil, ErrUnknownLayout
	}
	return list, nil
}

// ParseTimeInAnyLayout returns the time in the first of the layouts that fits.
func ParseTimeInAnyLayout(value string, layouts ...string) (time.Time, error) {
	value = strings.TrimSpace(value)
	for _, layout := range layouts {
		if ts, err := time.Parse(layout, value); err == nil {
			return ts, nil
		}
	}
	return time.Time{}, fmt.Errorf("time has unknown layout: %q", value)
}
