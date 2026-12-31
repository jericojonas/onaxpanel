package panel

import (
	"fmt"

	"nusapanel/internal/managed"
)

func (h *Handler) phpDashboardStatus() serviceStatus {
	status := serviceStatus{Name: "PHP-FPM"}
	var sites []managed.Site
	if h.config.ManagedRegistry != "" {
		registry, err := managed.Load(h.config.ManagedRegistry)
		if err != nil {
			h.logger.Printf("load registry for PHP-FPM status: %v", err)
			status.State = "unknown"
			status.Detail = "Daftar website tidak dapat dibaca."
			return status
		}
		sites = registry.Sites
	}
	status.State, status.Detail, status.Restart = phpPoolStatus(h.config.PHPFpmSocket, sites, func(socket string) bool {
		return serviceReachable("unix", socket)
	})
	return status
}

func phpPoolStatus(legacySocket string, sites []managed.Site, reachable func(string) bool) (string, string, string) {
	sockets := make(map[string]struct{})
	for _, site := range sites {
		if site.PHP && !site.Suspended {
			sockets[managed.FPMSocket(site.Name)] = struct{}{}
		}
	}
	if len(sockets) == 0 {
		if legacySocket == "" {
			return "not_configured", "Pool PHP-FPM per website belum dikonfigurasi", "php"
		}
		if reachable(legacySocket) {
			return "online", phpVersion(legacySocket), "php"
		}
		return "offline", phpVersion(legacySocket), "php"
	}
	if legacySocket != "" {
		sockets[legacySocket] = struct{}{}
	}
	results := make(chan bool, len(sockets))
	limit := make(chan struct{}, 16)
	for socket := range sockets {
		go func(socket string) {
			limit <- struct{}{}
			ok := reachable(socket)
			<-limit
			results <- ok
		}(socket)
	}
	active := 0
	for range sockets {
		if <-results {
			active++
		}
	}
	state := "degraded"
	if active == len(sockets) {
		state = "online"
	} else if active == 0 {
		state = "offline"
	}
	return state, fmt.Sprintf("%d dari %d pool PHP-FPM aktif", active, len(sockets)), ""
}
