package anonymize

import (
	_ "embed"
	"strings"
	"unicode"
)

//go:embed vocabulary.txt
var vocabularyFile string

var vocabulary = func() map[string]struct{} {
	words := make(map[string]struct{})
	for line := range strings.Lines(vocabularyFile) {
		if strings.HasPrefix(line, "#") {
			continue
		}
		for _, w := range strings.Fields(line) {
			words[w] = struct{}{}
		}
	}
	return words
}()

// Made-up names and filler. The filler is Latin so that nobody mistakes it for something a person wrote.
var (
	firstNames = strings.Fields(`Ada Agnes Alma Amos Anton Astrid Basil Beatrix Bruno Carla Cedric Celia Clive Cora Cyrus Dahlia
		Desmond Dora Edgar Edith Elmer Elsie Enid Ezra Fern Flora Floyd Freda Gideon Gilda Greta Gus Hattie Hazel Hector Hilda
		Homer Ida Inga Ira Irma Ivor Jasper Jonas Juno Kirby Lars Leona Linus Lionel Lola Mabel Magnus Marcel Mavis Mina Moses
		Myra Nell Nora Olive Omar Opal Orson Oscar Otis Pearl Percy Petra Phoebe Quincy Ralph Ramona Roscoe Rufus Selma Silas
		Stella Tessa Theo Thora Ulric Una Vera Vernon Viola Wanda Wilbur Willa Winston Yvette Zelda`)
	lastNames = strings.Fields(`Abernathy Ashdown Barlow Bellamy Birchall Blackwood Bramley Briarton Calloway Carrow Chisholm
		Cobbold Crandall Danvers Dunmore Eastwick Fairbourne Farraday Fenwick Finchley Gladwell Greystone Hallowell Harcourt
		Hartigan Hawksworth Holloway Huxtable Inglewood Jessop Kettering Kingsley Lockhart Lovelace Mayfair Merriweather
		Montrose Nettleton Northcott Oakhurst Ollerton Pemberton Penhaligon Pickering Quimby Radcliffe Ravenscroft Rutherford
		Saltmarsh Sedgwick Silverton Stanhope Tattersall Thackeray Thistlewood Tillingham Underhill Vanterpool Wainwright
		Wetherby Whitlock Winterbourne Woolridge Yardley Zimmer`)
	accentedNames = strings.Fields(`Zoë Renée Inés Björn Chloë Núria Søren Élodie Tomáš Jürgen Maëlle Łucja`)
	filler        = strings.Fields(`lorem ipsum dolor sit amet consectetur adipiscing elit sed eiusmod tempor incididunt ut labore et
		dolore magna aliqua enim minim veniam quis nostrud exercitation ullamco laboris nisi aliquip ex ea commodo consequat duis
		aute irure in reprehenderit voluptate velit esse cillum eu fugiat nulla pariatur excepteur sint occaecat cupidatat non
		proident sunt culpa qui officia deserunt mollit anim id est laborum`)
	accentedFiller = strings.Fields(`dolór ámet élit magñá velït pàriatur nüllà`)
	emoji          = []rune("😀🌻🎂🏡👍🎉🐶🌈")
)

// otherScripts gives a few common letters of scripts that aren't Latin, so that a replacement stays in its script.
var otherScripts = []struct {
	table   *unicode.RangeTable
	letters []rune
}{
	{unicode.Han, []rune("山水日月木火土天地花")}, //nolint:gosmopolitan // meant for text in this script
	{unicode.Hiragana, []rune("あいうえおかきくけこ")},
	{unicode.Katakana, []rune("アイウエオカキクケコ")},
	{unicode.Hangul, []rune("가나다라마바사아자차")},
	{unicode.Cyrillic, []rune("абвгдежиклмн")},
	{unicode.Greek, []rune("αβγδεζηθικλμ")},
	{unicode.Arabic, []rune("ابتثجحخدذر")},
	{unicode.Hebrew, []rune("אבגדהוזחטי")},
	{unicode.Devanagari, []rune("कखगघचछजझ")},
	{unicode.Thai, []rune("กขคฆงจฉช")},
}

const (
	maxKeptDigits    = 3  // longer numbers may be IDs, phone numbers or dates
	maxKeptPhraseLen = 90 // nothing that is part of an export's structure is longer
)

// splitWords splits at anything that isn't a letter or digit, between letters and digits,
// and at capitals, so "photoTakenTime", "photo_taken_time" and "Photo taken time" come out the same.
func splitWords(s string) []string {
	var words []string
	runes := []rune(s)
	start := 0
	flush := func(end int) {
		if end > start {
			words = append(words, strings.ToLower(string(runes[start:end])))
		}
	}
	for i, r := range runes {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush(i)
			start = i + 1
			continue
		}
		if i == start {
			continue
		}
		prev := runes[i-1]
		nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
		if unicode.IsDigit(prev) != unicode.IsDigit(r) ||
			(unicode.IsUpper(r) && (unicode.IsLower(prev) || nextLower)) {
			flush(i)
			start = i
		}
	}
	flush(len(runes))
	return words
}

// structural reports whether every word of s is part of how exports are built.
// It is what decides whether a key, label or file name may be kept.
func (m *Anonymizer) structural(s string) bool {
	if _, ok := m.approved[s]; ok {
		return true
	}
	if len(s) > maxKeptPhraseLen {
		return false
	}
	// "you're" and "you've" are in Facebook's own file names
	s = strings.NewReplacer("you're", "you are", "You're", "you are", "you've", "you have", "You've", "you have").Replace(s)
	words := splitWords(s)
	if len(words) == 0 {
		return isASCII(s)
	}
	for _, w := range words {
		if w[0] >= '0' && w[0] <= '9' {
			if len(w) > maxKeptDigits {
				return false
			}
			continue
		}
		if !inVocabulary(w) {
			return false
		}
	}
	return true
}

func inVocabulary(w string) bool {
	for _, single := range []string{w, strings.TrimSuffix(w, "s"), strings.TrimSuffix(w, "es"), strings.TrimSuffix(w, "ies") + "y"} {
		if _, ok := vocabulary[single]; ok {
			return true
		}
	}
	return false
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= 0x80 { //nolint:mnd
			return false
		}
	}
	return true
}
