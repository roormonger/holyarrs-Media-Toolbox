package lang

import (
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// The words release names use for the sound's language. Short words that are
// also everyday ones are left out.
var (
	englishTags = words("english eng")
	foreignTags = words(`multi dual french fre fra truefrench vf vff vfq vfi german ger deu deutsch
		italian ita spanish spa esp castellano latino portuguese por japanese jpn jap korean kor
		chinese chi mandarin cantonese russian rus hindi hin tamil telugu polish pol czech cze
		hungarian hun turkish tur thai tha arabic ara hebrew heb dutch swedish swe norwegian nor
		danish dan finnish fin nordic greek romanian ukrainian ukr vietnamese indonesian`)

	// What a title ends at: the picture size, else the year or the episode.
	sizeMark  = regexp.MustCompile(`^(\d{3,4}[pi]|4k|uhd)$`)
	titleMark = regexp.MustCompile(`^((19|20)\d\d|s\d\d(e\d\d+)*)$`)
)

// NamedForeign says whether the name of a video, or else of its folder, gives
// its sound a language and English is not among them.
func NamedForeign(path string) bool {
	base := filepath.Base(path)
	english, foreign := named(strings.TrimSuffix(base, filepath.Ext(base)))
	if !english && !foreign {
		english, foreign = named(filepath.Base(filepath.Dir(path)))
	}
	return foreign && !english
}

// named reads the language words of a name, leaving the title's own words be.
func named(name string) (english, foreign bool) {
	all := strings.FieldsFunc(plain(name), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.IsDigit(r)
	})
	from := 1 // a name with no marks: its first word is still the title's
	for i := len(all) - 1; i >= 0; i-- {
		if titleMark.MatchString(all[i]) {
			from = i + 1
			break
		}
	}
	// A language often comes between the year and the size.
	if from == 1 {
		for i, w := range all {
			if sizeMark.MatchString(w) {
				from = i + 1
				break
			}
		}
	}
	for _, w := range all[min(from, len(all)):] {
		english = english || englishTags[w]
		foreign = foreign || foreignTags[w]
	}
	return english, foreign
}
