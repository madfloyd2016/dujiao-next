package totpchallenge

import (
	"context"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dujiao-next/internal/modules/identity/adminauth/challenge"
	"github.com/redis/go-redis/v9"
)

func testStore(c *redis.Client) *Store {
	store := New(challenge.RevocationKey, challenge.FailureKey, challenge.TTL, challenge.MaxFailures)
	store.client = func() *redis.Client { return c }
	return store
}

func TestChallengeStorageFailsClosed(t *testing.T) {
	closed := redis.NewClient(&redis.Options{})
	if err := closed.Close(); err != nil {
		t.Fatal(err)
	}
	for name, client := range map[string]*redis.Client{"disabled": nil, "closed": closed} {
		t.Run(name, func(t *testing.T) {
			store := testStore(client)
			if ticket, err := store.Claim(t.Context(), "sample"); err == nil || ticket != "" {
				t.Fatalf("expected failed reservation, got %q, %v", ticket, err)
			}
			if _, err := store.Fail(t.Context(), "sample", "ticket"); err == nil {
				t.Fatal("failure accounting errors must be reported")
			}
		})
	}
}

// Use a disposable UNIX socket only. Never write test keys into a running service.
func TestRedisChallenge(t *testing.T) {
	server, err := exec.LookPath("redis-server")
	if err != nil {
		t.Skip("requires local redis-server")
	}
	dir := t.TempDir()
	cmd := exec.Command(server, "--port", "0", "--unixsocket", "redis.sock", "--unixsocketperm", "700", "--save", "", "--appendonly", "no")
	cmd.Dir = dir
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	client := redis.NewClient(&redis.Options{Network: "unix", Addr: filepath.Join(dir, "redis.sock"), MaxRetries: -1})
	t.Cleanup(func() { _ = client.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for {
		err := client.Ping(ctx).Err()
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			t.Fatalf("starting local Redis: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	store := testStore(client)
	var winners atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			ticket, err := store.Claim(ctx, "parallel")
			if err != nil {
				t.Error(err)
				return
			}
			if ticket != "" {
				winners.Add(1)
			}
		})
	}
	wg.Wait()
	if winners.Load() != 1 {
		t.Fatalf("got %d effective claims", winners.Load())
	}
	var old string
	for i := 1; i <= challenge.MaxFailures; i++ {
		ticket, err := store.Claim(ctx, "retry")
		if err != nil || ticket == "" {
			t.Fatalf("claim %d failed: %v", i, err)
		}
		if old != "" {
			if _, err := store.Fail(ctx, "retry", old); err == nil {
				t.Fatal("stale ticket released current claim")
			}
		}
		locked, err := store.Fail(ctx, "retry", ticket)
		if err != nil || locked != (i == challenge.MaxFailures) {
			t.Fatalf("failure %d returned locked=%t err=%v", i, locked, err)
		}
		old = ticket
	}
	if ticket, err := store.Claim(ctx, "retry"); err != nil || ticket != "" {
		t.Fatal("challenge remained usable after limit")
	}
	for _, key := range []string{challenge.RevocationKey("parallel"), challenge.RevocationKey("retry"), challenge.FailureKey("retry")} {
		if ttl, err := client.TTL(ctx, key).Result(); err != nil || ttl <= 0 || ttl > challenge.TTL {
			t.Fatalf("unexpected expiry for %s: %s %v", key, ttl, err)
		}
	}
}
