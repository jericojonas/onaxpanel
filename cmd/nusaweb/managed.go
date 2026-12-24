package main

import (
	"crypto/tls"
	"log"
	"sync"

	"nusapanel/internal/managed"
	"nusapanel/internal/webserver"
)

// managedReloader keeps the runtime site map and SNI certificate store in sync
// with the registry written by the privileged agent.
type managedReloader struct {
	mu           sync.Mutex
	registryPath string
	server       *webserver.Server
	certificates *webserver.CertificateStore
	logger       *log.Logger
}

func (m *managedReloader) Reload() error {
	if m == nil || m.registryPath == "" {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	registry, err := managed.Load(m.registryPath)
	if err != nil {
		m.logger.Printf("managed sites: keep previous set: %v", err)
		return err
	}
	sites := make([]webserver.Site, 0, len(registry.Sites))
	certificates := make(map[string]*tls.Certificate)
	for _, site := range registry.Sites {
		hasCertificate := false
		if site.CertFile != "" && site.KeyFile != "" {
			pair, err := tls.LoadX509KeyPair(site.CertFile, site.KeyFile)
			if err != nil {
				m.logger.Printf("managed site %s: certificate unavailable: %v", site.Name, err)
			} else {
				hasCertificate = true
				for _, host := range site.Hosts() {
					certificates[host] = &pair
				}
			}
		}
		converted := webserver.Site{
			Hosts:         site.Hosts(),
			Root:          managed.PublicDir(site.Name),
			ConfinedFiles: true,
			HTTPSRedirect: site.HTTPSRedirect && hasCertificate,
		}
		if site.PHP {
			uid := site.UID
			converted.PHPFpmSocket = managed.FPMSocket(site.Name)
			converted.PHPFpmPeerUID = &uid
			converted.PHPFpmRoot = managed.PublicDir(site.Name)
		}
		sites = append(sites, converted)
	}
	for _, problem := range m.server.SetManagedSites(sites) {
		m.logger.Printf("managed sites: %v", problem)
	}
	if m.certificates != nil {
		m.certificates.Replace(certificates)
	}
	m.logger.Printf("managed sites loaded: %d", len(sites))
	return nil
}
