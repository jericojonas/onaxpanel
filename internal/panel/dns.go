package panel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

var dnsTokenPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{16,256}$`)
var dnsLabelPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
var dnsRecordNamePattern = regexp.MustCompile(`^[A-Za-z0-9_.*@-]+$`)

type digitalOceanDNS struct {
	dir     string
	baseURL string
	client  *http.Client
}

type dnsRecord struct {
	ID       int64  `json:"id,omitempty"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Data     string `json:"data"`
	TTL      int    `json:"ttl"`
	Priority *int   `json:"priority,omitempty"`
}

type dnsRecordInput struct {
	Domain   string `json:"domain"`
	ID       int64  `json:"id,omitempty"`
	Type     string `json:"type"`
	Name     string `json:"name"`
	Data     string `json:"data"`
	TTL      int    `json:"ttl"`
	Priority *int   `json:"priority,omitempty"`
}

type dnsProviderError struct{ status int }

func (e dnsProviderError) Error() string {
	return fmt.Sprintf("DigitalOcean DNS returned HTTP %d", e.status)
}

func newDigitalOceanDNS(dir string) *digitalOceanDNS {
	return &digitalOceanDNS{
		dir:     dir,
		baseURL: "https://api.digitalocean.com",
		client: &http.Client{
			Timeout:       20 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport: &http.Transport{
				DialContext:         (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
				ForceAttemptHTTP2:   true,
				TLSHandshakeTimeout: 5 * time.Second,
				IdleConnTimeout:     30 * time.Second,
			},
		},
	}
}

func (d *digitalOceanDNS) token() (string, error) {
	file, err := os.Open(filepath.Join(d.dir, "token"))
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 257 {
		return "", errors.New("DNS token must be a private regular file")
	}
	data, err := io.ReadAll(io.LimitReader(file, 258))
	if err != nil {
		return "", err
	}
	token := strings.TrimSuffix(string(data), "\n")
	if !dnsTokenPattern.MatchString(token) {
		return "", errors.New("invalid DNS token file")
	}
	return token, nil
}

func (d *digitalOceanDNS) saveToken(token string) error {
	if err := os.MkdirAll(d.dir, 0700); err != nil {
		return err
	}
	info, err := os.Stat(d.dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return errors.New("DNS credentials directory must be private")
	}
	return replacePrivateFile(filepath.Join(d.dir, "token"), []byte(token))
}

func (d *digitalOceanDNS) call(ctx context.Context, token, method, path string, input, output any) error {
	var body io.Reader
	if input != nil {
		data, err := json.Marshal(input)
		if err != nil {
			return err
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, d.baseURL+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return dnsProviderError{status: resp.StatusCode}
	}
	if output != nil {
		decoder := json.NewDecoder(io.LimitReader(resp.Body, 2<<20))
		if err := decoder.Decode(output); err != nil {
			return fmt.Errorf("decode DNS response: %w", err)
		}
	}
	return nil
}

func (d *digitalOceanDNS) list(ctx context.Context, token, path, key string) ([]json.RawMessage, error) {
	result := make([]json.RawMessage, 0)
	for page := 1; page <= 25; page++ {
		var response struct {
			Domains []json.RawMessage `json:"domains"`
			Records []json.RawMessage `json:"domain_records"`
			Links   struct {
				Pages struct {
					Next string `json:"next"`
				} `json:"pages"`
			} `json:"links"`
			Meta struct {
				Total *int `json:"total"`
			} `json:"meta"`
		}
		if err := d.call(ctx, token, http.MethodGet, path+"?per_page=200&page="+strconv.Itoa(page), nil, &response); err != nil {
			return nil, err
		}
		items := response.Domains
		if key == "domain_records" {
			items = response.Records
		}
		if items == nil || response.Meta.Total == nil || *response.Meta.Total < 0 {
			return nil, errors.New("DNS response does not contain the expected list")
		}
		result = append(result, items...)
		if response.Links.Pages.Next == "" {
			if len(result) < *response.Meta.Total {
				return nil, errors.New("DNS response is incomplete")
			}
			return result, nil
		}
	}
	return nil, errors.New("DNS response exceeds pagination limit")
}

func validDNSZone(domain string) bool {
	if domain != strings.ToLower(domain) || len(domain) > 253 {
		return false
	}
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if !dnsLabelPattern.MatchString(label) {
			return false
		}
	}
	return true
}

func (r dnsRecordInput) valid() bool {
	if !validDNSZone(r.Domain) || len(r.Name) == 0 || len(r.Name) > 253 ||
		!dnsRecordNamePattern.MatchString(r.Name) || len(r.Data) == 0 || len(r.Data) > 2048 ||
		strings.ContainsAny(r.Data, "\r\n\x00") || r.TTL < 30 || r.TTL > 2147483647 {
		return false
	}
	switch r.Type {
	case "A":
		ip := net.ParseIP(r.Data)
		return ip != nil && ip.To4() != nil && r.Priority == nil
	case "AAAA":
		ip := net.ParseIP(r.Data)
		return ip != nil && ip.To4() == nil && r.Priority == nil
	case "CNAME", "TXT":
		return r.Priority == nil
	case "MX":
		return r.Priority != nil && *r.Priority >= 0 && *r.Priority <= 65535
	default:
		return false
	}
}

func (h *Handler) dnsFailure(w http.ResponseWriter, err error) {
	var provider dnsProviderError
	if errors.As(err, &provider) {
		switch provider.status {
		case http.StatusUnauthorized:
			h.writeError(w, http.StatusBadGateway, "Token DigitalOcean tidak valid atau kedaluwarsa.")
		case http.StatusForbidden:
			h.writeError(w, http.StatusBadGateway, "Token DigitalOcean tidak memiliki izin DNS yang diperlukan.")
		case http.StatusTooManyRequests:
			h.writeError(w, http.StatusBadGateway, "Batas permintaan DigitalOcean tercapai. Coba lagi nanti.")
		default:
			h.writeError(w, http.StatusBadGateway, fmt.Sprintf("Permintaan DNS ditolak DigitalOcean (HTTP %d).", provider.status))
		}
		return
	}
	h.logger.Printf("DigitalOcean DNS request failed: %v", err)
	h.writeError(w, http.StatusBadGateway, "DigitalOcean DNS tidak dapat dihubungi atau memberikan respons tidak valid.")
}

func (h *Handler) handleDNS(w http.ResponseWriter, r *http.Request) {
	if h.config.DNSCredentialsDir == "" {
		h.writeError(w, http.StatusServiceUnavailable, "Integrasi DNS belum diaktifkan.")
		return
	}
	h.mu.Lock()
	mfaEnabled := h.mfa.Enabled
	h.mu.Unlock()
	if !mfaEnabled {
		h.writeError(w, http.StatusForbidden, "Aktifkan autentikasi dua faktor terlebih dahulu.")
		return
	}
	switch r.URL.Path {
	case "/api/dns/status":
		if r.Method != http.MethodGet {
			h.methodNotAllowed(w, http.MethodGet)
			return
		}
		_, err := h.dns.token()
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			h.logger.Printf("read DNS token: %v", err)
			h.writeError(w, http.StatusInternalServerError, "Penyimpanan token DNS tidak dapat dibaca.")
			return
		}
		h.writeJSON(w, http.StatusOK, map[string]bool{"configured": err == nil})
	case "/api/dns/token":
		h.setDNSToken(w, r)
	case "/api/dns/zones":
		h.dnsZones(w, r)
	case "/api/dns/records":
		h.dnsRecords(w, r)
	}
}

func (h *Handler) setDNSToken(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		h.methodNotAllowed(w, http.MethodPost)
		return
	}
	ip := clientIP(r.RemoteAddr)
	now := h.now()
	if h.tooManyLoginAttempts(ip, now) {
		h.writeError(w, http.StatusTooManyRequests, "Terlalu banyak percobaan. Coba lagi nanti.")
		return
	}
	var input struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &input) || !dnsTokenPattern.MatchString(input.Token) {
		h.writeError(w, http.StatusBadRequest, "Format token tidak valid.")
		return
	}
	h.mu.Lock()
	hash := append([]byte(nil), h.password...)
	h.mu.Unlock()
	if bcrypt.CompareHashAndPassword(hash, []byte(input.Password)) != nil {
		h.recordLoginFailure(ip, now)
		h.writeError(w, http.StatusUnauthorized, "Kata sandi salah.")
		return
	}
	var check struct {
		Domains []json.RawMessage `json:"domains"`
	}
	if err := h.dns.call(r.Context(), input.Token, http.MethodGet, "/v2/domains?per_page=1", nil, &check); err != nil {
		h.dnsFailure(w, err)
		return
	}
	if check.Domains == nil {
		h.dnsFailure(w, errors.New("DNS response does not contain domains"))
		return
	}
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		h.writeError(w, http.StatusUnauthorized, "Silakan masuk kembali.")
		return
	}
	session := sha256.Sum256([]byte(cookie.Value))
	h.mu.Lock()
	expires, valid := h.sessions[session]
	if !valid || !expires.After(h.now()) || !h.mfa.Enabled || subtle.ConstantTimeCompare(hash, h.password) != 1 {
		h.mu.Unlock()
		h.writeError(w, http.StatusUnauthorized, "Silakan masuk kembali.")
		return
	}
	err = h.dns.saveToken(input.Token)
	h.mu.Unlock()
	if err != nil {
		h.logger.Printf("save DNS token: %v", err)
		h.writeError(w, http.StatusInternalServerError, "Token DNS tidak dapat disimpan.")
		return
	}
	h.clearLoginFailures(ip)
	h.logger.Printf("panel DNS token updated: user=%q remote=%q", h.config.Username, ip)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) dnsZones(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost && r.Method != http.MethodDelete {
		h.methodNotAllowed(w, "GET, POST, DELETE")
		return
	}
	token, err := h.dns.token()
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			h.logger.Printf("read DNS token: %v", err)
		}
		h.writeError(w, http.StatusServiceUnavailable, "Token DNS belum tersedia atau tidak dapat dibaca.")
		return
	}
	if r.Method == http.MethodGet {
		items, err := h.dns.list(r.Context(), token, "/v2/domains", "domains")
		if err != nil {
			h.dnsFailure(w, err)
			return
		}
		h.writeJSON(w, http.StatusOK, map[string]any{"domains": items})
		return
	}
	var input struct {
		Name    string `json:"name"`
		Confirm string `json:"confirm,omitempty"`
	}
	if !decodeJSON(w, r, &input) || !validDNSZone(input.Name) {
		h.writeError(w, http.StatusBadRequest, "Nama domain tidak valid.")
		return
	}
	if r.Method == http.MethodDelete {
		h.deleteDNSZone(w, r, token, input.Name, input.Confirm)
		return
	}
	if err := h.dns.call(r.Context(), token, http.MethodPost, "/v2/domains", input, nil); err != nil {
		h.dnsFailure(w, err)
		return
	}
	h.logger.Printf("panel DNS zone created: user=%q remote=%q domain=%q", h.config.Username, clientIP(r.RemoteAddr), input.Name)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) deleteDNSZone(w http.ResponseWriter, r *http.Request, token, name, confirm string) {
	if confirm != name {
		h.writeError(w, http.StatusBadRequest, "Ketik ulang nama domain untuk konfirmasi.")
		return
	}
	panelHost := strings.ToLower(strings.TrimSuffix(h.config.Host, "."))
	if panelHost == name || strings.HasSuffix(panelHost, "."+name) {
		h.writeError(w, http.StatusConflict, "Zona ini dipakai oleh alamat panel dan tidak dapat dihapus dari panel.")
		return
	}
	err := h.dns.call(r.Context(), token, http.MethodDelete, "/v2/domains/"+url.PathEscape(name), nil, nil)
	h.audit(r, principal{}, "dns.zone.delete", name, outcomeOf(err))
	if err != nil {
		h.dnsFailure(w, err)
		return
	}
	h.logger.Printf("panel DNS zone deleted: user=%q remote=%q domain=%q", h.config.Username, clientIP(r.RemoteAddr), name)
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) dnsRecords(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost && r.Method != http.MethodPatch && r.Method != http.MethodDelete {
		h.methodNotAllowed(w, "GET, POST, PATCH, DELETE")
		return
	}
	token, err := h.dns.token()
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			h.logger.Printf("read DNS token: %v", err)
		}
		h.writeError(w, http.StatusServiceUnavailable, "Token DNS belum tersedia atau tidak dapat dibaca.")
		return
	}
	if r.Method == http.MethodGet {
		domain := r.URL.Query().Get("domain")
		if !validDNSZone(domain) {
			h.writeError(w, http.StatusBadRequest, "Nama domain tidak valid.")
			return
		}
		items, err := h.dns.list(r.Context(), token, "/v2/domains/"+url.PathEscape(domain)+"/records", "domain_records")
		if err != nil {
			h.dnsFailure(w, err)
			return
		}
		h.writeJSON(w, http.StatusOK, map[string]any{"records": items})
		return
	}
	var input dnsRecordInput
	if !decodeJSON(w, r, &input) || !validDNSZone(input.Domain) ||
		(r.Method != http.MethodDelete && !input.valid()) ||
		(r.Method != http.MethodPost && input.ID <= 0) {
		h.writeError(w, http.StatusBadRequest, "Data record DNS tidak valid.")
		return
	}
	path := "/v2/domains/" + url.PathEscape(input.Domain) + "/records"
	if r.Method != http.MethodPost {
		path += "/" + strconv.FormatInt(input.ID, 10)
		var existing struct {
			Record dnsRecord `json:"domain_record"`
		}
		if err := h.dns.call(r.Context(), token, http.MethodGet, path, nil, &existing); err != nil {
			h.dnsFailure(w, err)
			return
		}
		if existing.Record.ID != input.ID || !editableDNSType(existing.Record.Type) {
			h.writeError(w, http.StatusForbidden, "Jenis record ini tidak dapat diubah dari panel.")
			return
		}
	}
	var payload any
	if r.Method != http.MethodDelete {
		payload = dnsRecord{Type: input.Type, Name: input.Name, Data: input.Data, TTL: input.TTL, Priority: input.Priority}
	}
	if err := h.dns.call(r.Context(), token, r.Method, path, payload, nil); err != nil {
		h.dnsFailure(w, err)
		return
	}
	h.logger.Printf("panel DNS record changed: user=%q remote=%q domain=%q method=%q id=%d", h.config.Username, clientIP(r.RemoteAddr), input.Domain, r.Method, input.ID)
	w.WriteHeader(http.StatusNoContent)
}

func editableDNSType(recordType string) bool {
	switch recordType {
	case "A", "AAAA", "CNAME", "MX", "TXT":
		return true
	default:
		return false
	}
}
