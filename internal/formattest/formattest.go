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

// Package formattest checks that data sources can import every known layout of an export.
//
// Services change the layout of their exports over the years, and people import them long
// after they were made, so support for a layout must never be lost. For each one there is a
// sample in the testdata/formats folder of the data source, which looks like this:
//
//	testdata/formats/2021-05/
//	    about.json     what to import and how; see Sample
//	    expected.txt   what importing it results in
//	    export/        the export
//
// To add a layout, add a folder with an about.json and an export, and run the tests of the
// data source with UPDATE_FORMATS=1 to write expected.txt. Then read it, to see that it's right.
// If expected.txt changes for a layout that was there already, something may have broken.
package formattest

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/timelinize/timelinize/timeline"
	"go.uber.org/zap"
)

// Sample is the content of about.json.
type Sample struct {
	// Where the sample came from, and what's special about its layout.
	About string `json:"about"`

	// The folders or files to import, relative to the export folder. As archives would
	// make changes hard to review, they are folders with the name of the archive.
	Import []string `json:"import"`

	// The options for the data source.
	Options json.RawMessage `json:"options,omitempty"`
}

const formatsFolder = "testdata/formats"

// Run imports all the samples of the data source with this name, which
// must be in the package that is being tested.
func Run(t *testing.T, dataSourceName string) {
	t.Helper()

	var ds *timeline.DataSource
	for _, candidate := range timeline.AllDataSources() {
		if candidate.Name == dataSourceName {
			ds = &candidate
		}
	}
	if ds == nil {
		t.Fatalf("no data source is named %q", dataSourceName)
	}

	samples, err := os.ReadDir(formatsFolder)
	if err != nil {
		t.Fatal(err)
	}
	if len(samples) == 0 {
		t.Fatal("there are no samples")
	}
	for _, sample := range samples {
		t.Run(sample.Name(), func(t *testing.T) {
			runSample(t, *ds, filepath.Join(formatsFolder, sample.Name()))
		})
	}
}

func runSample(t *testing.T, ds timeline.DataSource, folder string) {
	t.Helper()

	about, err := os.ReadFile(filepath.Join(folder, "about.json"))
	if err != nil {
		t.Fatal(err)
	}
	var sample Sample
	if err := json.Unmarshal(about, &sample); err != nil {
		t.Fatal(err)
	}

	var actual strings.Builder
	for _, name := range sample.Import {
		fmt.Fprintf(&actual, "== %s\n\n", name)
		importSample(t, ds, filepath.Join(folder, "export"), name, sample.Options, &actual)
	}

	expectedFile := filepath.Join(folder, "expected.txt")
	if os.Getenv("UPDATE_FORMATS") != "" {
		const perm = 0o644
		if err := os.WriteFile(expectedFile, []byte(actual.String()), perm); err != nil {
			t.Fatal(err)
		}
		return
	}
	expected, err := os.ReadFile(expectedFile)
	if err != nil {
		t.Fatal(err)
	}
	compare(t, strings.ReplaceAll(string(expected), "\r\n", "\n"), actual.String())
}

func compare(t *testing.T, expected, actual string) {
	t.Helper()
	if expected == actual {
		return
	}
	expectedLines, actualLines := strings.Split(expected, "\n"), strings.Split(actual, "\n")
	for _, line := range expectedLines {
		if !slices.Contains(actualLines, line) {
			t.Errorf("no longer imported: %s", line)
		}
	}
	for _, line := range actualLines {
		if !slices.Contains(expectedLines, line) {
			t.Errorf("not expected: %s", line)
		}
	}
	if !t.Failed() {
		t.Errorf("the same lines, but not as often or in another order; expected:\n%s\ngot:\n%s", expected, actual)
	}
}

func importSample(t *testing.T, ds timeline.DataSource, root, name string, options json.RawMessage, out io.Writer) {
	t.Helper()

	// like in a real import, the file system is rooted at the
	// input if it's a folder, or else at the folder it is in
	fullPath := filepath.Join(root, filepath.FromSlash(name))
	info, err := os.Stat(fullPath)
	if err != nil {
		t.Fatal(err)
	}
	dirEntry := timeline.DirEntry{
		DirEntry: fs.FileInfoToDirEntry(info),
		FS:       os.DirFS(fullPath),
		FSRoot:   filepath.FromSlash(name),
		Filename: ".",
	}
	if !info.IsDir() {
		dirEntry.FS = os.DirFS(filepath.Dir(fullPath))
		dirEntry.FSRoot = filepath.Dir(dirEntry.FSRoot)
		dirEntry.Filename = info.Name()
	}

	recognition, err := ds.NewFileImporter().Recognize(t.Context(), dirEntry, timeline.RecognizeParams{})
	if err != nil {
		t.Fatal(err)
	}
	if recognition.Confidence == 0 {
		fmt.Fprintf(out, "not recognized\n%s\n\n", recognition.Notice)
		return
	}

	dsOpt, err := ds.UnmarshalOptions(options)
	if err != nil {
		t.Fatal(err)
	}

	pipeline := make(chan *timeline.Graph)
	done := make(chan []string)
	go func() {
		var graphs []string
		for g := range pipeline {
			graphs = append(graphs, describeGraph(t, g))
		}
		done <- graphs
	}()

	report := new(timeline.ImportReport)
	report.SetSource(dirEntry)
	owner := timeline.Entity{ID: 1, Name: "Owner of the timeline"}
	ctx := context.WithValue(t.Context(), timeline.RepoOwnerCtxKey, owner)
	err = ds.NewFileImporter().FileImport(ctx, dirEntry, timeline.ImportParams{
		Pipeline:          pipeline,
		Log:               zap.NewNop(),
		Continue:          func() error { return nil },
		Report:            report,
		DataSourceOptions: dsOpt,
	})
	close(pipeline)
	graphs := <-done
	if err != nil {
		t.Fatalf("importing %s: %v", name, err)
	}

	slices.Sort(graphs) // some data sources work concurrently
	for _, graph := range graphs {
		fmt.Fprintln(out, graph)
	}
	if summary := report.String(); summary != "" {
		fmt.Fprintf(out, "REPORT: %s\n\n", summary)
	}
}

// describeGraph writes a graph as one line for the root node and one for each edge.
func describeGraph(t *testing.T, g *timeline.Graph) string {
	t.Helper()
	if g == nil {
		t.Error("the data source sent an empty graph")
		return ""
	}
	var sb strings.Builder
	sb.WriteString(describeNode(t, g))
	sb.WriteString("\n")
	for _, edge := range g.Edges {
		node, direction := edge.To, "->"
		if node == nil {
			node, direction = edge.From, "<-"
		}
		fmt.Fprintf(&sb, "    %s %s", direction, edge.Label)
		if edge.Value != nil && edge.Value != "" {
			fmt.Fprintf(&sb, " %v", edge.Value)
		}
		fmt.Fprintf(&sb, ": %s\n", describeNode(t, node))
	}
	return sb.String()
}

func describeNode(t *testing.T, g *timeline.Graph) string {
	t.Helper()
	if g.Entity != nil {
		return describeEntity(*g.Entity)
	}
	if g.Item == nil {
		t.Error("the data source sent an empty node")
		return ""
	}

	it := g.Item
	parts := []string{it.Classification.Name}
	if it.Classification.Name == "" {
		parts[0] = "item"
	}
	if !it.Timestamp.IsZero() {
		parts = append(parts, it.Timestamp.UTC().Format(time.DateTime))
	}
	if it.Content.Data != nil {
		parts = append(parts, describeData(t, it))
	} else if it.Content.Filename != "" {
		parts = append(parts, "file "+it.Content.Filename+" (not here)")
	}
	if it.IntermediateLocation != "" {
		parts = append(parts, "at "+it.IntermediateLocation)
	}
	if it.Location.Latitude != nil && it.Location.Longitude != nil {
		parts = append(parts, fmt.Sprintf("location %g,%g", *it.Location.Latitude, *it.Location.Longitude))
	}
	if !it.Owner.IsEmpty() {
		parts = append(parts, "by "+describeEntity(it.Owner))
	}
	var meta []string
	for key, value := range it.Metadata {
		if text := fmt.Sprint(value); value != nil && text != "" && text != "0" {
			meta = append(meta, fmt.Sprintf("%s=%q", key, text))
		}
	}
	if len(meta) > 0 {
		slices.Sort(meta)
		parts = append(parts, strings.Join(meta, " "))
	}
	return strings.Join(parts, " | ")
}

func describeData(t *testing.T, it *timeline.Item) string {
	t.Helper()
	reader, err := it.Content.Data(context.WithoutCancel(t.Context()))
	if err != nil {
		t.Errorf("opening the data of an item: %v", err)
		return "unreadable"
	}
	defer reader.Close()
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Errorf("reading the data of an item: %v", err)
	}
	if it.Content.Filename == "" && path.Ext(it.IntermediateLocation) != ".jpg" {
		return fmt.Sprintf("%q", data)
	}
	return fmt.Sprintf("file %s of %d bytes", it.Content.Filename, len(data))
}

func describeEntity(e timeline.Entity) string {
	var attributes []string
	for _, attr := range e.Attributes {
		value := attr.Value
		if ts, ok := value.(time.Time); ok {
			value = ts.Format(time.DateOnly)
		}
		if value != nil && value != "" {
			attributes = append(attributes, fmt.Sprintf("%s=%v", attr.Name, value))
		}
	}
	if e.ID > 0 {
		attributes = append(attributes, fmt.Sprintf("entity %d", e.ID))
	}
	return fmt.Sprintf("%s (%s)", e.Name, strings.Join(attributes, ", "))
}
