package panel

import (
	"context"
	"fmt"
	"net/http"
	"os/exec"
	"time"
)

func readBackupStatus() (unitStatus, error) {
	return readUnitStatus("nusapanel-backup.service")
}

func startBackup() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "/usr/bin/systemctl", "--no-ask-password", "--no-block", "start", "nusapanel-backup.service").CombinedOutput()
	if err != nil {
		return fmt.Errorf("start backup service: %w: %s", err, output)
	}
	return nil
}

func (h *Handler) handleBackup(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		status, err := h.backupStatus()
		if err != nil {
			h.logger.Printf("read backup status: %v", err)
			h.writeError(w, http.StatusServiceUnavailable, "Status backup tidak dapat dibaca.")
			return
		}
		h.writeJSON(w, http.StatusOK, status)
		return
	}
	if r.Method != http.MethodPost {
		h.methodNotAllowed(w, "GET, POST")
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
	if !h.serviceMu.TryLock() {
		h.writeError(w, http.StatusConflict, "Tindakan layanan lain sedang berjalan.")
		return
	}
	defer h.serviceMu.Unlock()
	status, err := h.backupStatus()
	if err != nil {
		h.logger.Printf("read backup status: %v", err)
		h.writeError(w, http.StatusServiceUnavailable, "Status backup tidak dapat dibaca.")
		return
	}
	if status.ActiveState != "inactive" && status.ActiveState != "failed" {
		h.writeError(w, http.StatusConflict, "Backup sedang berjalan atau belum siap dimulai.")
		return
	}
	h.logger.Printf("panel backup requested: user=%q remote=%q", h.config.Username, clientIP(r.RemoteAddr))
	if err := h.startBackup(); err != nil {
		h.logger.Printf("start backup service: %v", err)
		h.writeError(w, http.StatusBadGateway, "Backup tidak dapat dimulai. Periksa log VPS.")
		return
	}
	h.writeJSON(w, http.StatusAccepted, map[string]string{"status": "requested"})
}
