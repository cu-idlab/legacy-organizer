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
	"strings"

	"github.com/timelinize/timelinize/datasources/facebook"
)

// These functions return the same values for a page as we'd get from its JSON
// file. The pages are read by the facebook package, which has the same kind.

func htmlPosts(page *facebook.HTMLPage) []instaPost {
	posts := make([]instaPost, 0, len(page.Blocks))
	for _, block := range page.Blocks {
		var created int64
		if !block.Time.IsZero() {
			created = block.Time.Unix()
		}
		var post instaPost
		post.Title, post.CreationTimestamp = block.Header, created
		for _, m := range block.Media() {
			media := instaMedia{URI: m.URI, CreationTimestamp: created, Title: block.Header}
			latitude, longitude := m.Coordinates()
			media.MediaMetadata.PhotoMetadata.ExifData = []instaExifData{{Latitude: latitude, Longitude: longitude}}
			post.Media = append(post.Media, media)
		}
		posts = append(posts, post)
	}
	return posts
}

func htmlProfile(page *facebook.HTMLPage) []instaProfile {
	profile := instaProfile{
		MediaMapData:  make(map[string]instaMedia),
		StringMapData: make(map[string]instaProfileData),
	}
	for _, block := range page.Blocks {
		for _, media := range block.Media() {
			profile.MediaMapData["Profile Photo"] = instaMedia{URI: media.URI}
		}
		for _, detail := range block.Details() {
			value := detail.Value
			if strings.EqualFold(detail.Label, "Date of birth") {
				value = facebook.ParseHTMLDate(value)
			}
			profile.StringMapData[detail.Label] = instaProfileData{Value: value}
		}
	}
	return []instaProfile{profile}
}
