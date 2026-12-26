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
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.uber.org/zap"
)

// JobTypeHandoff is the job that writes a handoff package: an ordinary
// folder holding everything in the timeline, which opens in any web
// browser with nothing to install.
const JobTypeHandoff JobType = "handoff"

// Names inside a handoff package. These are seen by the people who receive
// one, so they are written for them, and they only use characters that are
// allowed on every common file system.
const (
	// HandoffStartPage is the name of the page to open. It also tells a package from any other folder.
	HandoffStartPage = "Open this first.html"

	handoffReadMe          = "Read me.txt"
	handoffPhotosDir       = "Photos and videos"
	handoffAudioDir        = "Audio"
	handoffDocumentsDir    = "Documents"
	handoffFoldersDir      = "Folders"
	handoffAttachmentsDir  = "Attachments"
	handoffPagesDir        = "Pages"
	handoffDataDir         = "Data"
	handoffNoDateDir       = "No date"
	handoffSummaryFile     = handoffDataDir + "/summary.json"
	handoffChecksumsFile   = handoffDataDir + "/checksums-sha256.txt"
	handoffUnfinishedLabel = " (not finished)"
	handoffMarkerFile      = "NOT FINISHED.txt"
)

// Leave some room on the drive, because small files take
// up more space on it than the number of bytes in them.
const handoffSpaceMargin = 100 * 1024 * 1024

// HandoffError is a problem that a person can do something about.
// Its text is plain enough to show as it is.
type HandoffError struct {
	Message string
	Err     error
}

func (e HandoffError) Error() string {
	if e.Err != nil {
		return e.Message + " (" + e.Err.Error() + ")"
	}
	return e.Message
}

func (e HandoffError) Unwrap() error { return e.Err }

// HandoffInfo describes what a handoff package holds.
type HandoffInfo struct {
	Name          string          `json:"name"`
	Created       time.Time       `json:"created,omitzero"`
	Photos        int             `json:"photos"`
	Videos        int             `json:"videos"`
	Audio         int             `json:"audio"`
	Albums        int             `json:"albums"`
	Folders       int             `json:"folders"`      // folders that someone put together, and added
	FolderFiles   int             `json:"folder_files"` // files in them
	Posts         int             `json:"posts"`
	Conversations int             `json:"conversations"`
	Messages      int             `json:"messages"`
	Emails        int             `json:"emails"`
	People        int             `json:"people"`
	Places        int             `json:"places"`
	Other         int             `json:"other"`
	NoDate        int             `json:"no_date"`       // photos, videos, and audio without a date
	Files         int             `json:"files"`         // original files copied
	FileBytes     int64           `json:"file_bytes"`    // size of those files
	FirstYear     int             `json:"first_year"`    // 0 if nothing has a date
	LastYear      int             `json:"last_year"`     // 0 if nothing has a date
	Sources       []HandoffSource `json:"sources"`       // where the items came from
	MissingFiles  []string        `json:"missing_files"` // items that are in the archive without their file
	DamagedFiles  []string        `json:"damaged_files"` // files that no longer match what was imported
}

// HandoffSource is a data source and the number of items from it.
type HandoffSource struct {
	Title string `json:"title"`
	Items int    `json:"items"`
}

// handoffJob writes a handoff package.
type handoffJob struct {
	// Absolute path of the finished package. The folder
	// must not exist; the one it goes in must.
	Folder string `json:"folder"`
}

// HandoffInfo returns what a handoff package made now would hold.
func (tl *Timeline) HandoffInfo(ctx context.Context) (HandoffInfo, error) {
	arch, err := tl.loadHandoffArchive(ctx)
	if err != nil {
		return HandoffInfo{}, err
	}
	defer arch.close()
	return arch.info, nil
}

// CreateHandoffPackage starts a job which writes everything in the timeline to a new
// folder within destination. It returns the job ID and the path the finished package
// will have. Items that have been deleted or hidden are left out.
func (tl *Timeline) CreateHandoffPackage(ctx context.Context, destination string) (uint64, string, error) {
	if !filepath.IsAbs(destination) {
		return 0, "", HandoffError{Message: "Please choose a folder to save the package in."}
	}
	destination = filepath.Clean(destination)

	info, err := os.Stat(destination)
	if errors.Is(err, fs.ErrNotExist) {
		return 0, "", HandoffError{Message: "That folder could not be found. If it is on a USB drive, check that the drive is plugged in.", Err: err}
	}
	if err != nil {
		return 0, "", HandoffError{Message: "That folder could not be opened.", Err: err}
	}
	if !info.IsDir() {
		return 0, "", HandoffError{Message: "Please choose a folder, not a file."}
	}
	inside, err := folderContains(tl.repoDir, destination)
	if err != nil {
		return 0, "", err
	}
	if inside {
		return 0, "", HandoffError{Message: "Please choose a different folder. This one belongs to the archive itself."}
	}

	// a package made in the middle of an import would silently be missing things
	var imports int
	err = tl.db.ReadPool.QueryRowContext(ctx, `SELECT count() FROM jobs WHERE type=? AND state IN (?, ?, ?, ?)`,
		JobTypeImport, JobQueued, JobStarted, JobPaused, JobInterrupted).Scan(&imports)
	if err != nil {
		return 0, "", fmt.Errorf("checking for unfinished imports: %w", err)
	}
	if imports > 0 {
		return 0, "", HandoffError{Message: "Files are still being added to the archive. Please wait until that has finished."}
	}

	name, err := tl.handoffOwnerName(ctx)
	if err != nil {
		return 0, "", err
	}
	if name == "" {
		name = "My"
	}
	base := handoffSafeName(name+" archive "+time.Now().Format(time.DateOnly), "Archive")
	folder := filepath.Join(destination, base)
	for i := 2; ; i++ {
		if _, err := os.Lstat(folder); errors.Is(err, fs.ErrNotExist) {
			break
		} else if err != nil {
			return 0, "", HandoffError{Message: "That folder could not be opened.", Err: err}
		}
		folder = filepath.Join(destination, fmt.Sprintf("%s (%d)", base, i))
	}

	jobID, err := tl.CreateJob(handoffJob{Folder: folder}, time.Time{}, 0, 0, 0)
	if err != nil {
		return 0, "", err
	}
	return jobID, folder, nil
}

// HandoffResult returns what is in the package written by the given job, which
// must have finished successfully, and the path of the package.
func (tl *Timeline) HandoffResult(ctx context.Context, jobID uint64) (HandoffInfo, string, error) {
	tx, err := tl.db.ReadPool.BeginTx(ctx, nil)
	if err != nil {
		return HandoffInfo{}, "", err
	}
	defer tx.Rollback()

	job, err := tl.loadJob(ctx, tx, jobID, false)
	if err != nil {
		return HandoffInfo{}, "", err
	}
	if job.Type != JobTypeHandoff {
		return HandoffInfo{}, "", fmt.Errorf("job %d is of type %s", jobID, job.Type)
	}
	var hj handoffJob
	if err := json.Unmarshal([]byte(job.Config), &hj); err != nil {
		return HandoffInfo{}, "", fmt.Errorf("decoding job configuration: %w", err)
	}
	var info HandoffInfo
	summary, err := os.ReadFile(filepath.Join(hj.Folder, filepath.FromSlash(handoffSummaryFile)))
	if err != nil {
		return HandoffInfo{}, hj.Folder, HandoffError{Message: "The package could not be found. It may have been moved, or its drive unplugged.", Err: err}
	}
	if err := json.Unmarshal(summary, &info); err != nil {
		return HandoffInfo{}, hj.Folder, fmt.Errorf("decoding package summary: %w", err)
	}
	return info, hj.Folder, nil
}

// Run writes the package. It starts from the beginning if it was interrupted.
func (hj handoffJob) Run(job *ActiveJob, _ []byte) error {
	err := hj.run(job)
	if err != nil && !errors.Is(err, context.Canceled) {
		// the message stays with a failed job, so this is what the person sees
		message := "Something went wrong, so the package was not finished."
		var herr HandoffError
		if errors.As(err, &herr) {
			message = herr.Message
		} else if friendly := handoffWriteProblem(err); friendly != "" {
			message = friendly
		}
		job.Message(message)
	}
	return err
}

func (hj handoffJob) run(job *ActiveJob) (err error) {
	ctx := job.Context()

	job.Message("Looking through the archive")
	arch, err := job.tl.loadHandoffArchive(ctx)
	if err != nil {
		return err
	}
	defer arch.close()

	if err := checkHandoffSpace(filepath.Dir(hj.Folder), arch); err != nil {
		return err
	}

	// everything is written to a folder that says it isn't finished, which gets
	// its real name only when it is complete, so that nobody hands over half of one
	staging := hj.Folder + handoffUnfinishedLabel
	if err := prepareHandoffStaging(staging); err != nil {
		return err
	}
	finished := false
	defer func() {
		if finished {
			return
		}
		if rmErr := os.RemoveAll(staging); rmErr != nil {
			job.Logger().Error("could not remove unfinished package", zap.String("folder", staging), zap.Error(rmErr))
		}
	}()

	w := newHandoffWriter(staging)

	const perFile = 2 // each file is copied, then read back
	job.SetTotal(len(arch.files)*perFile + arch.previewCount())

	if err := arch.copyFiles(job, w); err != nil {
		return err
	}
	job.Message("Making small versions of the pictures")
	if err := arch.writePreviews(job, w); err != nil {
		return err
	}
	job.Message("Writing the pages")
	if err := arch.writePages(job, w); err != nil {
		return err
	}
	if err := arch.writeData(job, w); err != nil {
		return err
	}
	job.Message("Checking that every file was saved correctly")
	if err := w.verify(job, arch); err != nil {
		return err
	}
	if err := w.writeChecksums(); err != nil {
		return err
	}

	if err := os.Remove(filepath.Join(staging, handoffMarkerFile)); err != nil {
		return fmt.Errorf("removing unfinished marker: %w", err)
	}
	if err := os.Rename(staging, hj.Folder); err != nil {
		return fmt.Errorf("giving the finished package its name: %w", err)
	}
	finished = true
	return nil
}

// prepareHandoffStaging creates the folder in which a package is put together. If one
// was left behind by an interrupted job (which has our marker in it), it is replaced.
func prepareHandoffStaging(staging string) error {
	marker := filepath.Join(staging, handoffMarkerFile)
	err := os.Mkdir(staging, 0755)
	if errors.Is(err, fs.ErrExist) {
		if _, statErr := os.Stat(marker); statErr != nil {
			return HandoffError{Message: `There is already a folder named "` + filepath.Base(staging) + `" there. Please move it or choose another place.`}
		}
		if err := os.RemoveAll(staging); err != nil {
			return fmt.Errorf("removing leftover unfinished package: %w", err)
		}
		err = os.Mkdir(staging, 0755)
	}
	if err != nil {
		return fmt.Errorf("creating package folder: %w", err)
	}
	return os.WriteFile(marker, []byte("This package was not finished, so things are missing from it. Please do not give it to anyone.\r\n"), 0600)
}

// checkHandoffSpace returns an error if the package is not going to fit.
func checkHandoffSpace(destination string, arch *handoffArchive) error {
	if maxSize := maxFileSize(destination); maxSize > 0 {
		for _, f := range arch.files {
			if f.size > maxSize {
				return HandoffError{Message: fmt.Sprintf("This drive can't hold files as large as %q (%s). Please use a drive formatted as exFAT, or choose another place.",
					f.displayName(), humanBytes(f.size))}
			}
		}
	}
	free, err := freeDiskSpace(destination)
	if err != nil {
		Log.Warn("could not check free space", zap.String("folder", destination), zap.Error(err))
		return nil // not knowing is no reason to stop; writing fails if there isn't enough
	}
	if need := arch.info.FileBytes + arch.info.FileBytes/10 + handoffSpaceMargin; free < need { // room for previews and pages
		return HandoffError{Message: fmt.Sprintf("There isn't enough room there. The package needs about %s, and %s is free.", humanBytes(need), humanBytes(free))}
	}
	return nil
}

// folderContains returns true if child is the same folder as parent or is within it.
func folderContains(parent, child string) (bool, error) {
	parentInfo, err := os.Stat(parent)
	if err != nil {
		return false, err
	}
	// compare the actual folders, since the same one can be spelled in more than one way
	if child, err = filepath.EvalSymlinks(child); err != nil {
		return false, err
	}
	for {
		info, err := os.Stat(child)
		if err == nil && os.SameFile(parentInfo, info) {
			return true, nil
		}
		up := filepath.Dir(child)
		if up == child {
			return false, nil
		}
		child = up
	}
}

func (tl *Timeline) handoffOwnerName(ctx context.Context) (string, error) {
	var name *string
	err := tl.db.ReadPool.QueryRowContext(ctx, `SELECT (SELECT name FROM entities WHERE id=?)`, handoffOwnerID).Scan(&name)
	if err != nil {
		return "", fmt.Errorf("loading name of timeline owner: %w", err)
	}
	if name == nil || strings.TrimSpace(*name) == "" {
		return "", nil
	}
	return strings.TrimSpace(*name), nil
}
