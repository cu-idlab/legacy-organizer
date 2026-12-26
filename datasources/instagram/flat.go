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

package instagram

import (
	"context"
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/timelinize/timelinize/datasources/facebook"
	"github.com/timelinize/timelinize/timeline"
)

// This file has what's needed for exports from 2018 to early 2021. Those have all of
// the JSON files in the root, with a format that has nothing in common with later ones.

const (
	flatProfileFilename = "profile.json"
	flatPostsKindPhotos = "photos"
	flatPostsKindVideos = "videos"
)

var (
	flatMediaFilename    = regexp.MustCompile(`^media([-_]\(?\d+\)?)?\.json$`)
	flatMessagesFilename = regexp.MustCompile(`^messages([-_]\(?\d+\)?)?\.json$`)
)

// times have been seen with and without a time zone; it's UTC
var flatTimeLayouts = []string{
	time.RFC3339,
	"2006-01-02T15:04:05",
	time.DateTime,
}

func isFlat(d timeline.DirEntry) bool {
	entries, err := d.ReadDir(".")
	if err != nil {
		return false
	}
	var hasMedia, hasOther bool
	for _, entry := range entries {
		switch name := entry.Name(); {
		case entry.IsDir():
		case flatMediaFilename.MatchString(name):
			hasMedia = true
		case flatMessagesFilename.MatchString(name),
			slices.Contains([]string{flatProfileFilename, "account_history.json", "comments.json", "connections.json", "likes.json"}, name):
			hasOther = true
		}
	}
	return hasMedia && hasOther
}

func (imp *importer) importFlat(ctx context.Context) error {
	if err := imp.setFlatOwner(ctx); err != nil {
		return err
	}
	entries, err := facebook.ReadDirNaturally(imp.d, ".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		var process func(context.Context, string, []byte) error
		switch {
		case entry.IsDir():
			continue
		case flatMediaFilename.MatchString(entry.Name()):
			process = imp.importFlatMedia
		case flatMessagesFilename.MatchString(entry.Name()):
			process = imp.importFlatMessages
		default:
			continue
		}
		err := facebook.ReadExportFile(ctx, imp.d, entry.Name(), imp.params, func(data []byte) error {
			return process(ctx, entry.Name(), data)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func (imp *importer) setFlatOwner(ctx context.Context) error {
	if repoOwner, ok := ctx.Value(timeline.RepoOwnerCtxKey).(timeline.Entity); ok {
		imp.owner = timeline.Entity{ID: repoOwner.ID}
	}
	if !imp.d.FileExists(flatProfileFilename) {
		return nil
	}
	return facebook.ReadExportFile(ctx, imp.d, flatProfileFilename, imp.params, func(data []byte) error {
		profiles, _, err := timeline.DecodeRecords[profile](data, "username")
		if err != nil {
			return err
		}
		if len(profiles) == 0 || profiles[0].Username == "" {
			return timeline.ErrUnknownLayout
		}
		imp.owner = newOwner(imp.d, profiles[0], "")
		return nil
	})
}

type flatMedia struct {
	Caption string `json:"caption"`
	TakenAt string `json:"taken_at"`
	Path    string `json:"path"`
}

func (imp *importer) importFlatMedia(ctx context.Context, fpath string, data []byte) error {
	var kinds map[string]json.RawMessage
	if err := json.Unmarshal(data, &kinds); err != nil {
		return err
	}

	// the photos and videos of a post are separate entries, with the same time and caption
	type postKey struct{ takenAt, caption string }
	posts := make(map[postKey]*instaPost)
	var order []postKey

	for _, kind := range []string{flatPostsKindPhotos, flatPostsKindVideos, "stories", "profile", "direct"} {
		if kinds[kind] == nil {
			continue
		}
		entries, damaged, err := timeline.DecodeRecords[flatMedia](kinds[kind], "path")
		if err != nil {
			return err
		}
		unknown := 0
		for _, entry := range entries {
			if err := ctx.Err(); err != nil {
				return err
			}
			if entry.Path == "" {
				unknown++
				continue
			}
			m := instaMedia{URI: entry.Path}
			takenAt, err := timeline.ParseTimeInAnyLayout(entry.TakenAt, flatTimeLayouts...)
			if err != nil {
				damaged++
			} else {
				m.CreationTimestamp = takenAt.Unix()
			}

			if kind == flatPostsKindPhotos || kind == flatPostsKindVideos {
				key := postKey{entry.TakenAt, entry.Caption}
				if posts[key] == nil {
					posts[key] = &instaPost{instaMedia: instaMedia{Title: entry.Caption, CreationTimestamp: m.CreationTimestamp}}
					order = append(order, key)
				}
				posts[key].Media = append(posts[key].Media, m)
				continue
			}

			item := imp.mediaItem(m)
			item.Metadata = timeline.Metadata{"Caption": facebook.FixString(entry.Caption)}
			if kind == "direct" {
				item.Classification = timeline.ClassMessage
			}
			imp.params.Pipeline <- &timeline.Graph{Item: item}
		}
		imp.params.Report.Problems(fpath, "an entry could only be partly read", damaged)
		imp.params.Report.Problems(fpath, "an entry is laid out in a way that this app doesn't know", unknown)
		delete(kinds, kind)
	}
	for _, key := range order {
		imp.importPost(*posts[key], fpath)
	}
	for kind := range kinds {
		imp.params.Report.Problem(fpath, "the list of "+strings.ReplaceAll(kind, "_", " ")+" isn't one that this app knows")
	}
	return nil
}

type flatConversation struct {
	Participants []string      `json:"participants"`
	Conversation []flatMessage `json:"conversation"`
}

type flatMessage struct {
	Sender    string `json:"sender"`
	CreatedAt string `json:"created_at"`
	Text      string `json:"text"`

	// what else a message can be; these are texts, or links to Instagram's servers
	Media             string `json:"media"`
	MediaURL          string `json:"media_url"`
	MediaShareCaption string `json:"media_share_caption"`
	MediaShareURL     string `json:"media_share_url"`
	StoryShare        string `json:"story_share"`
	StoryShareCaption string `json:"story_share_caption"`
	VoiceMedia        string `json:"voice_media"`
	Link              string `json:"link"`
	Heart             string `json:"heart"`
	Action            string `json:"action"`
	VideoCallAction   string `json:"video_call_action"`
	ProfileShareName  string `json:"profile_share_name"`
	ProfileShareUser  string `json:"profile_share_username"`
	LiveVideoInvite   string `json:"live_video_invite"`
	AnimatedImages    struct {
		Original struct {
			URL string `json:"url"`
		} `json:"original"`
	} `json:"animated_media_images"`

	Likes []struct {
		Username string `json:"username"`
	} `json:"likes"`
}

// allText returns everything that the message says or links to.
func (m flatMessage) allText() string {
	var texts []string
	for _, text := range []string{
		m.Text, m.Heart, m.StoryShare, m.StoryShareCaption, m.MediaShareCaption, m.MediaShareURL, m.Link,
		m.ProfileShareName, m.ProfileShareUser, m.LiveVideoInvite, m.VideoCallAction, m.Action,
		m.Media, m.MediaURL, m.VoiceMedia, m.AnimatedImages.Original.URL,
	} {
		if text = strings.TrimSpace(facebook.FixString(text)); text != "" && !slices.Contains(texts, text) {
			texts = append(texts, text)
		}
	}
	return strings.Join(texts, "\n")
}

func (imp *importer) importFlatMessages(ctx context.Context, fpath string, data []byte) error {
	conversations, damaged, err := timeline.DecodeRecords[flatConversation](data, "participants", "conversation")
	if err != nil {
		return err
	}
	var unknown, linked int
	for _, conversation := range conversations {
		for _, msg := range conversation.Conversation {
			if err := ctx.Err(); err != nil {
				return err
			}
			text := msg.allText()
			if msg.Sender == "" || text == "" {
				unknown++
				continue
			}
			if msg.Media != "" || msg.MediaURL != "" || msg.VoiceMedia != "" {
				linked++
			}
			sentAt, err := timeline.ParseTimeInAnyLayout(msg.CreatedAt, flatTimeLayouts...)
			if err != nil {
				damaged++
			}

			ig := &timeline.Graph{
				Item: &timeline.Item{
					Classification:       timeline.ClassMessage,
					Timestamp:            sentAt,
					Owner:                *imp.flatUser(msg.Sender),
					IntermediateLocation: path.Join(imp.d.Filename, fpath),
					Content: timeline.ItemData{
						Data: timeline.StringData(text),
					},
				},
			}
			for _, participant := range conversation.Participants {
				if participant != msg.Sender {
					ig.ToEntity(timeline.RelSent, imp.flatUser(participant))
				}
			}
			for _, like := range msg.Likes {
				ig.FromEntityWithValue(imp.flatUser(like.Username), timeline.RelReacted, "❤")
			}
			imp.params.Pipeline <- ig
		}
	}
	imp.params.Report.Problems(fpath, "an entry could only be partly read", damaged)
	imp.params.Report.Problems(fpath, "a message is empty, or of a kind that this app doesn't know", unknown)
	imp.params.Report.Problems(fpath, "a photo, video, or voice message is only a link in this export, which may no longer work", linked)
	return nil
}

func (imp *importer) flatUser(username string) *timeline.Entity {
	if imp.owner.Name != "" {
		if ownUsername, ok := imp.owner.AttributeValue("instagram_username").(string); ok && ownUsername == username {
			return &imp.owner
		}
	}
	return &timeline.Entity{
		Name: username,
		Attributes: []timeline.Attribute{
			{
				Name:     "instagram_username",
				Value:    username,
				Identity: true,
			},
		},
	}
}
