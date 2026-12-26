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
	"io"
	"slices"
	"strings"
	"time"

	"github.com/timelinize/timelinize/datasources/facebook"
	"github.com/timelinize/timelinize/timeline"
)

type instaPost struct {
	Media []instaMedia `json:"media"`

	// The title and timestamp here are usually for posts with multiple media.
	// In lists of only media, like stories, each entry is the media itself.
	instaMedia
}

// allText returns a concatenation of all the titles in the post.
func (p instaPost) allText() string {
	var texts []string
	add := func(title string) {
		if text := facebook.FixString(title); text != "" && !slices.Contains(texts, text) {
			texts = append(texts, text)
		}
	}
	add(p.Title)
	for _, m := range p.Media {
		add(m.Title)
	}
	return strings.Join(texts, "\n\n")
}

// timestamp returns the timestamp of the post, or if not set,
// the timestamp of the first media item.
func (p instaPost) timestamp() time.Time {
	if p.CreationTimestamp == 0 && len(p.Media) > 0 {
		return unixTime(p.Media[0].CreationTimestamp)
	}
	return unixTime(p.CreationTimestamp)
}

type instaMedia struct {
	URI               string         `json:"uri"`
	CreationTimestamp int64          `json:"creation_timestamp"`
	MediaMetadata     instaMediaMeta `json:"media_metadata"`
	Title             string         `json:"title"`
}

func (m instaMedia) location() timeline.Location {
	for _, exif := range slices.Concat(m.MediaMetadata.PhotoMetadata.ExifData, m.MediaMetadata.VideoMetadata.ExifData) {
		if exif.Latitude != 0 || exif.Longitude != 0 {
			return timeline.Location{Latitude: &exif.Latitude, Longitude: &exif.Longitude}
		}
	}
	return timeline.Location{}
}

type instaMediaMeta struct {
	PhotoMetadata instaPhotoAndVideoMeta `json:"photo_metadata"`
	VideoMetadata instaPhotoAndVideoMeta `json:"video_metadata"`
}

type instaPhotoAndVideoMeta struct {
	ExifData []instaExifData `json:"exif_data"`
}

type instaExifData struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
}

type instaProfile struct {
	MediaMapData  map[string]instaMedia       `json:"media_map_data"`
	StringMapData map[string]instaProfileData `json:"string_map_data"`
}

type instaProfileData struct {
	Value string `json:"value"`
}

// owner returns the owner of the account, and false if the username isn't known.
func (p instaProfile) owner(d timeline.DirEntry) (timeline.Entity, bool) {
	value := func(label string) string {
		for key, data := range p.StringMapData {
			if strings.EqualFold(key, label) {
				return facebook.FixString(data.Value)
			}
		}
		return ""
	}
	var pictureURI string
	for _, picture := range p.MediaMapData { // the only one is "Profile Photo"
		pictureURI = picture.URI
	}
	username := value("Username")
	return newOwner(d, profile{
		Name:        value("Name"),
		Username:    username,
		Gender:      value("Gender"),
		PhoneNumber: value("Phone Number"),
		Email:       value("Email"),
		Biography:   value("Bio"),
		Website:     value("Website"),
		DateOfBirth: value("Date of birth"),
	}, pictureURI), username != ""
}

// profile has the same information about the owner in every layout; the tags
// are for the profile.json of flat exports.
type profile struct {
	Name        string `json:"name"`
	Username    string `json:"username"`
	Gender      string `json:"gender"`
	PhoneNumber string `json:"phone_number"`
	Email       string `json:"email"`
	Biography   string `json:"biography"`
	Website     string `json:"website"`
	DateOfBirth string `json:"date_of_birth"`
}

func newOwner(d timeline.DirEntry, p profile, pictureURI string) timeline.Entity {
	owner := timeline.Entity{
		Name: p.Name,
		Attributes: []timeline.Attribute{
			{
				Name:     "instagram_username",
				Value:    p.Username,
				Identity: true,
			},
			{
				Name:  timeline.AttributeGender,
				Value: p.Gender,
			},
			{
				Name:        timeline.AttributePhoneNumber,
				Value:       p.PhoneNumber,
				Identifying: true,
			},
			{
				Name:        timeline.AttributeEmail,
				Value:       p.Email,
				Identifying: true,
			},
			{
				Name:  "instagram_bio",
				Value: p.Biography,
			},
			{
				Name:  "website",
				Value: p.Website,
			},
		},
	}
	if pictureURI != "" && d.FileExists(pictureURI) {
		owner.NewPicture = func(_ context.Context) (io.ReadCloser, error) {
			return d.Open(pictureURI)
		}
	}
	if p.DateOfBirth != "" && p.DateOfBirth != "1919-01-01" { // for some weird reason their default is 1919??
		bd, err := time.Parse(time.DateOnly, p.DateOfBirth)
		if err == nil {
			owner.Attributes = append(owner.Attributes, timeline.Attribute{
				Name:  "birth_date",
				Value: bd,
			})
		}
	}
	return owner
}
