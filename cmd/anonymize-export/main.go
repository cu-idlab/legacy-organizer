// Command anonymize-export copies a data export with its structure intact and everything in it replaced.
// It runs on the computer that the export is on, and never uses the network.
package main

import (
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/timelinize/timelinize/internal/anonymize"
)

const usage = `Copies data exports with the same structure and none of the data.

    anonymize-export -out FOLDER EXPORT [EXPORT ...]

An export is a zip file or a folder. Give all parts of one export at once.
The copies go into FOLDER, next to a file named "PRIVATE - words to check.txt".
That file stays with you: it may hold personal words.

`

const reviewFile = "PRIVATE - words to check.txt"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "Stopped:", err)
		os.Exit(1)
	}
}

func run() error {
	out := flag.String("out", "", "the folder for the copies, which must be empty or new")
	keep := flag.String("keep", "", "a copy of the words to check, with the personal ones deleted; what is left is kept")
	flag.Usage = func() {
		fmt.Fprint(flag.CommandLine.Output(), usage)
		flag.PrintDefaults()
	}
	flag.Parse()
	if *out == "" || flag.NArg() == 0 {
		flag.Usage()
		return errors.New("an export and a folder for the copy are needed")
	}

	var approved []string
	if *keep != "" {
		data, err := os.ReadFile(*keep)
		if err != nil {
			return err
		}
		for line := range strings.Lines(string(data)) {
			phrase, _, _ := strings.Cut(strings.TrimRight(line, "\r\n"), "\t")
			if phrase != "" && !strings.HasPrefix(phrase, "#") {
				approved = append(approved, phrase)
			}
		}
	}

	if err := os.MkdirAll(*out, 0o700); err != nil {
		return err
	}
	if entries, err := os.ReadDir(*out); err != nil {
		return err
	} else if len(entries) > 0 {
		return errors.New("the folder for the copies isn't empty")
	}
	m, err := anonymize.New(approved)
	if err != nil {
		return err
	}
	runErr := m.Run(flag.Args(), *out)

	private := "# These words were replaced, but some may be part of how the export is built.\n" +
		"# To keep some: delete every line that is personal, save, and run again with -keep and this file.\n"
	if words := m.Report.Leftover; len(words) > 0 {
		private = "# These words of the original were still in the copy, so it was deleted:\n#   " + strings.Join(words, "\n#   ") + "\n" + private
	}
	private += strings.Join(m.ToReview(), "\n") + "\n"
	if err := os.WriteFile(filepath.Join(*out, reviewFile), []byte(private), 0o600); err != nil {
		return errors.Join(runErr, err)
	}
	if runErr != nil {
		return runErr
	}

	// only counts from here on, so that this can be shown to anyone
	total := 0
	for _, ext := range slices.Sorted(maps.Keys(m.Report.Files)) {
		n := m.Report.Files[ext]
		total += n
		line := fmt.Sprintf("%8d  %s", n, ext)
		if bad := m.Report.Unread[ext]; bad > 0 {
			line += fmt.Sprintf("  (%d couldn't be read, and were replaced by a placeholder)", bad)
		}
		fmt.Println(line)
	}
	fmt.Printf("Copied %d files. Nothing of the original was found when reading the copy back.\n", total)
	fmt.Printf("%d words are listed for you to check in %q.\n", m.Report.Reviews, reviewFile)
	return nil
}
