// Package totpchallenge shares one-time login challenge handling across both realms.
package totpchallenge

import (
	"context"
	"crypto/rand"
	"errors"
	"time"

	"github.com/dujiao-next/internal/cache"
	"github.com/redis/go-redis/v9"
)

type Store struct {
	client                  func() *redis.Client
	revokedKey, failuresKey func(string) string
	ttl                     time.Duration
	maxFailures             int
}

func New(revokedKey, failuresKey func(string) string, ttl time.Duration, maxFailures int) *Store {
	return &Store{client: cache.Client, revokedKey: revokedKey, failuresKey: failuresKey, ttl: ttl, maxFailures: maxFailures}
}

// Claim atomically consumes the challenge before checking a code (including a
// single-use recovery code). Only a failed verification may release the claim.
// An empty ticket means the challenge was already claimed or revoked.
func (s *Store) Claim(ctx context.Context, jti string) (string, error) {
	if jti == "" {
		return "", nil
	}
	client := s.client()
	if client == nil {
		return "", cache.ErrUnavailable
	}
	ticket := rand.Text()
	err := client.SetArgs(ctx, s.revokedKey(jti), ticket, redis.SetArgs{Mode: "NX", TTL: s.ttl}).Err()
	if errors.Is(err, redis.Nil) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return ticket, nil
}

// A delayed retry must never unlock a later verification. Leave the challenge
// consumed on the last failure, on infrastructure errors or on process exit.
var failScript = redis.NewScript(`
if redis.call('GET',KEYS[1]) ~= ARGV[1] then return -1 end
local count=redis.call('INCR',KEYS[2])
redis.call('PEXPIRE',KEYS[2],ARGV[2])
if count >= tonumber(ARGV[3]) then return 1 end
redis.call('DEL',KEYS[1])
return 0
`)

// Fail records the failure and returns whether the failure limit was reached.
func (s *Store) Fail(ctx context.Context, jti, ticket string) (bool, error) {
	client := s.client()
	if client == nil {
		return false, cache.ErrUnavailable
	}
	locked, err := failScript.Run(ctx, client, []string{s.revokedKey(jti), s.failuresKey(jti)}, ticket, s.ttl.Milliseconds(), s.maxFailures).Int()
	if err != nil {
		return false, err
	}
	if locked != 0 && locked != 1 {
		return false, errors.New("lost two-factor challenge reservation")
	}
	return locked == 1, nil
}
