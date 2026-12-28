// Package ratelimit membatasi laju permintaan di memori proses.
package ratelimit

import (
	"time"

	"github.com/sodikinnaa/waha-leads/internal/chatgpt/core"
)

type limiter struct {
	limits map[core.Bucket]core.Limit
	now    core.Clock
}

// New mengembalikan core.RateLimiter.
//
// KERANGKA: isi diganti paket kerja 8; tanda tangan tetap.
func New(limits map[core.Bucket]core.Limit, now core.Clock) core.RateLimiter {
	return &limiter{limits, now}
}

func (l *limiter) Allow(b core.Bucket, key string) (bool, time.Duration) { return false, time.Minute }
func (l *limiter) Reset(b core.Bucket, key string)                       {}
