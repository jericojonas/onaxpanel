package panel

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/bcrypt"
)

const mfaEnrollmentLifetime = 10 * time.Minute

type mfaState struct {
	Enabled  bool
	Secret   string
	LastStep int64
}

type mfaStateFile struct {
	Version  int    `json:"version"`
	Enabled  *bool  `json:"enabled"`
	Secret   string `json:"secret,omitempty"`
	LastStep *int64 `json:"last_step,omitempty"`
}

type pendingMFA struct {
	secret    string
	expiresAt time.Time
}

func readMFAState(path string) (mfaState, error) {
	file, err := os.Open(path)
	if err != nil {
		return mfaState{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return mfaState{}, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 4096 {
		return mfaState{}, fmt.Errorf("MFA state must be a regular file with mode 0600")
	}
	var stored mfaStateFile
	decoder := json.NewDecoder(io.LimitReader(file, 4096))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&stored); err != nil {
		return mfaState{}, fmt.Errorf("decode MFA state: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return mfaState{}, fmt.Errorf("MFA state must contain one JSON value")
	}
	if stored.Version != 1 || stored.Enabled == nil {
		return mfaState{}, fmt.Errorf("invalid MFA state version or status")
	}
	if !*stored.Enabled {
		if stored.Secret != "" || stored.LastStep != nil {
			return mfaState{}, fmt.Errorf("disabled MFA state contains unexpected data")
		}
		return mfaState{}, nil
	}
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(stored.Secret)
	if err != nil || len(secret) < 20 || stored.LastStep == nil || *stored.LastStep < 0 {
		return mfaState{}, fmt.Errorf("invalid enabled MFA state")
	}
	return mfaState{Enabled: true, Secret: stored.Secret, LastStep: *stored.LastStep}, nil
}

func writeMFAState(path string, state mfaState) error {
	stored := mfaStateFile{Version: 1, Enabled: &state.Enabled}
	if state.Enabled {
		stored.Secret = state.Secret
		stored.LastStep = &state.LastStep
	}
	data, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	return replacePrivateFile(path, data)
}

func (h *Handler) sessionInfo() sessionResponse {
	h.mu.Lock()
	defer h.mu.Unlock()
	return sessionResponse{Username: h.config.Username, MFAAvailable: h.config.MFAStateFile != "", MFAEnabled: h.mfa.Enabled, ServiceManagement: h.config.ServiceManagement}
}

func (h *Handler) setupMFA(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r.RemoteAddr)
	now := h.now()
	if h.tooManyLoginAttempts(ip, now) {
		h.writeError(w, http.StatusTooManyRequests, "Terlalu banyak percobaan. Coba lagi nanti.")
		return
	}
	var input struct {
		Password string `json:"password"`
	}
	if !decodeJSON(w, r, &input) {
		h.writeError(w, http.StatusBadRequest, "Format permintaan tidak valid.")
		return
	}
	if h.config.MFAStateFile == "" {
		h.writeError(w, http.StatusServiceUnavailable, "Autentikasi dua faktor belum tersedia.")
		return
	}
	if h.config.InitialPasswordFile != "" {
		if _, err := os.Stat(h.config.InitialPasswordFile); err == nil {
			h.writeError(w, http.StatusConflict, "Ganti kata sandi awal sebelum mengaktifkan autentikasi dua faktor.")
			return
		} else if !errors.Is(err, os.ErrNotExist) {
			h.logger.Printf("check initial password file: %v", err)
			h.writeError(w, http.StatusInternalServerError, "Status kata sandi awal tidak dapat diperiksa.")
			return
		}
	}
	h.mu.Lock()
	hash := append([]byte(nil), h.password...)
	h.mu.Unlock()
	if bcrypt.CompareHashAndPassword(hash, []byte(input.Password)) != nil {
		h.recordLoginFailure(ip, now)
		h.writeError(w, http.StatusUnauthorized, "Kata sandi salah.")
		return
	}
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "NusaPanel", AccountName: h.config.Username, SecretSize: 20})
	if err != nil {
		h.logger.Printf("generate MFA secret: %v", err)
		h.writeError(w, http.StatusInternalServerError, "Autentikator tidak dapat disiapkan.")
		return
	}
	qr, err := key.Image(256, 256)
	if err != nil {
		h.logger.Printf("generate MFA QR code: %v", err)
		h.writeError(w, http.StatusInternalServerError, "Kode QR autentikator tidak dapat dibuat.")
		return
	}
	var image bytes.Buffer
	if err := png.Encode(&image, qr); err != nil {
		h.logger.Printf("encode MFA QR code: %v", err)
		h.writeError(w, http.StatusInternalServerError, "Kode QR autentikator tidak dapat dibuat.")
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
	if !valid || !expires.After(h.now()) || subtle.ConstantTimeCompare(hash, h.password) != 1 {
		h.mu.Unlock()
		h.writeError(w, http.StatusUnauthorized, "Silakan masuk kembali.")
		return
	}
	if h.mfa.Enabled {
		h.mu.Unlock()
		h.writeError(w, http.StatusConflict, "Autentikasi dua faktor sudah aktif.")
		return
	}
	h.pendingMFA[session] = pendingMFA{secret: key.Secret(), expiresAt: h.now().Add(mfaEnrollmentLifetime)}
	h.mu.Unlock()
	h.clearLoginFailures(ip)
	h.writeJSON(w, http.StatusOK, map[string]string{
		"secret": key.Secret(),
		"qr_png": base64.StdEncoding.EncodeToString(image.Bytes()),
	})
}

func (h *Handler) confirmMFA(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r.RemoteAddr)
	now := h.now()
	if h.tooManyLoginAttempts(ip, now) {
		h.writeError(w, http.StatusTooManyRequests, "Terlalu banyak percobaan. Coba lagi nanti.")
		return
	}
	var input struct {
		Code string `json:"code"`
	}
	if !decodeJSON(w, r, &input) {
		h.writeError(w, http.StatusBadRequest, "Format permintaan tidak valid.")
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
	pending, exists := h.pendingMFA[session]
	if !valid || !expires.After(now) || h.mfa.Enabled || !exists || !pending.expiresAt.After(now) {
		delete(h.pendingMFA, session)
		h.mu.Unlock()
		h.writeError(w, http.StatusConflict, "Pengaturan autentikator kedaluwarsa. Mulai kembali.")
		return
	}
	step, validCode, err := validateMFACode(pending.secret, input.Code, now, -1)
	if err != nil {
		h.mu.Unlock()
		h.logger.Printf("validate MFA enrollment: %v", err)
		h.writeError(w, http.StatusInternalServerError, "Kode autentikator tidak dapat diperiksa.")
		return
	}
	if !validCode {
		h.mu.Unlock()
		h.recordLoginFailure(ip, now)
		h.writeError(w, http.StatusUnauthorized, "Kode autentikator salah.")
		return
	}
	state := mfaState{Enabled: true, Secret: pending.secret, LastStep: step}
	if err := writeMFAState(h.config.MFAStateFile, state); err != nil {
		h.mu.Unlock()
		h.logger.Printf("save MFA enrollment: %v", err)
		h.writeError(w, http.StatusInternalServerError, "Autentikasi dua faktor tidak dapat disimpan.")
		return
	}
	h.mfa = state
	clear(h.sessions)
	clear(h.sessionUser)
	clear(h.pendingMFA)
	h.mu.Unlock()
	h.clearLoginFailures(ip)
	h.deleteSession(w, r)
	w.WriteHeader(http.StatusNoContent)
}

func validateMFACode(secret, code string, now time.Time, lastStep int64) (int64, bool, error) {
	if len(code) != 6 {
		return 0, false, nil
	}
	for _, digit := range code {
		if digit < '0' || digit > '9' {
			return 0, false, nil
		}
		if lastStep >= 0 {
			previous, err := totp.GenerateCode(secret, time.Unix(lastStep*30, 0))
			if err != nil {
				return 0, false, err
			}
			if subtle.ConstantTimeCompare([]byte(code), []byte(previous)) == 1 {
				return 0, false, nil
			}
		}
	}
	currentStep := now.Unix() / 30
	for _, offset := range []int64{0, -1, 1} {
		step := currentStep + offset
		if step <= lastStep {
			continue
		}
		valid, err := totp.ValidateCustom(code, secret, time.Unix(step*30, 0), totp.ValidateOpts{
			Period: 30, Skew: 0, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1,
		})
		if err != nil {
			return 0, false, err
		}
		if valid {
			return step, true, nil
		}
	}
	return 0, false, nil
}
