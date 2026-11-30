package events

import (
	"context"
	"testing"
)

func TestMemoryTopicAndCancellation(t *testing.T) {
	var bus Memory
	ctx := t.Context()
	subCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	var calls int
	if err := bus.Subscribe(subCtx, "judge", func(e Event) {
		calls++
		e.Data[0] = 'x'
	}); err != nil {
		t.Fatal(err)
	}
	if err := bus.Subscribe(ctx, "judge", func(e Event) {
		if e.Topic != "judge" || string(e.Data) != "verdict" {
			t.Errorf("unexpected event: %+v", e)
		}
	}); err != nil {
		t.Fatal(err)
	}
	data := []byte("verdict")
	if err := bus.Publish(ctx, "other", data); err != nil {
		t.Fatal(err)
	}
	if err := bus.Publish(ctx, "judge", data); err != nil {
		t.Fatal(err)
	}
	cancel()
	if err := bus.Publish(ctx, "judge", data); err != nil {
		t.Fatal(err)
	}
	if calls != 1 || string(data) != "verdict" {
		t.Fatalf("calls = %d, original buffer = %q", calls, data)
	}
}
