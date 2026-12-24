package panel

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"time"
)

type certificateStatus struct {
	Domains   []string  `json:"domains"`
	NotBefore time.Time `json:"not_before"`
	NotAfter  time.Time `json:"not_after"`
}

func readCertificate(path string) (certificateStatus, error) {
	file, err := os.Open(path)
	if err != nil {
		return certificateStatus{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return certificateStatus{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > 2<<20 {
		return certificateStatus{}, errors.New("certificate file is not a regular file or is too large")
	}
	data, err := io.ReadAll(io.LimitReader(file, 2<<20))
	if err != nil {
		return certificateStatus{}, err
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return certificateStatus{}, errors.New("certificate PEM is invalid")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return certificateStatus{}, err
	}
	return certificateStatus{Domains: append([]string{}, cert.DNSNames...), NotBefore: cert.NotBefore, NotAfter: cert.NotAfter}, nil
}

func readCertbotStatus() (unitStatus, error) {
	return readUnitStatus("certbot.service")
}

func startCertbotRenewal() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "/usr/bin/systemctl", "--no-ask-password", "--no-block", "start", "certbot.service").CombinedOutput()
	if err != nil {
		return fmt.Errorf("start certbot service: %w: %s", err, output)
	}
	return nil
}

func (h *Handler) handleTLS(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/tls" {
		if r.Method != http.MethodGet {
			h.methodNotAllowed(w, http.MethodGet)
			return
		}
		certificates := make([]certificateStatus, 0, len(h.config.CertificateFiles))
		for _, path := range h.config.CertificateFiles {
			cert, err := readCertificate(path)
			if err != nil {
				h.logger.Printf("read configured certificate %q: %v", path, err)
				h.writeError(w, http.StatusServiceUnavailable, "Sertifikat server tidak dapat dibaca.")
				return
			}
			certificates = append(certificates, cert)
		}
		status, err := h.certbotStatus()
		if err != nil {
			h.logger.Printf("read certbot status: %v", err)
			h.writeError(w, http.StatusServiceUnavailable, "Status perpanjangan sertifikat tidak dapat dibaca.")
			return
		}
		h.writeJSON(w, http.StatusOK, map[string]any{"certificates": certificates, "certbot": status})
		return
	}
	if r.Method != http.MethodPost {
		h.methodNotAllowed(w, http.MethodPost)
		return
	}
	if !h.config.ServiceManagement {
		h.writeError(w, http.StatusForbidden, "Pengelolaan layanan belum diaktifkan.")
		return
	}
	h.mu.Lock()
	mfaEnabled := h.mfa.Enabled
	h.mu.Unlock()
	if !mfaEnabled {
		h.writeError(w, http.StatusForbidden, "Aktifkan autentikasi dua faktor terlebih dahulu.")
		return
	}
	var input struct{}
	if !decodeJSON(w, r, &input) {
		h.writeError(w, http.StatusBadRequest, "Format permintaan tidak valid.")
		return
	}
	if err := h.startCertbot(); err != nil {
		h.logger.Printf("start certbot service: %v", err)
		h.writeError(w, http.StatusBadGateway, "Pemeriksaan sertifikat tidak dapat dimulai.")
		return
	}
	h.logger.Printf("panel certificate renewal requested: user=%q remote=%q", h.config.Username, clientIP(r.RemoteAddr))
	h.writeJSON(w, http.StatusAccepted, map[string]string{"status": "requested"})
}
