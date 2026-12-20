// Package redisconfig creates independent clients with shared configuration validation.
package redisconfig

import (
	"context"
	"log/slog"
	"net/url"
	"regexp"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"
)

var installLogger sync.Once
var namespace = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")

// The driver can report raw upstream errors; use the classified events below instead.
type quietDriver struct{}

func (quietDriver) Printf(context.Context, string, ...interface{}) {}

func Open(raw, scope, component string, log *slog.Logger, timeout time.Duration, pool int) *redis.Client {
	if raw == "" && scope == "" {
		log.Info(component, "reason", "disabled")
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" || !namespace.MatchString(scope) {
		log.Warn(component, "reason", "invalid_config")
		return nil
	}
	opts, err := redis.ParseURL(raw)
	if err != nil || opts.Network != "tcp" {
		log.Warn(component, "reason", "invalid_config")
		return nil
	}
	installLogger.Do(func() { redis.SetLogger(quietDriver{}) })
	opts.PoolSize = pool
	opts.MaxRetries = -1
	opts.DialerRetries = 1
	opts.ReadTimeout, opts.WriteTimeout, opts.DialTimeout, opts.PoolTimeout = timeout, timeout, timeout, timeout
	opts.ContextTimeoutEnabled = true
	opts.DisableIdentity = true
	return redis.NewClient(opts)
}
