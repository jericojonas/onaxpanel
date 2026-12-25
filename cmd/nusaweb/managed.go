package main

import (
	"crypto/tls"
	"crypto/x509"
	"log"
	"path/filepath"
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
		var pair *tls.Certificate
		if site.CertFile != "" && site.KeyFile != "" {
			loaded, err := tls.LoadX509KeyPair(site.CertFile, site.KeyFile)
			if err != nil {
				m.logger.Printf("managed site %s: certificate unavailable: %v", site.Name, err)
			} else {
				pair = &loaded
				if leaf, err := x509.ParseCertificate(loaded.Certificate[0]); err == nil {
					pair.Leaf = leaf
				}
			}
		}
		covered := func(hosts []string) bool {
			if pair == nil || pair.Leaf == nil {
				return false
			}
			for _, host := range hosts {
				if pair.Leaf.VerifyHostname(host) != nil {
					return false
				}
			}
			return true
		}
		for _, host := range site.AllHosts() {
			if covered([]string{host}) {
				certificates[host] = pair
			}
		}
		redirects := make([]webserver.Redirect, 0, len(site.Redirects))
		for _, rule := range site.Redirects {
			redirects = append(redirects, webserver.Redirect{From: rule.From, To: rule.To, Code: rule.Code, Prefix: rule.Prefix})
		}
		entry := func(hosts []string, root string) webserver.Site {
			converted := webserver.Site{
				Hosts:           hosts,
				Root:            root,
				ConfinedFiles:   true,
				HTTPSRedirect:   site.HTTPSRedirect && covered(hosts),
				Name:            site.Name,
				Suspended:       site.Suspended,
				Redirects:       redirects,
				FrontController: site.FrontController,
			}
			if site.PHP {
				uid := site.UID
				converted.PHPFpmSocket = managed.FPMSocket(site.Name)
				converted.PHPFpmPeerUID = &uid
				converted.PHPFpmRoot = root
			}
			return converted
		}
		sites = append(sites, entry(site.Hosts(), managed.PublicDir(site.Name)))
		for _, sub := range site.Subdomains {
			sites = append(sites, entry([]string{sub.Host}, filepath.Join(managed.PublicDir(site.Name), filepath.FromSlash(sub.Dir))))
		}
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
