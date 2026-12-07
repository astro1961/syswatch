package sysinfo

import (
	"context"
	"os/exec"
	"strings"
	"sync"
	"time"
)

const dockerCacheTTL = 30 * time.Second

// DockerCache caches `docker ps` container ID -> container name mappings.
type DockerCache struct {
	mu      sync.Mutex
	updated time.Time
	names   map[string]string
}

// NewDockerCache creates a new Docker container name resolver with a 30s TTL.
func NewDockerCache() *DockerCache {
	return &DockerCache{}
}

// Names returns a map from full 64-char container ID to container name.
// Gracefully returns an empty map when Docker is unavailable or not running.
func (d *DockerCache) Names() map[string]string {
	d.mu.Lock()
	defer d.mu.Unlock()

	if d.names != nil && time.Since(d.updated) < dockerCacheTTL {
		return d.names
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	out, err := exec.CommandContext(ctx, "docker", "ps", "--no-trunc", "--format", "{{.ID}} {{.Names}}").Output()
	if err != nil {
		if d.names == nil {
			d.names = map[string]string{}
		}
		d.updated = time.Now()
		return d.names
	}

	res := make(map[string]string)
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
	d.names = res
	d.updated = time.Now()
	return d.names
}
