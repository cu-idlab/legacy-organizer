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

// Package instagram implements a data source for importing data from Instagram archive files.
package instagram

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/timelinize/timelinize/datasources/facebook"
	"github.com/timelinize/timelinize/timeline"
	"go.uber.org/zap"
)

func init() {
	err := timeline.RegisterDataSource(timeline.DataSource{
		Name:            "instagram",
		Title:           "Instagram",
		Icon:            "instagram.svg",
		NewFileImporter: func() timeline.FileImporter { return new(Client) },
	})
	if err != nil {
		timeline.Log.Fatal("registering data source", zap.Error(err))
	}
}

// Client implements the timeline.Client interface.
type Client struct{}

// These are the layouts seen so far; see also the comment in the layout.go file of the
// facebook package, which this has a lot in common with:
//
//	2018 - early 2021  media.json, messages.json, profile.json, photos/, videos/, ... (see flat.go)
//	2021 - 2022        account_information/personal_information.json, content/posts_1.json, media/, messages/
//	2022 - 2023        personal_information/personal_information.json, content/ and messages/ later moved
//	                   into your_instagram_activity/
//	2024 -             personal_information/personal_information/personal_information.json,
//	                   your_instagram_activity/media/posts_1.json, media/
//
// The last three exist in both JSON and HTML, with the same names of folders and files.
//
// There is a sample of these in testdata/formats, which the tests import.

// contentFolders are the folders that have the lists of posts and stories.
var contentFolders = []string{"content", "media"}

// profilePaths are where the profile information is, newest first, either in the
// root of the export or in one of the activity folders. In HTML exports, it's the
// same with another extension.
var profilePaths = []string{
	"personal_information/personal_information/personal_information.json",
	"personal_information/personal_information.json",
	"account_information/personal_information.json",
}

const activityFolder = "your_instagram_activity"

// contentFilename matches the lists of posts, and other lists that look the same.
var contentFilename = regexp.MustCompile(`^(posts|reels|igtv_videos|archived_posts|profile_photos|other_content|stories)(_\d+)?\.(json|html)$`)

// Recognize returns whether the file or folder is recognized.
func (Client) Recognize(_ context.Context, dirEntry timeline.DirEntry, _ timeline.RecognizeParams) (timeline.Recognition, error) {
	if !dirEntry.IsDir() {
		return timeline.Recognition{}, nil
	}
	if dirEntry.FileExists("personal_information/personal_information/instagram_profile_information.json") &&
		dirEntry.FileExists(activityFolder) {
		return timeline.Recognition{Confidence: 1.0}, nil
	}
	hasProfile := slices.ContainsFunc(profilePaths, func(fpath string) bool {
		return dirEntry.FileExists(fpath) || dirEntry.FileExists(htmlPath(fpath))
	})
	hasContent := slices.ContainsFunc([]string{"media", "content", "messages", activityFolder}, dirEntry.FileExists)
	if (hasProfile && hasContent) || isFlat(dirEntry) {
		return timeline.Recognition{Confidence: .95}, nil
	}

	if strings.HasPrefix(dirEntry.Name(), "instagram-") || dirEntry.FileExists(activityFolder) {
		return timeline.Recognition{Confidence: .9}, nil
	}
	return timeline.Recognition{}, nil
}

// htmlPath returns the path that a JSON file has in an export in HTML format.
func htmlPath(fpath string) string {
	return strings.TrimSuffix(fpath, ".json") + ".html"
}

// FileImport imports data from the file or folder.
func (c *Client) FileImport(ctx context.Context, dirEntry timeline.DirEntry, params timeline.ImportParams) error {
	imp := &importer{
		d:      dirEntry,
		params: params,
		pages:  facebook.NewHTMLReader(dirEntry, params, facebook.InstagramZone),
	}

	var err error
	if isFlat(dirEntry) {
		err = imp.importFlat(ctx)
	} else {
		err = imp.importFolders(ctx)
	}
	if err != nil {
		return err
	}

	if err := params.Report.AddUnread(dirEntry, describeUnread); err != nil {
		return fmt.Errorf("looking for files that were not imported: %w", err)
	}
	return nil
}

// importer imports one export.
type importer struct {
	d      timeline.DirEntry
	params timeline.ImportParams
	owner  timeline.Entity
	pages  *facebook.HTMLReader // for exports in HTML format
}

func (imp *importer) importFolders(ctx context.Context) error {
	if err := imp.setOwner(ctx); err != nil {
		return err
	}

	for _, folder := range facebook.ActivityFolders(imp.d, contentFolders...) {
		for _, contentFolder := range contentFolders {
			entries, err := facebook.ReadDirNaturally(imp.d, path.Join(folder, contentFolder))
			if err != nil {
				return err
			}
			for _, entry := range entries {
				match := contentFilename.FindStringSubmatch(entry.Name())
				if match == nil || entry.IsDir() {
					continue
				}
				fpath := path.Join(folder, contentFolder, entry.Name())
				if facebook.HasJSONTwin(imp.d, fpath, imp.params) {
					continue
				}
				err := facebook.ReadExportFile(ctx, imp.d, fpath, imp.params, func(data []byte) error {
					return imp.importPosts(ctx, fpath, match[1], data)
				})
				if err != nil {
					return err
				}
			}
		}
	}

	return facebook.GetMessages(ctx, "instagram", imp.d, imp.params, imp.pages)
}

// importPosts imports a file with a list of posts, or of a certain kind of posts.
func (imp *importer) importPosts(ctx context.Context, fpath, kind string, data []byte) error {
	posts, damaged, err := facebook.DecodeEntries(imp.pages, fpath, data, htmlPosts, "media", "uri")
	if err != nil {
		return err
	}
	unknown := 0
	for _, post := range posts {
		if err := ctx.Err(); err != nil {
			return err
		}
		// stories are only the media
		if len(post.Media) == 0 && post.URI != "" {
			post.Media, post.Title = []instaMedia{post.instaMedia}, ""
		}
		if len(post.Media) == 0 && post.Title == "" {
			unknown++
			continue
		}

		// TODO: Maybe stories should go into a collection
		if kind == "stories" {
			for _, story := range post.Media {
				item := imp.mediaItem(story)
				item.Metadata = timeline.Metadata{"Caption": facebook.FixString(story.Title)}
				imp.params.Pipeline <- &timeline.Graph{Item: item}
			}
			continue
		}
		imp.importPost(post, fpath)
	}
	imp.params.Report.Problems(fpath, "an entry could only be partly read", damaged)
	imp.params.Report.Problems(fpath, "an entry is laid out in a way that this app doesn't know", unknown)
	return nil
}

// importPost imports a post, which must have media or a title. It may have multiple
// media items, we'll treat them as attachments.
func (imp *importer) importPost(post instaPost, fpath string) {
	var ig *timeline.Graph
	attachments := post.Media

	// if there is text, use that as the "main" item
	if postText := post.allText(); postText != "" {
		ig = &timeline.Graph{
			Item: &timeline.Item{
				Classification: timeline.ClassSocial,
				Timestamp:      post.timestamp(),
				Owner:          imp.owner,
				Content: timeline.ItemData{
					Data: timeline.StringData(postText),
				},
				IntermediateLocation: fpath,
			},
		}
	} else {
		// the 0th media is used as the root of the graph
		ig = &timeline.Graph{Item: imp.mediaItem(attachments[0])}
		attachments = attachments[1:]
	}

	// add remaining media to graph
	for _, attachment := range attachments {
		ig.ToItem(timeline.RelAttachment, imp.mediaItem(attachment))
	}

	imp.params.Pipeline <- ig
}

func (imp *importer) mediaItem(m instaMedia) *timeline.Item {
	item := &timeline.Item{
		Classification:       timeline.ClassSocial,
		Timestamp:            unixTime(m.CreationTimestamp),
		Location:             m.location(),
		Owner:                imp.owner,
		IntermediateLocation: m.URI,
		Content: timeline.ItemData{
			Filename: path.Base(m.URI),
		},
	}
	if !imp.d.FileExists(m.URI) {
		imp.params.Report.Expect(path.Join(imp.d.Filename, m.URI))
		return item
	}
	imp.params.Report.MarkRead(path.Join(imp.d.Filename, m.URI))
	item.Content.Data = func(_ context.Context) (io.ReadCloser, error) {
		return imp.d.Open(m.URI)
	}
	return item
}

// setOwner sets the owner to the person in the profile. An export with multiple parts has
// that in only one of them, so if there's none, the owner is the owner of the timeline.
func (imp *importer) setOwner(ctx context.Context) error {
	if repoOwner, ok := ctx.Value(timeline.RepoOwnerCtxKey).(timeline.Entity); ok {
		imp.owner = timeline.Entity{ID: repoOwner.ID}
	}

	for _, folder := range append([]string{"."}, facebook.ActivityFolders(imp.d, "personal_information", "account_information")...) {
		for _, profilePath := range profilePaths {
			fpath := path.Join(folder, profilePath)
			if !imp.d.FileExists(fpath) {
				fpath = htmlPath(fpath)
			}
			if !imp.d.FileExists(fpath) {
				continue
			}
			return facebook.ReadExportFile(ctx, imp.d, fpath, imp.params, func(data []byte) error {
				profiles, _, err := facebook.DecodeEntries(imp.pages, fpath, data, htmlProfile, "string_map_data")
				if err != nil {
					return err
				}
				if len(profiles) == 0 {
					return timeline.ErrUnknownLayout
				}
				owner, ok := profiles[0].owner(imp.d)
				if !ok {
					// the names of the fields are in the language of the account
					return errProfileLanguage
				}
				imp.owner = owner
				imp.pages.Owner = owner.Name
				for _, picture := range profiles[0].MediaMapData {
					imp.params.Report.MarkRead(path.Join(imp.d.Filename, picture.URI))
				}
				return nil
			})
		}
	}
	return nil
}

var errProfileLanguage = errors.New("the username isn't there, which can happen if Instagram was not used in English")

func unixTime(seconds int64) time.Time {
	if seconds == 0 {
		return time.Time{}
	}
	return time.Unix(seconds, 0).UTC()
}

// describeUnread returns what kind of data a file has, or an empty string if
// it's nothing that belongs in an archive of someone's life.
func describeUnread(fpath string) string {
	folder, _, inFolder := strings.Cut(strings.TrimPrefix(fpath, activityFolder+"/"), "/")
	if inFolder {
		if ext := strings.ToLower(path.Ext(fpath)); ext != ".json" && ext != ".txt" && ext != ".html" &&
			slices.Contains([]string{"media", "photos", "videos", "stories", "profile", "direct"}, folder) {
			return "photos and videos that its lists don't mention"
		}
		return facebook.DescribeUnread(fpath)
	}
	name := strings.TrimRight(strings.TrimSuffix(folder, path.Ext(folder)), "_-()0123456789")
	switch name {
	case "comments", "likes", "saved", "connections", "stories_activities", "guides":
		return strings.ReplaceAll(name, "_", " ")
	case "uploaded_contacts":
		return "contacts"
	case "account_history", "autofill", "checkout", "devices", "information_about_you", "searches", "seen_content", "settings":
		return ""
	}
	return facebook.DescribeUnread(fpath)
}
