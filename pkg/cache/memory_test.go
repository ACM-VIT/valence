package cache

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestMemoryTTLAndIsolation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var c Memory
		ctx := t.Context()
		input := []byte("value")
		if err := c.Set(ctx, "key", input, time.Second); err != nil {
			t.Fatal(err)
		}
		input[0] = 'x'
		got, ok, err := c.Get(ctx, "key")
		if err != nil || !ok || string(got) != "value" {
			t.Fatalf("Get = %q, %t, %v", got, ok, err)
		}
		got[0] = 'x'
		if got, _, _ := c.Get(ctx, "key"); string(got) != "value" {
			t.Fatalf("caller mutated the cache: %q", got)
		}
		time.Sleep(time.Second)
		if _, ok, err := c.Get(ctx, "key"); err != nil || ok {
			t.Fatalf("expired Get found = %t, err = %v", ok, err)
		}
	})
}
