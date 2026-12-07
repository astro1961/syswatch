package sysinfo

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const dockerCacheTTL = 30 * time.Second

// DockerCache caches `docker ps` container ID -> container name mappings asynchronously
// so the UI render path never blocks waiting on subprocess I/O.
type DockerCache struct {
	mu       sync.RWMutex
	updated  time.Time
	inFlight bool
	names    map[string]string
}

// NewDockerCache creates a new Docker container name resolver with a 30s TTL.
func NewDockerCache() *DockerCache {
	return &DockerCache{
		names: map[string]string{},
	}
}

// CachedNames returns the latest ready container ID -> name map without blocking.
func (d *DockerCache) CachedNames() map[string]string {
	d.mu.RLock()
	m := d.names
	d.mu.RUnlock()
	return m
}

// RefreshAsync triggers a background `docker ps` refresh if the TTL has expired
// and no refresh is already in flight.
func (d *DockerCache) RefreshAsync() {
	d.mu.Lock()
	if d.inFlight || (!d.updated.IsZero() && time.Since(d.updated) < dockerCacheTTL) {
		d.mu.Unlock()
		return
	}
	d.inFlight = true
	d.mu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()

		out, err := exec.CommandContext(ctx, "docker", "ps", "--no-trunc", "--format", "{{.ID}} {{.Names}}").Output()
		res := make(map[string]string)
		if err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				line = strings.TrimSpace(line)
				if line == "" {
					continue
				}
				parts := strings.SplitN(line, " ", 2)
				if len(parts) == 2 {
					res[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
				}
			}
		}

		d.mu.Lock()
		if err == nil {
			d.names = res
		}
		d.updated = time.Now()
		d.inFlight = false
		d.mu.Unlock()
	}()
}

// Names returns the cached container name map and kicks off an asynchronous refresh when stale.
func (d *DockerCache) Names() map[string]string {
	d.RefreshAsync()
	return d.CachedNames()
}
