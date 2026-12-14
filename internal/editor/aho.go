package editor

import (
	"sort"

	"github.com/google/uuid"
)

// MatchEntry is one entity name or alias to highlight.
type MatchEntry struct {
	EntityID uuid.UUID
	Text     string
}

// Match is one non-overlapping occurrence found in text.
type Match struct {
	Start    int // rune offset
	End      int // rune offset (exclusive)
	EntityID uuid.UUID
	Text     string
}

type patternRef struct {
	entityID uuid.UUID
	runes    []rune
}

type ahoNode struct {
	next map[rune]int
	link int
	out  []int
}

// Matcher is an Aho-Corasick multi-pattern matcher over runes.
type Matcher struct {
	nodes    []ahoNode
	patterns []patternRef
}

// BuildMatcher compiles entries into a Matcher. Patterns shorter than two
// runes are ignored.
func BuildMatcher(entries []MatchEntry) *Matcher {
	m := &Matcher{nodes: []ahoNode{{next: map[rune]int{}}}}
	for _, e := range entries {
		runes := []rune(trimSpace(e.Text))
		if len(runes) < 2 {
			continue
		}
		idx := len(m.patterns)
		m.patterns = append(m.patterns, patternRef{entityID: e.EntityID, runes: runes})
		state := 0
		for _, r := range runes {
			next, ok := m.nodes[state].next[r]
			if !ok {
				m.nodes = append(m.nodes, ahoNode{next: map[rune]int{}})
				next = len(m.nodes) - 1
				m.nodes[state].next[r] = next
			}
			state = next
		}
		m.nodes[state].out = append(m.nodes[state].out, idx)
	}
	// BFS failure links.
	queue := make([]int, 0, len(m.nodes))
	for _, next := range m.nodes[0].next {
		queue = append(queue, next)
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for r, next := range m.nodes[cur].next {
			link := m.nodes[cur].link
			for link != 0 {
				if _, ok := m.nodes[link].next[r]; ok {
					break
				}
				link = m.nodes[link].link
			}
			if target, ok := m.nodes[link].next[r]; ok && target != next {
				m.nodes[next].link = target
			}
			if parentOut := m.nodes[m.nodes[next].link].out; len(parentOut) > 0 {
				m.nodes[next].out = append(m.nodes[next].out, parentOut...)
			}
			queue = append(queue, next)
		}
	}
	return m
}

func trimSpace(s string) string {
	start, end := 0, len(s)
	for start < end && (s[start] == ' ' || s[start] == '\t' || s[start] == '\n' || s[start] == '\r') {
		start++
	}
	for end > start && (s[end-1] == ' ' || s[end-1] == '\t' || s[end-1] == '\n' || s[end-1] == '\r') {
		end--
	}
	return s[start:end]
}

// FindAll returns greedy non-overlapping matches; at the same start the
// longest pattern wins, ties keep the earliest registered pattern.
func (m *Matcher) FindAll(text string) []Match {
	if m == nil || len(m.patterns) == 0 || text == "" {
		return nil
	}
	runes := []rune(text)
	var raw []Match
	state := 0
	for i, r := range runes {
		for state != 0 {
			if _, ok := m.nodes[state].next[r]; ok {
				break
			}
			state = m.nodes[state].link
		}
		if next, ok := m.nodes[state].next[r]; ok {
			state = next
		}
		for _, p := range m.nodes[state].out {
			pat := m.patterns[p]
			start := i - len(pat.runes) + 1
			raw = append(raw, Match{Start: start, End: i + 1, EntityID: pat.entityID, Text: string(pat.runes)})
		}
	}
	if len(raw) == 0 {
		return nil
	}
	sort.SliceStable(raw, func(i, j int) bool {
		if raw[i].Start != raw[j].Start {
			return raw[i].Start < raw[j].Start
		}
		return raw[i].End > raw[j].End
	})
	out := make([]Match, 0, len(raw))
	lastEnd := -1
	for _, mt := range raw {
		if mt.Start < lastEnd {
			continue
		}
		out = append(out, mt)
		lastEnd = mt.End
	}
	return out
}
