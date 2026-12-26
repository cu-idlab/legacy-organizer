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

package personalfolder

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// wallClock is the zone of dates that people wrote down. A year on a folder isn't in any time zone,
// and it has to stay the same year when the archive is opened on a computer somewhere else, so
// it can't be time.Local. It isn't time.UTC either, because the processor converts that to the
// zone of the item's coordinates, if it has any, which could move it to another day.
var wallClock = time.FixedZone("", 0)

// writtenDate is a date found in the name of a file or a folder.
type writtenDate struct {
	start time.Time
	end   time.Time // the first moment after it; same as start if the exact time is known
	name  string    // the name it was found in
	file  bool      // if that is the name of the file, not a folder
}

func (d writtenDate) isZero() bool { return d.start.IsZero() }

// contains returns true if other is somewhere within d.
func (d writtenDate) contains(other writtenDate) bool {
	return !other.start.Before(d.start) && !other.end.After(d.end)
}

func (d writtenDate) length() time.Duration { return d.end.Sub(d.start) }

const (
	yearPattern  = `((?:18|19|20)\d\d)`
	monthPattern = `(jan(?:uary)?|feb(?:ruary)?|mar(?:ch)?|apr(?:il)?|may|june?|july?|aug(?:ust)?|sept?(?:ember)?|oct(?:ober)?|nov(?:ember)?|dec(?:ember)?)`
	dayPattern   = `(\d\d?)(?:st|nd|rd|th)?`
)

// All names are lowercase when they are matched to these. In those that
// have words, everything that separates words has been made a space.
var (
	reDateTime   = regexp.MustCompile(`(?:^|\D)` + yearPattern + `[-_. ]?(\d\d)[-_. ]?(\d\d)(?:[-_. t]| at )+(\d\d)[-_.:]?(\d\d)[-_.:]?(\d\d)(?:\D|$)`)
	reYearFirst  = regexp.MustCompile(`(?:^|\D)` + yearPattern + `(?:(\d\d)(\d\d)|[-_. ](\d\d?)[-_. ](\d\d?))(?:\D|$)`)
	reYearLast   = regexp.MustCompile(`(?:^|\D)(\d\d?)[-_. ](\d\d?)[-_. ]` + yearPattern + `(?:\D|$)`)
	reMonthDay   = regexp.MustCompile(`\b` + monthPattern + ` ` + dayPattern + `,? ` + yearPattern + `\b`)
	reDayMonth   = regexp.MustCompile(`\b` + dayPattern + ` (?:of )?` + monthPattern + `,? ` + yearPattern + `\b`)
	reMonthYear  = regexp.MustCompile(`\b` + monthPattern + `,? ` + yearPattern + `\b`)
	reYearMonth  = regexp.MustCompile(`\b` + yearPattern + ` (?:\d\d? )?` + monthPattern + `\b(?: ` + dayPattern + `\b)?`)
	reMonthNum   = regexp.MustCompile(`(?:^|\D)` + yearPattern + `[-_.](\d\d)(?:\D|$)`)
	reYearRange  = regexp.MustCompile(`(?:^|\D)` + yearPattern + ` ?(?:-|–|—|to) ?((?:18|19|20)?\d\d)(?:\D|$)`)
	reDecade     = regexp.MustCompile(`(?:^|\D)((?:18|19|20)\d0) ?['’]?s\b`)
	reYear       = regexp.MustCompile(`(?:^|[^0-9a-z])` + yearPattern + `(?:[^0-9a-z]|$)`)
	reYearFolder = regexp.MustCompile(`^` + yearPattern + `$`)
	reMonthName  = regexp.MustCompile(`^(?:\d\d? ?)?` + monthPattern + `\b`)
	reTwoDigits  = regexp.MustCompile(`^\d\d$`)
	reOnlyDigits = regexp.MustCompile(`^\d+$`)

	// what comes before a number that is not the year of what's in the file
	reNotYearBefore = regexp.MustCompile(`(?:\b(?:class of|since|est|established|born|b)|(?:^|[^a-z])(?:img|dsc|dscn|dscf|pict|mvi|mov|vid|scan|image|file|page|no|number|box|lot|unit|apt|po))[-_ .#]*$`)
	// what comes after one, as in "1950 North Elm Street"
	reNotYearAfter = regexp.MustCompile(`^ (?:(?:n|s|e|w|north|south|east|west)\.? )?[a-z0-9]+ (?:street|st|avenue|ave|road|rd|lane|ln|drive|dr|boulevard|blvd|court|ct|place|pl|circle|cir|way)\b`)

	wordSeparators = strings.NewReplacer("_", " ", "-", " ", ".", " ")
)

// dateFromPath looks for a date in the name of a file and of the folders it is in, given
// as a path with forward slashes. If there are several, it uses the one closest to the file,
// unless one further away is more precise and agrees with it.
//
// It would rather not find one than guess: a file with a wrong date is harder
// to notice, and does more harm, than one which is listed as having no date.
func dateFromPath(fpath string, now time.Time) writtenDate {
	parts := strings.Split(fpath, "/")
	folders, filename := parts[:len(parts)-1], parts[len(parts)-1]
	stem := strings.TrimSuffix(filename, path.Ext(filename))

	var best writtenDate
	consider := func(d writtenDate) {
		if d.isZero() || d.start.After(now.AddDate(0, 0, 1)) {
			return
		}
		if best.isZero() || (best.contains(d) && d.length() < best.length()) {
			best = d
		}
	}

	fromFile := dateFromName(stem, true)
	fromFile.name, fromFile.file = filename, true
	numbered := reOnlyDigits.MatchString(stem) && len(stem) == len("2006")
	if !numbered {
		consider(fromFile)
	}
	for i, folder := range slices.Backward(folders) {
		d := dateFromName(folder, false)
		if reYearFolder.MatchString(strings.TrimSpace(folder)) {
			d = dateFromFolderTree(d, folders[i+1:])
		}
		d.name = folder
		consider(d)
	}
	// a file named "1987" is more likely to be the 1,987th than from
	// 1987, if the folder it is in says that it's from another time
	if numbered && best.isZero() {
		consider(fromFile)
	}
	return best
}

// dateFromFolderTree makes the date of a folder that is named for a year
// more precise if the ones in it are for months and days, like 1962/07/04.
func dateFromFolderTree(year writtenDate, below []string) writtenDate {
	if year.isZero() || len(below) == 0 {
		return year
	}
	name := strings.TrimSpace(strings.ToLower(below[0]))
	var month int
	if reTwoDigits.MatchString(name) {
		month = atoi(name)
	} else if match := reMonthName.FindStringSubmatch(wordSeparators.Replace(name)); match != nil {
		month = monthNumber(match[1])
	}
	d := makeDate(year.start.Year(), month, 0)
	if d.isZero() {
		return year
	}
	if len(below) > 1 && reTwoDigits.MatchString(below[1]) {
		if day := makeDate(year.start.Year(), month, atoi(below[1])); !day.isZero() {
			return day
		}
	}
	return d
}

// dateFromName returns the most precise date in a name.
func dateFromName(name string, isFile bool) writtenDate {
	name = strings.ToLower(name)

	if m := reDateTime.FindStringSubmatch(name); m != nil {
		day := makeDate(atoi(m[1]), atoi(m[2]), atoi(m[3]))
		hour, minute, sec := atoi(m[4]), atoi(m[5]), atoi(m[6])
		if !day.isZero() && hour < 24 && minute < 60 && sec < 60 {
			ts := day.start.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute + time.Duration(sec)*time.Second)
			return writtenDate{start: ts, end: ts}
		}
	}
	if m := reYearFirst.FindStringSubmatch(name); m != nil {
		if d := makeDate(atoi(m[1]), atoi(m[2]+m[4]), atoi(m[3]+m[5])); !d.isZero() && atoi(m[3]+m[5]) > 0 {
			return d
		}
	}
	if m := reYearLast.FindStringSubmatch(name); m != nil {
		a, b, year := atoi(m[1]), atoi(m[2]), atoi(m[3])
		month, day := a, b
		if a > int(time.December) {
			month, day = b, a
		}
		if d := makeDate(year, month, day); !d.isZero() && day > 0 {
			if day <= int(time.December) && a != b {
				// 3-4-1962 is March 4 to some, and April 3 to others
				return makeDate(year, 0, 0)
			}
			return d
		}
	}

	words := strings.Join(strings.Fields(wordSeparators.Replace(name)), " ")
	if m := reMonthDay.FindStringSubmatch(words); m != nil {
		if d := makeDate(atoi(m[3]), monthNumber(m[1]), atoi(m[2])); !d.isZero() {
			return d
		}
	}
	if m := reDayMonth.FindStringSubmatch(words); m != nil {
		if d := makeDate(atoi(m[3]), monthNumber(m[2]), atoi(m[1])); !d.isZero() {
			return d
		}
	}
	if m := reMonthYear.FindStringSubmatch(words); m != nil {
		return makeDate(atoi(m[2]), monthNumber(m[1]), 0)
	}
	if m := reYearMonth.FindStringSubmatch(words); m != nil {
		if d := makeDate(atoi(m[1]), monthNumber(m[2]), atoi(m[3])); !d.isZero() {
			return d
		}
		return makeDate(atoi(m[1]), monthNumber(m[2]), 0)
	}
	if m := reMonthNum.FindStringSubmatch(name); m != nil && !isFile { // the second number of a file is often a counter
		if d := makeDate(atoi(m[1]), atoi(m[2]), 0); !d.isZero() {
			return d
		}
	}
	if m := reYearRange.FindStringSubmatch(name); m != nil {
		from, to := atoi(m[1]), atoi(m[2])
		const century = 100
		if to < century && to > 12 { // up to 12, it is a month or a counter
			to += from / century * century
		}
		if to > from {
			return writtenDate{start: yearStart(from), end: yearStart(to + 1)}
		}
	}
	if m := reDecade.FindStringSubmatch(name); m != nil {
		const decade = 10
		return writtenDate{start: yearStart(atoi(m[1])), end: yearStart(atoi(m[1]) + decade)}
	}
	return yearFromName(name)
}

// yearFromName returns the year in a name. If there
// are several, it returns the time from the first to the last.
func yearFromName(name string) writtenDate {
	var first, last int
	for rest := name; ; {
		pos := reYear.FindStringSubmatchIndex(rest)
		if pos == nil {
			break
		}
		start, end := pos[2], pos[3]
		if !reNotYearBefore.MatchString(rest[:start]) && !reNotYearAfter.MatchString(wordSeparators.Replace(rest[end:])) {
			year := atoi(rest[start:end])
			if first == 0 || year < first {
				first = year
			}
			last = max(last, year)
		}
		rest = rest[end:]
	}
	if first == 0 {
		return writtenDate{}
	}
	return writtenDate{start: yearStart(first), end: yearStart(last + 1)}
}

// makeDate returns a day, or a month if day is 0, or a year if month is 0
// too. If there is no such day, it returns the zero value.
func makeDate(year, month, day int) writtenDate {
	switch {
	case month == 0 && day == 0:
		return writtenDate{start: yearStart(year), end: yearStart(year + 1)}
	case month < 1 || month > 12:
		return writtenDate{}
	case day == 0:
		start := time.Date(year, time.Month(month), 1, 0, 0, 0, 0, wallClock)
		return writtenDate{start: start, end: start.AddDate(0, 1, 0)}
	}
	start := time.Date(year, time.Month(month), day, 0, 0, 0, 0, wallClock)
	if start.Day() != day { // such as February 30
		return writtenDate{}
	}
	return writtenDate{start: start, end: start.AddDate(0, 0, 1)}
}

func yearStart(year int) time.Time {
	return time.Date(year, time.January, 1, 0, 0, 0, 0, wallClock)
}

// monthNumber returns the number of a month that was matched by monthPattern.
func monthNumber(name string) int {
	const abbreviated = 3
	for month := time.January; month <= time.December; month++ {
		if strings.HasPrefix(strings.ToLower(month.String()), name[:abbreviated]) {
			return int(month)
		}
	}
	return 0
}

// atoi is for strings that a pattern has already found to be digits, or empty.
func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}
