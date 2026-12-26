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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/timelinize/timelinize/datasources/personalfolder"
	"github.com/timelinize/timelinize/timeline"
)

// registerPersonalFolderCommands adds the commands for adding
// folders that people put together themselves.
func (app *App) registerPersonalFolderCommands() {
	maps.Copy(app.commands, map[string]Endpoint{
		"personal-folders": {
			Handler:     app.server.handlePersonalFolders,
			Method:      http.MethodPost,
			Payload:     personalFolderPayload{},
			ContentType: JSON,
			Help:        "Lists the personal folders that have been added to the timeline.",
		},
		"check-personal-folder": {
			Handler:     app.server.handleCheckPersonalFolder,
			Method:      http.MethodPost,
			Payload:     personalFolderPayload{},
			ContentType: JSON,
			Help:        "Describes what would be added from a folder, and what would be left out, without adding anything.",
		},
		"add-personal-folder": {
			Handler:     app.server.handleAddPersonalFolder,
			Method:      http.MethodPost,
			Payload:     personalFolderPayload{},
			ContentType: JSON,
			Help:        "Starts adding everything in a folder to the timeline.",
		},
		"personal-folder-result": {
			Handler:     app.server.handlePersonalFolderResult,
			Method:      http.MethodPost,
			Payload:     personalFolderPayload{},
			ContentType: JSON,
			Help:        "Compares a folder to what is in the timeline after adding it.",
		},
	})
}

type personalFolderPayload struct {
	RepoID string `json:"repo_id"`
	Path   string `json:"path,omitempty"`   // of the folder; used when checking and adding
	Name   string `json:"name,omitempty"`   // what to call it in the archive; only used when adding
	JobID  uint64 `json:"job_id,omitempty"` // only used for the result
}

// personalFolderContents describes a folder on the computer.
type personalFolderContents struct {
	Photos    int   `json:"photos"`
	Videos    int   `json:"videos"`
	Audio     int   `json:"audio"`
	Documents int   `json:"documents"`
	Zipped    int   `json:"zipped"` // documents that are zip files, etc., which are kept as they are
	Files     int   `json:"files"`  // the number that will be added, including the moving parts of photos
	Bytes     int64 `json:"bytes"`

	Skipped map[personalfolder.Reason]skippedFiles `json:"skipped"`
}

type skippedFiles struct {
	Count int      `json:"count"`
	Paths []string `json:"paths"` // the first of them
}

func (s *server) handlePersonalFolders(w http.ResponseWriter, r *http.Request) error {
	payload := r.Context().Value(ctxKeyPayload).(*personalFolderPayload)
	tl, err := getOpenTimeline(payload.RepoID)
	if err != nil {
		return err
	}
	folders, err := tl.PersonalFolders(r.Context())
	return jsonResponse(w, folders, err)
}

func (s *server) handleCheckPersonalFolder(w http.ResponseWriter, r *http.Request) error {
	payload := r.Context().Value(ctxKeyPayload).(*personalFolderPayload)
	folder, scanned, err := openPersonalFolder(r.Context(), payload.Path)
	if err != nil {
		return err
	}
	name := personalfolder.CleanName(filepath.Base(folder))
	if filepath.Dir(folder) == folder {
		name = "" // the top of a drive has no name of its own
	}
	return jsonResponse(w, map[string]any{
		"name":     name,
		"contents": describeContents(scanned),
	}, nil)
}

func (s *server) handleAddPersonalFolder(w http.ResponseWriter, r *http.Request) error {
	payload := r.Context().Value(ctxKeyPayload).(*personalFolderPayload)
	tl, err := getOpenTimeline(payload.RepoID)
	if err != nil {
		return err
	}
	name := personalfolder.CleanName(payload.Name)
	if name == "" {
		return personalFolderError("Please give the folder a name.", nil)
	}
	folder, scanned, err := openPersonalFolder(r.Context(), payload.Path)
	if err != nil {
		return err
	}
	if len(scanned.Files) == 0 {
		return personalFolderError("There is nothing in this folder that can be added.", nil)
	}

	const ownerEntityID = 1 // the person whose timeline it is
	options, err := json.Marshal(personalfolder.Options{Name: name, OwnerEntityID: ownerEntityID})
	if err != nil {
		return err
	}
	// the progress of an import counts the folder that each file is in too
	total := describeContents(scanned).Files + len(scanned.Files)
	jobID, err := tl.CreateJob(&timeline.ImportJob{
		Plan: timeline.ImportPlan{Files: []timeline.FileImport{{
			DataSourceName:    timeline.PersonalFolderDataSource,
			DataSourceOptions: options,
			Filenames:         []string{folder},
		}}},
		ProcessingOptions: timeline.ProcessingOptions{
			// files that are already in the timeline are found by their ID, but the processor needs this too
			ItemUniqueConstraints: map[string]bool{
				"data_source_name":      true,
				"intermediate_location": true,
				"data":                  true,
			},
			InferTimeZone: true,
		},
	}, time.Time{}, 0, total, 0)
	return jsonResponse(w, map[string]any{"job_id": jobID}, err)
}

// personalFolderResult says what became of each file in a folder.
type personalFolderResult struct {
	Name     string                 `json:"name"`
	Added    int                    `json:"added"`   // by this job
	Already  int                    `json:"already"` // was in the timeline before
	Undated  int                    `json:"undated"` // of those two
	Deleted  int                    `json:"deleted"` // was in the timeline, but someone deleted it, so it isn't added again
	Failed   skippedFiles           `json:"failed"`  // should be in the timeline, but isn't
	Contents personalFolderContents `json:"contents"`

	// If the folder can't be opened any more, only Added and Undated are known.
	Unplugged bool `json:"unplugged"`
}

func (s *server) handlePersonalFolderResult(w http.ResponseWriter, r *http.Request) error {
	payload := r.Context().Value(ctxKeyPayload).(*personalFolderPayload)
	tl, err := getOpenTimeline(payload.RepoID)
	if err != nil {
		return err
	}
	jobs, err := tl.GetJobs(r.Context(), []uint64{payload.JobID}, 0)
	if err != nil {
		return err
	}
	if len(jobs) == 0 {
		return personalFolderError("This folder could not be found in the list of what has been added.", nil)
	}
	folder, name, err := personalFolderOfJob(jobs[0])
	if err != nil {
		return err
	}
	stored, err := tl.PersonalFolderFiles(r.Context(), name)
	if err != nil {
		return err
	}
	_, scanned, err := openPersonalFolder(r.Context(), folder)
	result := comparePersonalFolder(scanned, err == nil, stored, payload.JobID)
	result.Name = name
	return jsonResponse(w, result, nil)
}

// personalFolderOfJob returns the path of the folder that a
// job adds, and the name that the folder has in the timeline.
func personalFolderOfJob(job timeline.Job) (string, string, error) {
	var config timeline.ImportJob
	if err := json.Unmarshal([]byte(job.Config), &config); err != nil {
		return "", "", fmt.Errorf("reading job configuration: %w", err)
	}
	if len(config.Plan.Files) != 1 || config.Plan.Files[0].DataSourceName != timeline.PersonalFolderDataSource ||
		len(config.Plan.Files[0].Filenames) != 1 {
		return "", "", errors.New("not a job that adds a personal folder")
	}
	var options personalfolder.Options
	if err := json.Unmarshal(config.Plan.Files[0].DataSourceOptions, &options); err != nil {
		return "", "", fmt.Errorf("reading data source options: %w", err)
	}
	return config.Plan.Files[0].Filenames[0], personalfolder.CleanName(options.Name), nil
}

func comparePersonalFolder(scanned personalfolder.Contents, opened bool, stored []timeline.PersonalFolderFile, jobID uint64) personalFolderResult {
	// a file is in the timeline more than once if it was edited in between
	type state struct{ added, already, dated, deleted bool }
	byPath := make(map[string]state)
	for _, f := range stored {
		st := byPath[f.Path]
		switch {
		case f.Deleted:
			st.deleted = true
		case f.JobID == jobID:
			st.added = true
			st.dated = f.Dated
		default:
			st.already = true
			st.dated = st.dated || f.Dated
		}
		byPath[f.Path] = st
	}

	result := personalFolderResult{Unplugged: !opened, Failed: skippedFiles{Paths: []string{}}}
	count := func(st state) {
		switch {
		case st.added:
			result.Added++
		case st.already:
			result.Already++
		}
		if !st.dated {
			result.Undated++
		}
	}
	if !opened {
		for _, st := range byPath {
			if st.added {
				count(st)
			}
		}
		return result
	}

	result.Contents = describeContents(scanned)
	for _, fpath := range scannedPaths(scanned) {
		switch st, ok := byPath[fpath]; {
		case st.added || st.already:
			count(st)
		case ok:
			result.Deleted++
		default:
			result.Failed.add(fpath)
		}
	}
	return result
}

// scannedPaths returns the paths of all files, including the moving parts of photos.
func scannedPaths(scanned personalfolder.Contents) []string {
	paths := make([]string, 0, len(scanned.Files))
	for _, f := range scanned.Files {
		paths = append(paths, f.Path)
		if f.Moving != nil {
			paths = append(paths, f.Moving.Path)
		}
	}
	return paths
}

func (sf *skippedFiles) add(fpath string) {
	const maxListed = 200
	sf.Count++
	if len(sf.Paths) < maxListed {
		sf.Paths = append(sf.Paths, fpath)
	}
}

func describeContents(scanned personalfolder.Contents) personalFolderContents {
	contents := personalFolderContents{Skipped: make(map[personalfolder.Reason]skippedFiles)}
	for _, f := range scanned.Files {
		contents.Files++
		contents.Bytes += f.Size
		if f.Moving != nil {
			contents.Files++
			contents.Bytes += f.Moving.Size
		}
		switch f.Kind {
		case personalfolder.KindPhoto:
			contents.Photos++
		case personalfolder.KindVideo:
			contents.Videos++
		case personalfolder.KindAudio:
			contents.Audio++
		case personalfolder.KindDocument:
			contents.Documents++
			if slices.Contains([]string{".zip", ".rar", ".7z", ".tar", ".gz", ".tgz"}, strings.ToLower(path.Ext(f.Path))) {
				contents.Zipped++
			}
		}
	}
	for _, skipped := range scanned.Skipped {
		group := contents.Skipped[skipped.Reason]
		group.add(skipped.Path)
		contents.Skipped[skipped.Reason] = group
	}
	return contents
}

// openPersonalFolder lists what is in a folder, unless it's
// one that can't be added, in which case the error says why.
func openPersonalFolder(ctx context.Context, folder string) (string, personalfolder.Contents, error) {
	var none personalfolder.Contents
	if !filepath.IsAbs(folder) {
		return "", none, personalFolderError("Please choose a folder.", nil)
	}
	folder = filepath.Clean(folder)
	info, err := os.Stat(folder)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", none, personalFolderError("That folder could not be found. If it is on a USB drive, check that the drive is plugged in.", err)
	case err != nil:
		return "", none, personalFolderError("That folder could not be opened.", err)
	case !info.IsDir():
		return "", none, personalFolderError("Please choose a folder, not a file. To add a single file, put it in a folder first.", nil)
	}
	if insideTimeline(folder) {
		return "", none, personalFolderError("This folder belongs to an archive already. Please choose a different one.", nil)
	}
	scanned, err := personalfolder.Scan(ctx, os.DirFS(folder))
	if err != nil {
		return "", none, personalFolderError("That folder could not be opened.", err)
	}
	if scanned.Platform != "" {
		return "", none, personalFolderError(fmt.Sprintf(
			"This looks like a download from %s. To add it, use Import, then Files on computer, so that its dates, messages, and albums are understood.",
			scanned.Platform), nil)
	}
	if len(scanned.Skipped) > 0 && scanned.Skipped[0].Path == "." {
		return "", none, personalFolderError("This folder is a package made from an archive. Please choose a different one.", nil)
	}
	return folder, scanned, nil
}

// insideTimeline returns true if a folder is a timeline, or is somewhere within one.
func insideTimeline(folder string) bool {
	if resolved, err := filepath.EvalSymlinks(folder); err == nil {
		folder = resolved
	}
	for {
		if _, err := os.Stat(filepath.Join(folder, timeline.DBFilename)); err == nil {
			return true
		}
		up := filepath.Dir(folder)
		if up == folder {
			return false
		}
		folder = up
	}
}

// personalFolderError is an error with a message that is meant for the person using the app.
func personalFolderError(message string, err error) error {
	if err == nil {
		err = errors.New("folder can't be added")
	}
	return Error{
		Err:        err,
		HTTPStatus: http.StatusBadRequest,
		Log:        "personal folder",
		Message:    message,
	}
}
