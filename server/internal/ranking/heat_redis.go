package ranking

import (
	"context"
	_ "embed"
	"fmt"
	"github.com/Hex4C59/live-mesh/server/internal/redisconfig"
	"github.com/redis/go-redis/v9"
	"log/slog"
	"strconv"
)

//go:embed heat.lua
var heatScript string

type HeatRedis struct {
	client *redis.Client
	scope  string
}

func OpenHeat(raw, ns string, log *slog.Logger) *HeatRedis {
	c := redisconfig.Open(raw, ns, "heat", log, operationWait, 4)
	if c == nil {
		return nil
	}
	return &HeatRedis{c, ns}
}
func (r *HeatRedis) Close() { r.client.Close() }
func (r *HeatRedis) keys(w *HeatWindow) []string {
	base := fmt.Sprintf("%s:heat:v1:{%s:%d}", r.scope, w.Run, w.Start)
	return []string{base + ":scores", base + ":meta"}
}
func member(id Identity) string {
	return fmt.Sprintf("%020d:%s:%s", id.Room, id.Instance, id.Live)
}
func (r *HeatRedis) perform(ctx context.Context, w *HeatWindow, args ...any) ([]string, error) {
	if w.Start <= 0 || w.Start%minuteMS != 0 || w.Run == "" {
		return nil, ErrUnavailable
	}
	call, cancel := context.WithTimeout(ctx, operationWait)
	defer cancel()
	head := []any{w.Start, w.until, w.initialized.Load()}
	v, err := r.client.Eval(call, heatScript, r.keys(w), append(head, args...)...).StringSlice()
	if err != nil || len(v) == 0 || v[0] != "ok" {
		return nil, ErrUnavailable
	}
	w.initialized.Store(true)
	return v[1:], nil
}
func (r *HeatRedis) WriteHeat(ctx context.Context, w *HeatWindow, id Identity, seq, delta uint64) error {
	if id.Room == 0 || id.Live == "" || id.Instance == "" || seq == 0 || seq > maxExact || delta == 0 || delta > maxExact {
		return ErrUnavailable
	}
	_, err := r.perform(ctx, w, "write", member(id), seq, delta)
	return err
}
func (r *HeatRedis) ReadHeat(ctx context.Context, w *HeatWindow, ids []Identity, k int) ([]HeatEntry, error) {
	if k < 1 || k > 50 {
		return nil, ErrUnavailable
	}
	args := []any{"read", k}
	lookup := make(map[string]Identity, len(ids))
	for _, id := range ids {
		key := member(id)
		lookup[key] = id
		args = append(args, key)
	}
	raw, err := r.perform(ctx, w, args...)
	if err != nil || len(raw)%2 != 0 || len(raw) > 2*k {
		return nil, ErrUnavailable
	}
	rows := make([]HeatEntry, 0, len(raw)/2)
	for i := 0; i < len(raw); i += 2 {
		id, ok := lookup[raw[i]]
		score, err := strconv.ParseUint(raw[i+1], 10, 64)
		if !ok || err != nil || score == 0 || score > maxExact {
			return nil, ErrUnavailable
		}
		rows = append(rows, HeatEntry{id.Room, id.Live, score})
	}
	return rows, nil
}
