package inventory

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

// shardReturn gives sold units back on one shard when it has that many sold (a returned unit).
// KEYS: counter hash. ARGV: quantity. Returns 1 when it gave them back, 0 when the shard has fewer.
var shardReturn = redis.NewScript(`
local q = tonumber(ARGV[1])
local sold = tonumber(redis.call('HGET', KEYS[1], 'sold') or '0')
if sold < q then return 0 end
redis.call('HINCRBY', KEYS[1], 'sold', -q)
redis.call('HINCRBY', KEYS[1], 'used', -q)
return 1
`)

// ReturnUnits gives sold units of an event back to sale, once per id (step 9: the original
// product's unit of an upgraded ticket). The id's marker makes a retry a no-op; the instance's
// commit lock is held shared, as a commit does, so a resize never reads a half-returned shard. A
// return that finds no shard with the units sold (a counter already corrected) changes nothing:
// the counters only ever under-sell, never over-sell.
func (s *Sharded) ReturnUnits(ctx context.Context, org, event, id string, units map[string]int64) error {
	k, err := s.keysFor(org, event)
	if err != nil || !validHold(id) {
		return err
	}
	ok, err := s.Redis.SetNX(ctx, k.k(homeOf(id), "ret", id), "1", 60*24*time.Hour).Result()
	if err != nil || !ok {
		return err
	}
	for _, in := range sortedKeys(units) {
		q := units[in]
		if q <= 0 {
			continue
		}
		p := part(in)
		_, ms, err := s.readMeta(ctx, k, []string{p})
		if err != nil {
			return err
		}
		n := ms[0].N
		if n < 1 {
			n = 1
		}
		unlock, err := s.shared(ctx, k, p)
		if err != nil {
			return err
		}
		for sh := 0; sh < n; sh++ {
			r, err := shardReturn.Run(ctx, s.Redis, []string{k.ctr(sh, p)}, q).Int()
			if err != nil {
				unlock()
				return err
			}
			if r == 1 {
				break
			}
		}
		unlock()
	}
	return nil
}

// MarkReturned records a return as done without moving the counters (review 28): a rebuild from
// Postgres already counts the upgraded order's unit as free, so a later ReturnUnits for the same
// id must not give it back twice.
func (s *Sharded) MarkReturned(ctx context.Context, org, event, id string) error {
	k, err := s.keysFor(org, event)
	if err != nil || !validHold(id) {
		return err
	}
	return s.Redis.Set(ctx, k.k(homeOf(id), "ret", id), "1", 60*24*time.Hour).Err()
}
