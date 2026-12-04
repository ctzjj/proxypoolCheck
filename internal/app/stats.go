package app

import "sync"

// Stats holds the health check results for the current proxy set.
//
// It replaces proxypool's healthcheck.ProxyStats, which is tied to the clash
// core types we no longer build against.
type Stats struct {
	mu    sync.RWMutex
	delay map[string]uint16
	speed map[string]float64
	// HasSpeed reports whether a speed test has produced results yet, so the
	// provider knows whether to apply the speed filter at all.
	HasSpeed bool
}

var ProxyStats = &Stats{
	delay: make(map[string]uint16),
	speed: make(map[string]float64),
}

func (s *Stats) SetDelay(id string, delay uint16) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.delay[id] = delay
}

func (s *Stats) Delay(id string) (uint16, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	d, ok := s.delay[id]
	return d, ok
}

func (s *Stats) SetSpeed(id string, speed float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.speed[id] = speed
	s.HasSpeed = true
}

func (s *Stats) Speed(id string) (float64, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.speed[id]
	return v, ok
}

// Reset clears the collected results, e.g. before a fresh crawl.
func (s *Stats) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.delay = make(map[string]uint16)
	s.speed = make(map[string]float64)
	s.HasSpeed = false
}
