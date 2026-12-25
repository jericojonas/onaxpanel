package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"nusapanel/internal/panel"
	"nusapanel/internal/webserver"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "hash-password" {
		hashPassword()
		return
	}

	configPath := flag.String("config", "/etc/nusapanel/web.json", "path to the web server configuration")
	flag.Parse()

	config, err := webserver.LoadConfig(*configPath)
	if err != nil {
		log.Fatalf("load configuration: %v", err)
	}

	logger := log.New(os.Stdout, "nusaweb ", log.LstdFlags|log.LUTC)
	reloader := &managedReloader{registryPath: config.Managed.Registry, certificates: &webserver.CertificateStore{}, logger: logger}
	var panelAPI http.Handler
	var panelHandler *panel.Handler
	var server *webserver.Server
	if config.Panel.Host != "" {
		api, err := panel.NewHandler(panel.Config{
			Host:                config.Panel.Host,
			Username:            config.Panel.Username,
			PasswordHashFile:    config.Panel.PasswordHashFile,
			InitialPasswordFile: config.Panel.InitialPasswordFile,
			MFAStateFile:        config.Panel.MFAStateFile,
			DataRoot:            config.Panel.DataRoot,
			PHPFpmSocket:        firstFpmSocket(config.Sites),
			TLSConfigured:       config.TLS.Listen != "",
			ServiceManagement:   config.Panel.ServiceManagement,
			DNSCredentialsDir:   config.Panel.DNSCredentialsDir,
			CertificateFiles:    certificateFiles(config.TLS),
			Sites:               panelSites(config.Sites),
			AgentSocket:         config.Managed.AgentSocket,
			ManagedRegistry:     config.Managed.Registry,
			ReloadSites:         reloader.Reload,
			AdminIPsFile:        filepath.Join(filepath.Dir(config.Panel.PasswordHashFile), "admin-ips.json"),
			BaseAdminIPs:        config.Panel.AdminAllowedIPs,
			ApplyAdminIPs: func(cidrs []string) error {
				if server == nil {
					return errors.New("web server is not ready")
				}
				return server.SetExtraAdminNetworks(cidrs)
			},
		})
		if err != nil {
			log.Fatalf("initialize panel API: %v", err)
		}
		panelAPI = api
		panelHandler = api
	}
	handler, err := webserver.NewServer(config, logger, config.Panel.Host, panelAPI)
	if err != nil {
		log.Fatalf("initialize web server: %v", err)
	}
	server = handler
	if dir := os.Getenv("LOGS_DIRECTORY"); dir != "" && !strings.Contains(dir, ":") {
		if err := server.EnableSiteLogs(dir); err != nil {
			logger.Printf("site logs disabled: %v", err)
		}
	}
	if panelHandler != nil {
		if err := panelHandler.LoadAdminIPs(); err != nil {
			logger.Printf("panel admin IPs: using web.json only: %v", err)
		}
	}
	reloader.server = handler
	_ = reloader.Reload()

	httpServer := newHTTPServer(config.Listen, handler)
	servers := []*http.Server{httpServer}
	if config.TLS.Listen != "" {
		tlsServer, err := newTLSServer(config.TLS, handler, reloader.certificates)
		if err != nil {
			log.Fatalf("initialize TLS: %v", err)
		}
		servers = append(servers, tlsServer)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	hangup := make(chan os.Signal, 1)
	signal.Notify(hangup, syscall.SIGHUP)
	go func() {
		for range hangup {
			_ = reloader.Reload()
		}
	}()

	errorChannel := make(chan error, len(servers))
	go serve(httpServer, false, errorChannel, logger)
	if len(servers) == 2 {
		go serve(servers[1], true, errorChannel, logger)
	}

	select {
	case err := <-errorChannel:
		if !errors.Is(err, http.ErrServerClosed) {
			logger.Printf("server stopped: %v", err)
			stop()
		}
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, server := range servers {
		if err := server.Shutdown(shutdownCtx); err != nil {
			logger.Printf("graceful shutdown failed: %v", err)
		}
	}
}

func newHTTPServer(address string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              address,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
}

func newTLSServer(config webserver.TLS, handler http.Handler, store *webserver.CertificateStore) (*http.Server, error) {
	certificates := append([]webserver.TLSCertificate{{CertFile: config.CertFile, KeyFile: config.KeyFile}}, config.AdditionalCertificates...)
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if store != nil {
		tlsConfig.GetCertificate = store.GetCertificate
	}
	for index, certificate := range certificates {
		pair, err := tls.LoadX509KeyPair(certificate.CertFile, certificate.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("load TLS certificate %d: %w", index, err)
		}
		tlsConfig.Certificates = append(tlsConfig.Certificates, pair)
	}
	server := newHTTPServer(config.Listen, handler)
	server.TLSConfig = tlsConfig
	return server, nil
}

func serve(server *http.Server, useTLS bool, errChan chan<- error, logger *log.Logger) {
	logger.Printf("listening on %s", server.Addr)
	var err error
	if useTLS {
		err = server.ListenAndServeTLS("", "")
	} else {
		err = server.ListenAndServe()
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		errChan <- err
	}
}

func panelSites(sites []webserver.Site) []panel.Site {
	result := make([]panel.Site, 0, len(sites))
	for _, site := range sites {
		result = append(result, panel.Site{
			Hosts:        site.Hosts,
			Root:         site.Root,
			PHPFpmSocket: site.PHPFpmSocket,
		})
	}
	return result
}

func firstFpmSocket(sites []webserver.Site) string {
	for _, site := range sites {
		if site.PHPFpmSocket != "" {
			return site.PHPFpmSocket
		}
	}
	return ""
}

func certificateFiles(config webserver.TLS) []string {
	if config.CertFile == "" {
		return nil
	}
	files := []string{config.CertFile}
	for _, certificate := range config.AdditionalCertificates {
		files = append(files, certificate.CertFile)
	}
	return files
}

func hashPassword() {
	input, err := io.ReadAll(io.LimitReader(os.Stdin, 74))
	if err != nil {
		fmt.Fprintf(os.Stderr, "read password: %v\n", err)
		os.Exit(1)
	}
	password := strings.TrimRight(string(input), "\r\n")
	hash, err := panel.HashPassword([]byte(password))
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		os.Exit(1)
	}
	if _, err := os.Stdout.Write(append(hash, '\n')); err != nil {
		fmt.Fprintf(os.Stderr, "write password hash: %v\n", err)
		os.Exit(1)
	}
}
