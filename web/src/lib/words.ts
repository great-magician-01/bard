const HAN = /\p{Script=Han}/u
const ALNUM = /[\p{L}\p{N}]/u
const PUNCT = /[\p{P}\p{S}]/u
const SPACE = /\s/u

// Mirrors internal/editor/wordcount.go: Han runes count 1 each, contiguous
// letters/digits count as one word, punctuation counts as one when enabled.
export function countWords(text: string, countPunct = true): number {
  let count = 0
  let inWord = false
  for (const ch of text) {
    if (HAN.test(ch)) {
      inWord = false
      count++
    } else if (ALNUM.test(ch)) {
      if (!inWord) {
        count++
        inWord = true
      }
    } else if (SPACE.test(ch)) {
      inWord = false
    } else if (PUNCT.test(ch)) {
      inWord = false
      if (countPunct) count++
    } else {
      inWord = false
    }
  }
  return count
}
