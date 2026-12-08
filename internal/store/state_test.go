package store

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestHMACKeyIsStableAcrossReopen(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "data")
	st, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	first, err := st.HMACKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 32 {
		t.Fatalf("key length = %d, want 32", len(first))
	}
	again, err := st.HMACKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	st, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()
	reopened, err := st.HMACKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, again) || !bytes.Equal(first, reopened) {
		t.Fatal("HMACKey changed between calls")
	}
}

func TestIngestTokenHash(t *testing.T) {
	st, _ := openTestStore(t)
	ctx := context.Background()
	if _, err := st.IngestTokenHash(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("IngestTokenHash before set err = %v, want ErrNotFound", err)
	}
	first := sha256.Sum256([]byte("dwp_first"))
	second := sha256.Sum256([]byte("dwp_second"))
	for _, want := range [][32]byte{first, second} {
		if err := st.SetIngestTokenHash(ctx, want); err != nil {
			t.Fatal(err)
		}
		got, err := st.IngestTokenHash(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Fatalf("IngestTokenHash = %x, want %x", got, want)
		}
	}
}

func TestHMACKeyConcurrentFirstUseAgrees(t *testing.T) {
	ctx := context.Background()
	st, dir := openTestStore(t)
	// A second Store on the same files stands for a second process starting at the same time.
	other, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()

	const callers = 16
	keys := make([][]byte, callers)
	errs := make([]error, callers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			s := st
			if i%2 == 1 {
				s = other
			}
			keys[i], errs[i] = s.HMACKey(ctx)
		}()
	}
	close(start)
	wg.Wait()
	for i := range callers {
		if errs[i] != nil {
			t.Fatalf("caller %d: %v", i, errs[i])
		}
		if !bytes.Equal(keys[i], keys[0]) {
			t.Fatalf("caller %d got a different key than caller 0", i)
		}
	}
	var rows int
	if err := st.state.QueryRowContext(ctx, `SELECT count(*) FROM secrets WHERE name = ?`, secretHMACKey).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Fatalf("%d hmac key rows, want 1", rows)
	}
}

func TestHMACKeyIsRandomPerStore(t *testing.T) {
	ctx := context.Background()
	a, _ := openTestStore(t)
	b, _ := openTestStore(t)
	keyA, err := a.HMACKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	keyB, err := b.HMACKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(keyA, keyB) {
		t.Fatal("two fresh stores produced the same key")
	}
	if bytes.Equal(keyA, make([]byte, hmacKeyBytes)) {
		t.Fatal("key is all zero")
	}
}

func TestHMACKeyReturnsACopy(t *testing.T) {
	ctx := context.Background()
	st, _ := openTestStore(t)
	key, err := st.HMACKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := bytes.Clone(key)
	clear(key)
	again, err := st.HMACKey(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again, want) {
		t.Fatal("mutating a returned key changed the stored key")
	}
}

func TestCorruptSecretsAreRefusedNotReplacedOrLeaked(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		secret string
		read   func(*Store) error
	}{
		"hmac key": {secretHMACKey, func(s *Store) error { _, err := s.HMACKey(ctx); return err }},
		"token":    {secretIngestTokenHash, func(s *Store) error { _, err := s.IngestTokenHash(ctx); return err }},
	} {
		t.Run(name, func(t *testing.T) {
			st, _ := openTestStore(t)
			stored := []byte("SHORT-SECRET-BYTES")
			if _, err := st.state.ExecContext(ctx, `INSERT INTO secrets (name, value) VALUES (?, ?)`, tc.secret, stored); err != nil {
				t.Fatal(err)
			}
			err := tc.read(st)
			if err == nil {
				t.Fatal("read of a wrong-length secret succeeded")
			}
			if strings.Contains(err.Error(), string(stored)) {
				t.Fatalf("error leaks the stored value: %v", err)
			}
			var after []byte
			if err := st.state.QueryRowContext(ctx, `SELECT value FROM secrets WHERE name = ?`, tc.secret).Scan(&after); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(after, stored) {
				t.Fatal("a wrong-length secret was silently replaced")
			}
		})
	}
}

func TestSetIngestTokenHashReplacesInOneRow(t *testing.T) {
	ctx := context.Background()
	st, _ := openTestStore(t)
	for i := range 3 {
		if err := st.SetIngestTokenHash(ctx, sha256.Sum256(fmt.Appendf(nil, "dwp_%d", i))); err != nil {
			t.Fatal(err)
		}
	}
	var rows int
	if err := st.state.QueryRowContext(ctx, `SELECT count(*) FROM secrets WHERE name = ?`, secretIngestTokenHash).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 1 {
		t.Fatalf("%d token hash rows after rotation, want 1", rows)
	}
}

func TestIngestTokenHashRotationNeverShowsAMixedValue(t *testing.T) {
	ctx := context.Background()
	st, _ := openTestStore(t)
	old := sha256.Sum256([]byte("dwp_old"))
	next := sha256.Sum256([]byte("dwp_new"))
	if err := st.SetIngestTokenHash(ctx, old); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := range 200 {
			h := old
			if i%2 == 0 {
				h = next
			}
			if err := st.SetIngestTokenHash(ctx, h); err != nil {
				t.Errorf("set: %v", err)
				return
			}
		}
	}()
	for range 200 {
		got, err := st.IngestTokenHash(ctx)
		if err != nil {
			t.Fatalf("read during rotation: %v", err)
		}
		if got != old && got != next {
			t.Fatalf("read a hash that was never written: %x", got)
		}
	}
	wg.Wait()
}

func TestStateReadsHonourCancelledContext(t *testing.T) {
	st, _ := openTestStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := st.HMACKey(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("HMACKey err = %v, want context.Canceled", err)
	}
	if err := st.SetIngestTokenHash(ctx, [32]byte{1}); !errors.Is(err, context.Canceled) {
		t.Fatalf("SetIngestTokenHash err = %v, want context.Canceled", err)
	}
	if _, err := st.IngestTokenHash(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("IngestTokenHash err = %v, want context.Canceled", err)
	}
	// A cancelled first call must not have stored a key.
	var rows int
	if err := st.state.QueryRowContext(context.Background(), `SELECT count(*) FROM secrets`).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Fatalf("%d secrets stored by cancelled calls, want 0", rows)
	}
}

func TestCreateIngestTokenHashRefusesToOverwrite(t *testing.T) {
	st, _ := openTestStore(t)
	ctx := context.Background()
	first := sha256.Sum256([]byte("dwp_first"))
	second := sha256.Sum256([]byte("dwp_second"))
	if err := st.CreateIngestTokenHash(ctx, first); err != nil {
		t.Fatalf("first create: %v", err)
	}
	if err := st.CreateIngestTokenHash(ctx, second); !errors.Is(err, ErrExists) {
		t.Fatalf("second create err = %v, want ErrExists", err)
	}
	got, err := st.IngestTokenHash(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got != first {
		t.Fatalf("stored hash = %x, want the first %x", got, first)
	}
	// SetIngestTokenHash keeps replace semantics for rotation.
	if err := st.SetIngestTokenHash(ctx, second); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.IngestTokenHash(ctx); got != second {
		t.Fatalf("after Set stored hash = %x, want %x", got, second)
	}
	if err := st.CreateIngestTokenHash(ctx, first); !errors.Is(err, ErrExists) {
		t.Fatalf("create after Set err = %v, want ErrExists", err)
	}
}

func TestCreateIngestTokenHashConcurrentExactlyOneWins(t *testing.T) {
	ctx := context.Background()
	st, dir := openTestStore(t)
	// A second Store on the same files stands for a second process running `token create`.
	other, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()

	const callers = 16
	hashes := make([][32]byte, callers)
	errs := make([]error, callers)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := range callers {
		hashes[i] = sha256.Sum256(fmt.Appendf(nil, "dwp_candidate_%d", i))
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			s := st
			if i%2 == 1 {
				s = other
			}
			errs[i] = s.CreateIngestTokenHash(ctx, hashes[i])
		}()
	}
	close(start)
	wg.Wait()

	winner := -1
	for i, err := range errs {
		switch {
		case err == nil:
			if winner != -1 {
				t.Fatalf("callers %d and %d both succeeded", winner, i)
			}
			winner = i
		case !errors.Is(err, ErrExists):
			t.Fatalf("caller %d err = %v, want nil or ErrExists", i, err)
		}
	}
	if winner == -1 {
		t.Fatal("no caller succeeded")
	}
	got, err := st.IngestTokenHash(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got != hashes[winner] {
		t.Fatalf("stored hash is not the winner's (caller %d)", winner)
	}
}
