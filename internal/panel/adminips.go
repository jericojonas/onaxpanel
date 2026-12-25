package panel

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"unicode/utf8"
)

const maxAdminIPEntries = 64

type adminIPEntry struct {
	CIDR string `json:"cidr"`
	Note string `json:"note"`
}

type adminIPFile struct {
	Version int            `json:"version"`
	Entries []adminIPEntry `json:"entries"`
}

type adminIPResponse struct {
	Base      []string       `json:"base"`
	Entries   []adminIPEntry `json:"entries"`
	CurrentIP string         `json:"current_ip"`
}

// normalizeAdminCIDR accepts a bare IP or CIDR and rejects ranges so wide that
// the allowlist would effectively be disabled.
func normalizeAdminCIDR(value string) (*net.IPNet, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, errors.New("IP kosong")
	}
	if !strings.Contains(value, "/") {
		ip := net.ParseIP(value)
		if ip == nil {
			return nil, fmt.Errorf("%q bukan alamat IP yang valid", value)
		}
		if ip.To4() != nil {
			value += "/32"
		} else {
			value += "/128"
		}
	}
	ip, network, err := net.ParseCIDR(value)
	if err != nil {
		return nil, fmt.Errorf("%q bukan IP atau CIDR yang valid", value)
	}
	ones, _ := network.Mask.Size()
	if ip.To4() != nil && ones < 16 || ip.To4() == nil && ones < 48 {
		return nil, fmt.Errorf("%q terlalu luas (minimal /16 untuk IPv4, /48 untuk IPv6)", value)
	}
	return network, nil
}

func readAdminIPs(path string) ([]adminIPEntry, error) {
	if path == "" {
		return nil, nil
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var file adminIPFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	for _, entry := range file.Entries {
		if _, err := normalizeAdminCIDR(entry.CIDR); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	return file.Entries, nil
}

func adminCIDRs(entries []adminIPEntry) []string {
	cidrs := make([]string, 0, len(entries))
	for _, entry := range entries {
		cidrs = append(cidrs, entry.CIDR)
	}
	return cidrs
}

// LoadAdminIPs applies the stored panel-managed allowlist; call once at startup.
func (h *Handler) LoadAdminIPs() error {
	if h.config.ApplyAdminIPs == nil {
		return nil
	}
	entries, err := readAdminIPs(h.config.AdminIPsFile)
	if err != nil {
		return err
	}
	return h.config.ApplyAdminIPs(adminCIDRs(entries))
}

func ipInAny(ip net.IP, cidrs []string) bool {
	for _, cidr := range cidrs {
		if _, network, err := net.ParseCIDR(cidr); err == nil && network.Contains(ip) {
			return true
		}
	}
	return false
}

func (h *Handler) handleAdminIPs(w http.ResponseWriter, r *http.Request, actor principal) {
	if h.config.AdminIPsFile == "" || h.config.ApplyAdminIPs == nil {
		h.writeError(w, http.StatusNotFound, "Pengelolaan IP admin tidak tersedia.")
		return
	}
	current := clientIP(r.RemoteAddr)
	switch r.Method {
	case http.MethodGet:
		h.adminIPMu.Lock()
		entries, err := readAdminIPs(h.config.AdminIPsFile)
		h.adminIPMu.Unlock()
		if err != nil {
			h.logger.Printf("read admin IPs: %v", err)
			h.writeError(w, http.StatusServiceUnavailable, "Daftar IP admin tidak dapat dibaca.")
			return
		}
		if entries == nil {
			entries = []adminIPEntry{}
		}
		h.writeJSON(w, http.StatusOK, adminIPResponse{Base: h.config.BaseAdminIPs, Entries: entries, CurrentIP: current})
	case http.MethodPut:
		h.mu.Lock()
		mfaEnabled := h.mfa.Enabled
		h.mu.Unlock()
		if !mfaEnabled {
			h.writeError(w, http.StatusForbidden, "Aktifkan autentikasi dua faktor terlebih dahulu.")
			return
		}
		var input struct {
			Entries []adminIPEntry `json:"entries"`
		}
		if !decodeJSON(w, r, &input) {
			h.writeError(w, http.StatusBadRequest, "Format permintaan tidak valid.")
			return
		}
		if len(input.Entries) > maxAdminIPEntries {
			h.writeError(w, http.StatusBadRequest, fmt.Sprintf("Maksimal %d entri.", maxAdminIPEntries))
			return
		}
		seen := make(map[string]bool)
		entries := make([]adminIPEntry, 0, len(input.Entries))
		for _, entry := range input.Entries {
			network, err := normalizeAdminCIDR(entry.CIDR)
			if err != nil {
				h.writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			note := strings.TrimSpace(entry.Note)
			if utf8.RuneCountInString(note) > 64 || strings.ContainsAny(note, "\r\n\t") {
				h.writeError(w, http.StatusBadRequest, "Keterangan maksimal 64 karakter satu baris.")
				return
			}
			cidr := network.String()
			if seen[cidr] {
				continue
			}
			seen[cidr] = true
			entries = append(entries, adminIPEntry{CIDR: cidr, Note: note})
		}
		ip := net.ParseIP(current)
		if !ipInAny(ip, h.config.BaseAdminIPs) && !ipInAny(ip, adminCIDRs(entries)) {
			h.writeError(w, http.StatusConflict, fmt.Sprintf("IP Anda saat ini (%s) tidak ada di daftar baru; perubahan ditolak agar Anda tidak terkunci.", current))
			return
		}
		h.adminIPMu.Lock()
		defer h.adminIPMu.Unlock()
		data, err := json.MarshalIndent(adminIPFile{Version: 1, Entries: entries}, "", "  ")
		if err == nil {
			err = replacePrivateFile(h.config.AdminIPsFile, data)
		}
		if err == nil {
			err = h.config.ApplyAdminIPs(adminCIDRs(entries))
		}
		if err != nil {
			h.logger.Printf("save admin IPs: %v", err)
			h.audit(r, actor, "admin_ips.update", strings.Join(adminCIDRs(entries), " "), "error")
			h.writeError(w, http.StatusInternalServerError, "Daftar IP admin gagal disimpan.")
			return
		}
		h.audit(r, actor, "admin_ips.update", strings.Join(adminCIDRs(entries), " "), "ok")
		h.writeJSON(w, http.StatusOK, adminIPResponse{Base: h.config.BaseAdminIPs, Entries: entries, CurrentIP: current})
	default:
		h.methodNotAllowed(w, "GET, PUT")
	}
}
