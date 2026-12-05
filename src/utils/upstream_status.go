package utils

import (
	"context"
	"net/http"
	"sync"
	"time"
)

type upstreamStatus struct {
	state string
	at    time.Time
}

var upstreamHealth = struct {
	sync.Mutex
	docker, github, ghcr upstreamStatus
}{}

func observeUpstreamStatus(ctx context.Context, host string, code int) {
	if ctx.Err() != nil {
		return
	}
	upstreamHealth.Lock()
	defer upstreamHealth.Unlock()
	var st *upstreamStatus
	switch host {
	case "registry-1.docker.io":
		st = &upstreamHealth.docker
	case "api.github.com", "github.com", "raw.githubusercontent.com", "release-assets.githubusercontent.com":
		st = &upstreamHealth.github
	case "ghcr.io":
		st = &upstreamHealth.ghcr
	default:
		return
	}
	state := "reachable"
	if code == 0 || code >= 500 {
		state = "error"
	}
	if code == http.StatusTooManyRequests {
		state = "limited"
	}
	*st = upstreamStatus{state: state, at: time.Now()}
}

// PublicUpstreamStatus reports recent passive observations, not an active health probe.
func PublicUpstreamStatus() map[string]string {
	upstreamHealth.Lock()
	defer upstreamHealth.Unlock()
	now := time.Now()
	result := map[string]string{}
	for key, st := range map[string]upstreamStatus{"github": upstreamHealth.github, "docker_hub": upstreamHealth.docker, "ghcr": upstreamHealth.ghcr} {
		result[key] = "unknown"
		if now.Sub(st.at) < 10*time.Minute {
			result[key] = st.state
		}
	}
	return result
}
