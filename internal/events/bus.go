// Package events is a small in-process publish/subscribe bus used for SSE.
package events

import "sync"

// Event is one JSON event pushed to project subscribers.
type Event struct {
	Type       string `json:"type"`
	ProjectID  string `json:"project_id,omitempty"`
	DocumentID string `json:"document_id,omitempty"`
	Rev        int    `json:"rev,omitempty"`
	JobID      string `json:"job_id,omitempty"`
	Kind       string `json:"kind,omitempty"`
	Status     string `json:"status,omitempty"`
	Message    string `json:"message,omitempty"`
}

// Bus fans events out to subscribers by topic (normally a project id).
type Bus struct {
	mu     sync.RWMutex
	nextID int
	subs   map[string]map[int]chan Event
}

// NewBus creates an empty bus.
func NewBus() *Bus {
	return &Bus{subs: map[string]map[int]chan Event{}}
}

// Subscribe returns a channel of events for a topic and an unsubscribe func.
func (b *Bus) Subscribe(topic string) (<-chan Event, func()) {
	ch := make(chan Event, 32)
	b.mu.Lock()
	b.nextID++
	id := b.nextID
	if b.subs[topic] == nil {
		b.subs[topic] = map[int]chan Event{}
	}
	b.subs[topic][id] = ch
	b.mu.Unlock()
	return ch, func() {
		b.mu.Lock()
		if m, ok := b.subs[topic]; ok {
			delete(m, id)
			if len(m) == 0 {
				delete(b.subs, topic)
			}
		}
		b.mu.Unlock()
	}
}

// Publish delivers an event without blocking; slow subscribers drop events.
func (b *Bus) Publish(topic string, ev Event) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, ch := range b.subs[topic] {
		select {
		case ch <- ev:
		default:
		}
	}
}
