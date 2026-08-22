package logbus

import "testing"

func TestSinceAndSubscription(t *testing.T) {
	bus := New()
	bus.Publish("info", "test", "first")
	bus.Publish("info", "test", "second")
	entries := bus.Since(1)
	if len(entries) != 1 || entries[0].Message != "second" {
		t.Fatalf("unexpected replay: %#v", entries)
	}
	channel, closeSubscription, ok := bus.Subscribe()
	if !ok {
		t.Fatal("subscribe failed")
	}
	defer closeSubscription()
	bus.Publish("info", "test", "third")
	entry := <-channel
	if entry.Message != "third" || entry.ID != 3 {
		t.Fatalf("unexpected entry: %#v", entry)
	}
}
