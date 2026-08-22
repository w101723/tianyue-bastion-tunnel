package logbus

import (
	"fmt"
	"log"
	"sync"
	"time"
)

const (
	maxEntries     = 500
	maxSubscribers = 4
)

type Entry struct {
	ID        uint64    `json:"id"`
	Time      time.Time `json:"time"`
	Level     string    `json:"level"`
	Component string    `json:"component"`
	Message   string    `json:"message"`
}

type subscription struct {
	entries chan Entry
	close   func()
}

type Bus struct {
	mu        sync.Mutex
	nextID    uint64
	nextSubID uint64
	entries   []Entry
	subs      map[uint64]chan Entry
}

func New() *Bus { return &Bus{subs: make(map[uint64]chan Entry)} }

func (bus *Bus) Publish(level, component, format string, args ...any) {
	entry := Entry{Time: time.Now().UTC(), Level: level, Component: component, Message: fmt.Sprintf(format, args...)}
	bus.mu.Lock()
	bus.nextID++
	entry.ID = bus.nextID
	bus.entries = append(bus.entries, entry)
	if len(bus.entries) > maxEntries {
		bus.entries = bus.entries[len(bus.entries)-maxEntries:]
	}
	for _, subscriber := range bus.subs {
		select {
		case subscriber <- entry:
		default:
		}
	}
	bus.mu.Unlock()
	log.Printf("[%s][%s] %s", entry.Level, entry.Component, entry.Message)
}

func (bus *Bus) Since(id uint64) []Entry {
	bus.mu.Lock()
	defer bus.mu.Unlock()
	out := make([]Entry, 0)
	for _, entry := range bus.entries {
		if entry.ID > id {
			out = append(out, entry)
		}
	}
	return out
}

func (bus *Bus) Subscribe() (<-chan Entry, func(), bool) {
	bus.mu.Lock()
	defer bus.mu.Unlock()
	if len(bus.subs) >= maxSubscribers {
		return nil, nil, false
	}
	bus.nextSubID++
	id := bus.nextSubID
	channel := make(chan Entry, 64)
	bus.subs[id] = channel
	var once sync.Once
	return channel, func() {
		once.Do(func() {
			bus.mu.Lock()
			delete(bus.subs, id)
			bus.mu.Unlock()
		})
	}, true
}
