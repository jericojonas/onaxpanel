package panel

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os/exec"
	"strings"
	"time"
)

type unitStatus struct {
	ActiveState string `json:"active_state"`
	Result      string `json:"result"`
	LastExit    string `json:"last_exit"`
}

func readUnitStatus(unit string) (unitStatus, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "/usr/bin/systemctl", "show", unit,
		"--property=ActiveState", "--property=Result", "--property=ExecMainExitTimestamp").Output()
	if err != nil {
		return unitStatus{}, fmt.Errorf("read %s status: %w", unit, err)
	}
	values := make(map[string]string)
	for _, line := range strings.Split(strings.TrimSpace(string(output)), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if ok {
			values[key] = value
		}
	}
	if values["ActiveState"] == "" || values["Result"] == "" {
		return unitStatus{}, errors.New("incomplete systemd service status")
	}
	return unitStatus{ActiveState: values["ActiveState"], Result: values["Result"], LastExit: values["ExecMainExitTimestamp"]}, nil
}

var restartableUnits = map[string]string{
	"php":     "php8.3-fpm.service",
	"mariadb": "mariadb.service",
}

func restartSystemdUnit(unit string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "/usr/bin/systemctl", "--no-ask-password", "restart", unit).CombinedOutput()
	if err != nil {
		return fmt.Errorf("restart %s: %w: %s", unit, err, output)
	}
	return nil
}

func (h *Handler) restartService(w http.ResponseWriter, r *http.Request) {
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
	var input struct {
		Service string `json:"service"`
	}
	if !decodeJSON(w, r, &input) {
		h.writeError(w, http.StatusBadRequest, "Format permintaan tidak valid.")
		return
	}
	unit, ok := restartableUnits[input.Service]
	if !ok {
		h.writeError(w, http.StatusBadRequest, "Layanan tidak dapat dimulai ulang dari panel.")
		return
	}
	if !h.serviceMu.TryLock() {
		h.writeError(w, http.StatusConflict, "Tindakan layanan lain sedang berjalan.")
		return
	}
	defer h.serviceMu.Unlock()
	h.logger.Printf("panel service restart requested: user=%q remote=%q unit=%q", h.config.Username, clientIP(r.RemoteAddr), unit)
	if err := h.restartUnit(unit); err != nil {
		h.logger.Printf("panel service restart failed: unit=%q error=%v", unit, err)
		h.writeError(w, http.StatusBadGateway, "Layanan tidak dapat dimulai ulang. Periksa log VPS.")
		return
	}
	h.logger.Printf("panel service restart succeeded: unit=%q", unit)
	w.WriteHeader(http.StatusNoContent)
}
