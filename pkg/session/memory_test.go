package session

import (
	"errors"
	"testing"
	"time"
)

func TestMemoryStoreExpiryAndRevocation(t *testing.T) {
	var store MemoryStore
	ctx := t.Context()
	original := []byte("some hash")
	lookup := []byte("some hash")
	session := Session{IDHash: original, UserID: 11, ExpiresAt: time.Now().Add(time.Hour)}
	if err := store.Create(ctx, session); err != nil {
		t.Fatal(err)
	}
	original[0] = 'x'
	got, err := store.Get(ctx, lookup)
	if err != nil || got.UserID != session.UserID || string(got.IDHash) != string(lookup) {
		t.Fatalf("Get = %+v, %v", got, err)
	}
	got.IDHash[0] = 'x'
	if got, err := store.Get(ctx, lookup); err != nil || string(got.IDHash) != string(lookup) {
		t.Fatalf("caller mutated the stored hash: %+v, %v", got, err)
	}
	if err := store.Touch(ctx, lookup, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(ctx, lookup); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired Get error = %v", err)
	}
	if err := store.Touch(ctx, lookup, time.Now().Add(time.Hour)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired Touch error = %v", err)
	}
	if err := store.Create(ctx, Session{IDHash: []byte("another hash"), UserID: 11, ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteForUser(ctx, 11); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Get(ctx, []byte("another hash")); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked Get error = %v", err)
	}
}
