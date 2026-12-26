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
	"strings"
	"testing"
	"testing/fstest"
)

func TestDecodeRecords(t *testing.T) {
	type record struct {
		URI string `json:"uri"`
		N   int    `json:"n"`
	}
	for _, test := range []struct {
		name    string
		input   string
		expect  []record
		damaged int
		err     error
	}{
		{name: "list", input: `[{"uri":"a"},{"uri":"b"}]`, expect: []record{{URI: "a"}, {URI: "b"}}},
		{name: "empty list", input: `[]`},
		{name: "empty object", input: `{}`},
		{name: "list in object", input: `{"videos_v3":[{"uri":"a"}]}`, expect: []record{{URI: "a"}}},
		{name: "empty list in object", input: `{"videos_v3":[]}`},
		{name: "single record", input: `{"uri":"a"}`, expect: []record{{URI: "a"}}},
		{name: "single record in object", input: `{"videos_v3":{"uri":"a"}}`, expect: []record{{URI: "a"}}},
		{name: "wrong type in a field", input: `[{"uri":"a","n":"x"},{"uri":"b"}]`, expect: []record{{URI: "a"}, {URI: "b"}}, damaged: 1},
		{name: "wrong type of record", input: `["x",{"uri":"b"}]`, expect: []record{{URI: "b"}}, damaged: 1},
		{name: "no records", input: `{"title":"x"}`, err: ErrUnknownLayout},
		{name: "not a list or object", input: `"x"`, err: ErrUnknownLayout},
	} {
		t.Run(test.name, func(t *testing.T) {
			actual, damaged, err := DecodeRecords[record]([]byte(test.input), "uri")
			if !errors.Is(err, test.err) {
				t.Fatalf("expected error %v, got %v", test.err, err)
			}
			if damaged != test.damaged {
				t.Errorf("expected %d damaged records, got %d", test.damaged, damaged)
			}
			if len(actual) != len(test.expect) {
				t.Fatalf("expected %+v, got %+v", test.expect, actual)
			}
			for i := range actual {
				if actual[i] != test.expect[i] {
					t.Errorf("expected %+v, got %+v", test.expect[i], actual[i])
				}
			}
		})
	}

	if _, _, err := DecodeRecords[record]([]byte(`[{"uri":"a"`), "uri"); err == nil || errors.Is(err, ErrUnknownLayout) {
		t.Errorf("expected a syntax error for a truncated file, got %v", err)
	}
}

func TestImportReport(t *testing.T) {
	var none *ImportReport
	none.Problem("a.json", "x") // must not panic
	none.MarkRead("a.json")
	if none.String() != "" {
		t.Error("expected a nil report to be empty")
	}

	export := DirEntry{
		FS: fstest.MapFS{
			"posts/read.json":     {},
			"posts/unread.json":   {},
			"friends/a.json":      {},
			"friends/b.json":      {},
			"settings/c.json":     {},
			"__MACOSX/friends/a":  {},
			"friends/.DS_Store":   {},
			".hidden/friends.txt": {},
		},
		FSRoot:   "my-export",
		Filename: ".",
	}

	report := new(ImportReport)
	report.SetSource(export)
	report.Expect("photo 1")
	report.Expect("photo 2")
	report.Found("photo 2")
	report.Found("photo 3")
	report.Expect("photo 3")
	report.Problem("posts/read.json", "it's damaged")
	report.Problem("posts/read.json", "it's damaged")
	report.MarkRead("posts/read.json")
	err := report.AddUnread(export, func(fpath string) string {
		switch folder, _, _ := strings.Cut(fpath, "/"); folder {
		case "settings":
			return ""
		default:
			return folder
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	const expect = "Some of this could not be read, so keep the original export:\n" +
		"• posts/read.json in my-export: it's damaged (2 times)\n" +
		"• my-export: a photo or video that it mentions isn't there; if the export has more parts, import those too\n\n" +
		"Not brought in from my-export, because this app doesn't read it yet: friends (2 files), posts (1 file)."
	if actual := report.String(); actual != expect {
		t.Errorf("expected:\n%s\ngot:\n%s", expect, actual)
	}

	// an interrupted import continues with the same report
	encoded, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}
	decoded := new(ImportReport)
	if err := json.Unmarshal(encoded, decoded); err != nil {
		t.Fatal(err)
	}
	if actual := decoded.String(); actual != expect {
		t.Errorf("after decoding, expected:\n%s\ngot:\n%s", expect, actual)
	}
}
