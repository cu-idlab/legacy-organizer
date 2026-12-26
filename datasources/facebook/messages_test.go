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
	"io"
	"testing"
	"testing/fstest"

	"github.com/timelinize/timelinize/timeline"
)

func TestMessageMedia(t *testing.T) {
	for _, folder := range []string{
		"your_facebook_activity/messages/",
		"your_instagram_activity/messages/",
		"messages/",
	} {
		t.Run(folder, func(t *testing.T) {
			testMessageMedia(t, folder)
		})
	}
}

func testMessageMedia(t *testing.T, folder string) {
	t.Helper()

	var (
		photo   = folder + "inbox/rosa_1/photos/1.jpg"
		sticker = folder + "stickers_used/2.png"
	)
	thread := []byte(`{
		"participants": [{"name": "Rosa"}, {"name": "Margaret"}],
		"messages": [
			{"sender_name": "Rosa", "timestamp_ms": 1422784860000, "photos": [{"uri": "` + photo + `"}]},
			{"sender_name": "Rosa", "timestamp_ms": 1422784800000, "sticker": {"uri": "` + sticker + `"}}
		]
	}`)

	pipeline := make(chan *timeline.Graph, 10)
	dirEntry := timeline.DirEntry{
		FSRoot:   "facebook-margaret-2026-12-20-abc.zip",
		Filename: ".",
		FS: fstest.MapFS{
			folder + "inbox/rosa_1/message_1.json": {Data: thread},
			folder + "inbox/rosa_1/.DS_Store":      {Data: []byte("junk")},
			photo:                                  {Data: []byte("photo")},
			sticker:                                {Data: []byte("sticker")},
		},
	}
	params := timeline.ImportParams{
		Pipeline: pipeline,
		Continue: func() error { return nil },
	}
	if err := GetMessages(t.Context(), "facebook", dirEntry, params, NewHTMLReader(dirEntry, params, nil)); err != nil {
		t.Fatal(err)
	}
	close(pipeline)

	contents := make(map[string]string)
	var messages int
	for g := range pipeline {
		if g.Item.Content.Data == nil {
			messages++
			continue
		}
		// who sent it is only known from the message, so this must not say
		if !g.Item.Owner.IsEmpty() {
			t.Errorf("%s has an owner", g.Item.IntermediateLocation)
		}
		file, err := g.Item.Content.Data(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(file)
		file.Close()
		if err != nil {
			t.Fatal(err)
		}
		contents[g.Item.IntermediateLocation] = string(content)
	}
	if messages != 2 {
		t.Errorf("expected 2 messages, got %d", messages)
	}
	if len(contents) != 2 || contents[photo] != "photo" || contents[sticker] != "sticker" {
		t.Errorf("wrong media: %v", contents)
	}
}
