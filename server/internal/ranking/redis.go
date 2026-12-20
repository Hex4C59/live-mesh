package ranking

import (
	"context"
	_ "embed"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/Hex4C59/live-mesh/server/internal/redisconfig"
	"github.com/redis/go-redis/v9"
)

const (
	retention     = 24 * time.Hour
	orphanTTL     = 48 * time.Hour
	renewal       = time.Hour
	operationWait = 100 * time.Millisecond
	maxExact      = 1<<53 - 1
)

//go:embed store.lua
var script string

type Redis struct {
	client *redis.Client
	scope  string
}

func Open(raw, ns string, log *slog.Logger) *Redis {
	c := redisconfig.Open(raw, ns, "rank", log, operationWait, 4)
	if c == nil {
		return nil
	}
	return &Redis{client: c, scope: ns}
}

func (r *Redis) Close() {
	if r != nil {
		r.client.Close()
	}
}

func (r *Redis) keys(id Identity) []string {
	key := fmt.Sprintf("%s:rank:v1:{%d:%s:%s}", r.scope, id.Room, id.Live, id.Instance)
	return []string{key + ":scores", key + ":meta"}
}

func (r *Redis) execute(ctx context.Context, id Identity, op string, args ...any) ([]string, error) {
	if r == nil || id.Owner == "" || id.Instance == "" || id.Live == "" || id.Room == 0 || id.Started <= 0 {
		return nil, ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, operationWait)
	defer cancel()
	values := append([]any{op, id.Owner, id.Started, orphanTTL.Milliseconds()}, args...)
	reply, err := r.client.Eval(ctx, script, r.keys(id), values...).StringSlice()
	if err != nil || len(reply) == 0 {
		return nil, ErrUnavailable
	}
	return reply, nil
}

func (r *Redis) Initialize(ctx context.Context, id Identity) error {
	_, err := r.execute(ctx, id, "init")
	return err
}

func (r *Redis) Apply(ctx context.Context, id Identity, b Batch) error {
	if len(b.Delta) == 0 || b.Seq == 0 || b.Seq > maxExact || b.AsOf < id.Started {
		return ErrUnavailable
	}
	args := []any{b.Seq, b.AsOf}
	for user, points := range b.Delta {
		if points == 0 || points > maxExact {
			return ErrUnavailable
		}
		args = append(args, user, points)
	}
	_, err := r.execute(ctx, id, "write", args...)
	return err
}

// A zero deadline only refreshes a live board. A sealed board can never be extended.
func (r *Redis) Expire(ctx context.Context, id Identity, deadline time.Time) error {
	var until int64
	if !deadline.IsZero() {
		until = deadline.UnixMilli()
	}
	_, err := r.execute(ctx, id, "expire", until)
	return err
}

func (r *Redis) Read(ctx context.Context, id Identity, user string, k int) (Snapshot, error) {
	if k < 1 || k > 50 {
		return Snapshot{}, ErrUnavailable
	}
	a, err := r.execute(ctx, id, "read", user, k)
	if err != nil || len(a) < 5 || (len(a)-5)%2 != 0 {
		return Snapshot{}, ErrUnavailable
	}
	var out Snapshot
	out.Version, err = strconv.ParseUint(a[0], 10, 64)
	if err != nil {
		return Snapshot{}, ErrUnavailable
	}
	out.AsOf, err = strconv.ParseInt(a[1], 10, 64)
	if err != nil {
		return Snapshot{}, ErrUnavailable
	}
	out.Total, err = strconv.ParseUint(a[2], 10, 64)
	if err != nil {
		return Snapshot{}, ErrUnavailable
	}
	if a[3] != "" {
		pos, e := strconv.ParseUint(a[3], 10, 64)
		score, f := strconv.ParseUint(a[4], 10, 64)
		if e != nil || f != nil {
			return Snapshot{}, ErrUnavailable
		}
		out.Self = &Entry{user, score, pos}
	}
	for n := 5; n < len(a); n += 2 {
		points, err := strconv.ParseUint(a[n+1], 10, 64)
		if err != nil {
			return Snapshot{}, ErrUnavailable
		}
		out.Top = append(out.Top, Entry{a[n], points, uint64(len(out.Top) + 1)})
	}
	return out, nil
}
