package editor

import "unicode"

// WordCount counts Chinese characters one each, contiguous letters/digits as
// one word, and punctuation as one when countPunct is true. The same rule is
// implemented in web/src/lib/words.ts for live preview.
func WordCount(s string, countPunct bool) int {
	count := 0
	inWord := false
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r):
			inWord = false
			count++
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if !inWord {
				count++
				inWord = true
			}
		case unicode.IsSpace(r):
			inWord = false
		case unicode.IsPunct(r) || unicode.IsSymbol(r):
			inWord = false
			if countPunct {
				count++
			}
		default:
			inWord = false
		}
	}
	return count
}
