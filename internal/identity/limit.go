package identity

import (
	"sync"
	"time"
)

const RateWindow = time.Minute

// The global budget bounds both password checks and the number of tracked names.
// All keys expire together and the store runs one API process.
type rateLimit struct {
	mu     sync.Mutex
	until  time.Time
	total  int
	counts map[string]int
}

func (l *rateLimit) allow(key string, limit int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	if !now.Before(l.until) {
		l.until = now.Add(RateWindow)
		l.total = 0
		l.counts = make(map[string]int)
	}
	if l.total >= 120 || l.counts[key] >= limit {
		return false
	}
	l.total++
	l.counts[key]++
	return true
}
