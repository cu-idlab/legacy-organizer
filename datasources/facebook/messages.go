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
	"fmt"
	"io"
	"io/fs"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/timelinize/timelinize/timeline"
)

// GetMessages imports the messages of a Facebook or Instagram export.
func GetMessages(ctx context.Context, dsName string, dirEntry timeline.DirEntry, params timeline.ImportParams, pages *HTMLReader) error {
	for _, activityFolder := range ActivityFolders(dirEntry, messagesFolder) {
		folder := path.Join(dirEntry.Filename, activityFolder, messagesFolder)

		// There are different kinds of folders with conversations: inbox, archived_threads,
		// message_requests, filtered_threads, e2ee_cutover... and there were none in 2018. So
		// we look in all of them, but not in the messages folder itself, which has settings.
		err := fs.WalkDir(dirEntry.FS, folder, func(fpath string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !isThreadFile(d.Name()) || path.Dir(fpath) == folder {
				return nil
			}
			relPath := strings.TrimPrefix(fpath, dirEntry.Filename+"/")
			if HasJSONTwin(dirEntry, relPath, params) {
				return nil
			}
			return ReadExportFile(ctx, dirEntry, relPath, params, func(data []byte) error {
				return processThread(dsName, dirEntry, relPath, data, params, pages)
			})
		})
		if err != nil {
			return fmt.Errorf("walking messages: %w", err)
		}

		// photos, videos, etc. that were sent in messages (done separately since they may not be in the same archive as the messages)
		if err := processMessageMedia(dirEntry, params, folder); err != nil {
			return fmt.Errorf("walking message media: %w", err)
		}
	}

	return nil
}

// isThreadFile returns whether a file has messages. Others can be web
// pages too, if someone has sent one.
func isThreadFile(name string) bool {
	return path.Ext(name) == ".json" || threadPageFilename.MatchString(name)
}

func processThread(dsName string, dirEntry timeline.DirEntry, fpath string, data []byte, params timeline.ImportParams, pages *HTMLReader) error {
	thread, damaged, err := decodeEntry(pages, fpath, data, htmlThread)
	if err != nil {
		return err
	}
	if thread.Messages == nil {
		return timeline.ErrUnknownLayout
	}

	var unknown int
	for _, msg := range thread.Messages {
		if msg.SenderName == "" && msg.TimestampMS == 0 {
			unknown++
			continue
		}

		senderName := FixString(msg.SenderName)
		sender := timeline.Entity{
			Name: senderName,
			Attributes: []timeline.Attribute{
				{
					Name:     dsName + "_name",
					Value:    senderName,
					Identity: true,
				},
			},
		}
		msgText := FixString(msg.Content)
		var msgTimestamp time.Time
		if msg.TimestampMS != 0 {
			msgTimestamp = time.UnixMilli(msg.TimestampMS).UTC()
		}

		var attachments []*timeline.Item

		medias := slices.Concat(msg.Photos, msg.Videos, msg.GIFs, msg.AudioFiles, msg.Files)
		if msg.Sticker.URI != "" {
			medias = append(medias, msg.Sticker)
		}
		for _, media := range medias {
			attached := &timeline.Item{
				Classification: timeline.ClassMessage,
				Owner:          sender,
			}
			media.fillItem(attached, dirEntry, "", params)
			if attached.Timestamp.IsZero() {
				attached.Timestamp = msgTimestamp
			}
			attachments = append(attachments, attached)
		}
		if msg.Share.Link != "" {
			if !strings.Contains(msgText, msg.Share.Link) {
				msgText += "\n\n" + msg.Share.Link
				if msg.Share.ShareText != "" {
					msgText += "\n" + FixString(msg.Share.ShareText)
				}
			} else if msg.Share.ShareText != "" {
				msgText += "\n\n" + FixString(msg.Share.ShareText)
			}
		}

		msgText = strings.TrimSpace(msgText)

		var item *timeline.Item
		switch {
		case msgText != "":
			item = &timeline.Item{
				Classification: timeline.ClassMessage,
				Timestamp:      msgTimestamp,
				Owner:          sender,
				Content: timeline.ItemData{
					Data: timeline.StringData(msgText),
				},
			}
		case len(attachments) > 0:
			item, attachments = attachments[0], attachments[1:]
		default:
			// found an empty message; I've seen this happen rarely,
			// like if a message IsUnsent; no content, so skip
			continue
		}

		ig := &timeline.Graph{Item: item}

		for _, attach := range attachments {
			ig.ToItem(timeline.RelAttachment, attach)
		}
		for _, recipient := range thread.sentTo(senderName, dsName) {
			ig.ToEntity(timeline.RelSent, recipient)
		}
		for _, reaction := range msg.Reactions {
			actor := FixString(reaction.Actor)
			ig.FromEntityWithValue(&timeline.Entity{
				Name: actor,
				Attributes: []timeline.Attribute{
					{
						Name:     dsName + "_name",
						Value:    actor,
						Identity: true,
					},
				},
			}, timeline.RelReacted, FixString(reaction.Reaction))
		}

		params.Pipeline <- ig
	}

	if damaged {
		reportRecords(params, fpath, 1, 0)
	}
	reportRecords(params, fpath, 0, unknown)

	return nil
}

// processMessageMedia fills in the data of items that messages refer to. The rest of what
// is known about them, including who sent them, comes from the messages (see fillItem).
func processMessageMedia(dirEntry timeline.DirEntry, params timeline.ImportParams, folder string) error {
	return fs.WalkDir(dirEntry.FS, folder, func(fpath string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err := params.Continue(); err != nil {
			return err
		}
		if d.IsDir() || strings.HasPrefix(d.Name(), ".") || d.Name() == "no-data.txt" {
			return nil
		}
		if isThreadFile(d.Name()) || path.Dir(fpath) == folder && isDataFile(d.Name()) { // the messages themselves, and settings
			return nil
		}
		params.Report.MarkRead(fpath)

		info, err := d.Info()
		if err != nil {
			return err
		}

		it := &timeline.Item{
			Classification:       timeline.ClassMessage,
			IntermediateLocation: fpath,
			Content: timeline.ItemData{
				Filename: d.Name(),
				Size:     uint64(info.Size()), //nolint:gosec // file sizes are not negative
				Data: func(_ context.Context) (io.ReadCloser, error) {
					return dirEntry.FS.Open(fpath)
				},
			},
		}
		it.Retrieval.SetKey(retrievalKey(dirEntry, fpath))
		params.Report.Found(retrievalKey(dirEntry, fpath))
		it.Retrieval.FieldUpdatePolicies = map[string]timeline.FieldUpdatePolicy{
			"data": timeline.UpdatePolicyPreferIncoming,
		}

		params.Pipeline <- &timeline.Graph{Item: it}

		return nil
	})
}
