package lang

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxTitle is the longest title an agent files, in runes.
const MaxTitle = 80

var (
	ErrMixedWord  = errors.New("a word mixes Latin and Cyrillic letters")
	ErrApostrophe = errors.New("a Latin word has a Cyrillic ending after an apostrophe")
	ErrTitleLong  = errors.New("title is too long")
	ErrNoScript   = errors.New("title has no letter of the user's language")
)

// glued is a Latin word with an apostrophe and a Cyrillic ending.
var glued = regexp.MustCompile(`\p{Latin}+['’]\p{Cyrillic}+`)

// CheckText refuses a Latin word with an apostrophe and a Cyrillic ending (`coder'у`) and a word that mixes Latin and
// Cyrillic letters (`неcommitted`); a Latin word standing apart passes.
func CheckText(s string) error {
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) }) {
		if mixed(w) {
			return fmt.Errorf("%w: %q; write it in one language and keep the ending apart (`у coder`)", ErrMixedWord, w)
		}
	}

	if w := glued.FindString(s); w != "" {
		return fmt.Errorf("%w: %q; rephrase so the Latin word stands apart (`у coder`)", ErrApostrophe, w)
	}

	return nil
}

func mixed(w string) bool {
	var latin, cyrillic bool

	for _, r := range w {
		latin = latin || unicode.Is(unicode.Latin, r)
		cyrillic = cyrillic || unicode.Is(unicode.Cyrillic, r)
	}

	return latin && cyrillic
}

// CheckTitle runs CheckText, refuses a title over MaxTitle runes and, when user is a language whose script is known,
// a title with no letter of that script; an empty or English user skips the script rule.
func CheckTitle(s, user string) error {
	if err := CheckText(s); err != nil {
		return err
	}

	if n := utf8.RuneCountInString(s); n > MaxTitle {
		return fmt.Errorf("%w: %d characters, over %d; shorten it", ErrTitleLong, n, MaxTitle)
	}

	script := scriptOf(user)
	if script == nil {
		return nil
	}

	if strings.IndexFunc(s, func(r rune) bool { return unicode.Is(script, r) }) < 0 {
		return fmt.Errorf("%w: write it in %s", ErrNoScript, strings.TrimSpace(user))
	}

	return nil
}

// scriptOf is the script the user's language is written in, nil for English and unknown languages.
func scriptOf(user string) *unicode.RangeTable {
	switch strings.ToLower(strings.TrimSpace(user)) {
	case "russian", "ukrainian", "belarusian", "bulgarian":
		return unicode.Cyrillic
	}

	return nil
}
