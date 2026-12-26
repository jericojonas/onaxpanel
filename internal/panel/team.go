package panel

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"math/big"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/bcrypt"

	"nusapanel/internal/managed"
)

const (
	maxTeamUsers      = 50
	maxAuditFileBytes = 5 << 20
	auditReadBytes    = 1 << 20
)

var teamUsernamePattern = regexp.MustCompile(`^[a-z][a-z0-9._-]{2,31}$`)

type teamUser struct {
	Username     string    `json:"username"`
	PasswordHash string    `json:"password_hash"`
	MFASecret    string    `json:"mfa_secret"`
	LastStep     int64     `json:"last_step"`
	Sites        []string  `json:"sites"`
	Denied       []string  `json:"denied,omitempty"`
	Disabled     bool      `json:"disabled"`
	CreatedAt    time.Time `json:"created_at"`
}

// memberFeatures are the per-site features that can be withheld from a member.
var memberFeatures = []string{"files", "database", "ssl", "backup", "settings", "logs"}

func validFeatures(list []string) ([]string, bool) {
	seen := map[string]bool{}
	out := []string{}
	for _, feature := range list {
		known := false
		for _, candidate := range memberFeatures {
			known = known || candidate == feature
		}
		if !known {
			return nil, false
		}
		if !seen[feature] {
			seen[feature] = true
			out = append(out, feature)
		}
	}
	sort.Strings(out)
	return out, true
}

type teamFile struct {
	Version int        `json:"version"`
	Users   []teamUser `json:"users"`
}

type teamUserView struct {
	Username  string    `json:"username"`
	Sites     []string  `json:"sites"`
	Denied    []string  `json:"denied"`
	Disabled  bool      `json:"disabled"`
	CreatedAt time.Time `json:"created_at"`
}

// principal identifies the authenticated user. An empty member name means the
// configured owner account.
type principal struct {
	Member string
	Sites  []string
	Denied []string
}

// can reports whether the principal may use a per-site feature.
func (p principal) can(feature string) bool {
	for _, denied := range p.Denied {
		if denied == feature {
			return false
		}
	}
	return true
}

func (p principal) owner() bool { return p.Member == "" }

func (p principal) actor(owner string) string {
	if p.owner() {
		return owner
	}
	return p.Member
}

func (p principal) canAccess(site string) bool {
	if p.owner() {
		return true
	}
	for _, allowed := range p.Sites {
		if allowed == site {
			return true
		}
	}
	return false
}

func readTeam(path string) (teamFile, error) {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return teamFile{Version: 1}, nil
	}
	if err != nil {
		return teamFile{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return teamFile{}, err
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return teamFile{}, fmt.Errorf("team file must be a regular file with mode 0600")
	}
	var team teamFile
	if err := json.NewDecoder(io.LimitReader(file, 1<<20)).Decode(&team); err != nil {
		return teamFile{}, err
	}
	return team, nil
}

func writeTeam(path string, team teamFile) error {
	team.Version = 1
	sort.Slice(team.Users, func(i, j int) bool { return team.Users[i].Username < team.Users[j].Username })
	data, err := json.MarshalIndent(team, "", "  ")
	if err != nil {
		return err
	}
	return replacePrivateFile(path, append(data, '\n'))
}

func (t teamFile) find(username string) int {
	for index, user := range t.Users {
		if user.Username == username {
			return index
		}
	}
	return -1
}

// principalFor returns the principal of an already authenticated request.
func (h *Handler) principalFor(r *http.Request) principal {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return principal{Member: "\x00invalid"}
	}
	key := sha256.Sum256([]byte(cookie.Value))
	h.mu.Lock()
	member, ok := h.sessionUser[key]
	h.mu.Unlock()
	if !ok {
		return principal{}
	}
	h.teamMu.Lock()
	defer h.teamMu.Unlock()
	team, err := readTeam(h.config.UsersFile)
	if err != nil {
		return principal{Member: "\x00invalid"}
	}
	index := team.find(member)
	if index < 0 || team.Users[index].Disabled {
		return principal{Member: "\x00invalid"}
	}
	return principal{Member: member, Sites: append([]string(nil), team.Users[index].Sites...), Denied: append([]string(nil), team.Users[index].Denied...)}
}

// hasMemberSession reports whether the request carries a live member session.
func (h *Handler) hasMemberSession(r *http.Request) bool {
	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return false
	}
	key := sha256.Sum256([]byte(cookie.Value))
	h.mu.Lock()
	defer h.mu.Unlock()
	_, member := h.sessionUser[key]
	return member
}

func (h *Handler) dropMemberSessions(username string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for session, member := range h.sessionUser {
		if member == username {
			delete(h.sessions, session)
			delete(h.sessionUser, session)
			delete(h.pendingMFA, session)
		}
	}
}

// memberLogin verifies a team member. It returns false for any failure so the
// caller can respond with one generic message.
func (h *Handler) memberLogin(username, password, code string, now time.Time) (bool, error) {
	h.teamMu.Lock()
	defer h.teamMu.Unlock()
	team, err := readTeam(h.config.UsersFile)
	if err != nil {
		return false, err
	}
	index := team.find(username)
	if index < 0 {
		bcrypt.CompareHashAndPassword(dummyHash, []byte(password))
		return false, nil
	}
	user := team.Users[index]
	if bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)) != nil || user.Disabled {
		return false, nil
	}
	step, valid, err := validateMFACode(user.MFASecret, code, now, user.LastStep)
	if err != nil || !valid {
		return false, err
	}
	team.Users[index].LastStep = step
	if err := writeTeam(h.config.UsersFile, team); err != nil {
		return false, err
	}
	return true, nil
}

var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("nusapanel-dummy-password"), bcrypt.DefaultCost)

func randomPassword() (string, error) {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789"
	var builder strings.Builder
	for i := 0; i < 20; i++ {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", err
		}
		builder.WriteByte(alphabet[n.Int64()])
	}
	return builder.String(), nil
}

type credentialResponse struct {
	Username  string `json:"username"`
	Password  string `json:"password"`
	MFASecret string `json:"mfa_secret"`
	QRPNG     string `json:"qr_png"`
}

func (h *Handler) newCredentials(username string) (teamUser, credentialResponse, error) {
	password, err := randomPassword()
	if err != nil {
		return teamUser{}, credentialResponse{}, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return teamUser{}, credentialResponse{}, err
	}
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "OnaxPanel " + h.config.Host, AccountName: username})
	if err != nil {
		return teamUser{}, credentialResponse{}, err
	}
	qr, err := key.Image(256, 256)
	if err != nil {
		return teamUser{}, credentialResponse{}, err
	}
	var image bytes.Buffer
	if err := png.Encode(&image, qr); err != nil {
		return teamUser{}, credentialResponse{}, err
	}
	user := teamUser{Username: username, PasswordHash: string(hash), MFASecret: key.Secret(), LastStep: -1}
	return user, credentialResponse{
		Username:  username,
		Password:  password,
		MFASecret: key.Secret(),
		QRPNG:     base64.StdEncoding.EncodeToString(image.Bytes()),
	}, nil
}

func (h *Handler) knownSites(names []string) ([]string, error) {
	registry, err := managed.Load(h.config.ManagedRegistry)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	result := make([]string, 0, len(names))
	for _, name := range names {
		if _, ok := registry.Find(name); !ok {
			return nil, fmt.Errorf("unknown site %q", name)
		}
		if !seen[name] {
			seen[name] = true
			result = append(result, name)
		}
	}
	sort.Strings(result)
	return result, nil
}

func (h *Handler) handleUsers(w http.ResponseWriter, r *http.Request, actor principal) {
	if h.config.UsersFile == "" {
		h.writeError(w, http.StatusServiceUnavailable, "Akun tim belum dikonfigurasi.")
		return
	}
	h.teamMu.Lock()
	defer h.teamMu.Unlock()
	team, err := readTeam(h.config.UsersFile)
	if err != nil {
		h.logger.Printf("read team: %v", err)
		h.writeError(w, http.StatusInternalServerError, "Data akun tim tidak dapat dibaca.")
		return
	}
	if r.Method == http.MethodGet {
		views := make([]teamUserView, 0, len(team.Users))
		for _, user := range team.Users {
			views = append(views, teamUserView{Username: user.Username, Sites: append([]string{}, user.Sites...), Denied: append([]string{}, user.Denied...), Disabled: user.Disabled, CreatedAt: user.CreatedAt})
		}
		h.writeJSON(w, http.StatusOK, map[string]any{"users": views, "features": memberFeatures})
		return
	}
	if r.Method != http.MethodPost {
		h.methodNotAllowed(w, "GET, POST")
		return
	}
	if !h.requireMFA(w, actor) {
		return
	}
	var input struct {
		Action   string   `json:"action"`
		Username string   `json:"username"`
		Sites    []string `json:"sites"`
		Denied   []string `json:"denied"`
		Disabled bool     `json:"disabled"`
	}
	if !decodeJSON(w, r, &input) {
		h.writeError(w, http.StatusBadRequest, "Format permintaan tidak valid.")
		return
	}
	denied, ok := validFeatures(input.Denied)
	if !ok {
		h.writeError(w, http.StatusBadRequest, "Izin fitur tidak dikenal.")
		return
	}
	if !teamUsernamePattern.MatchString(input.Username) || input.Username == h.config.Username {
		h.writeError(w, http.StatusBadRequest, "Nama pengguna harus 3–32 karakter: huruf kecil, angka, titik, minus, atau garis bawah.")
		return
	}
	index := team.find(input.Username)
	outcome := "ok"
	defer func() { h.audit(r, actor, "user."+input.Action, input.Username, outcome) }()
	switch input.Action {
	case "create":
		if index >= 0 {
			outcome = "exists"
			h.writeError(w, http.StatusConflict, "Nama pengguna sudah dipakai.")
			return
		}
		if len(team.Users) >= maxTeamUsers {
			outcome = "limit"
			h.writeError(w, http.StatusConflict, "Batas akun tim tercapai.")
			return
		}
		sites, err := h.knownSites(input.Sites)
		if err != nil {
			outcome = "invalid_site"
			h.writeError(w, http.StatusBadRequest, "Website yang dipilih tidak ditemukan.")
			return
		}
		user, credentials, err := h.newCredentials(input.Username)
		if err != nil {
			outcome = "error"
			h.writeError(w, http.StatusInternalServerError, "Kredensial tidak dapat dibuat.")
			return
		}
		user.Sites = sites
		user.Denied = denied
		user.CreatedAt = h.now().UTC()
		team.Users = append(team.Users, user)
		if err := writeTeam(h.config.UsersFile, team); err != nil {
			outcome = "error"
			h.writeError(w, http.StatusInternalServerError, "Akun tim tidak dapat disimpan.")
			return
		}
		h.writeJSON(w, http.StatusCreated, credentials)
	case "update":
		if index < 0 {
			outcome = "not_found"
			h.writeError(w, http.StatusNotFound, "Akun tidak ditemukan.")
			return
		}
		sites, err := h.knownSites(input.Sites)
		if err != nil {
			outcome = "invalid_site"
			h.writeError(w, http.StatusBadRequest, "Website yang dipilih tidak ditemukan.")
			return
		}
		team.Users[index].Sites = sites
		team.Users[index].Denied = denied
		team.Users[index].Disabled = input.Disabled
		if err := writeTeam(h.config.UsersFile, team); err != nil {
			outcome = "error"
			h.writeError(w, http.StatusInternalServerError, "Akun tim tidak dapat disimpan.")
			return
		}
		h.dropMemberSessions(input.Username)
		w.WriteHeader(http.StatusNoContent)
	case "reset":
		if index < 0 {
			outcome = "not_found"
			h.writeError(w, http.StatusNotFound, "Akun tidak ditemukan.")
			return
		}
		user, credentials, err := h.newCredentials(input.Username)
		if err != nil {
			outcome = "error"
			h.writeError(w, http.StatusInternalServerError, "Kredensial tidak dapat dibuat.")
			return
		}
		team.Users[index].PasswordHash = user.PasswordHash
		team.Users[index].MFASecret = user.MFASecret
		team.Users[index].LastStep = -1
		if err := writeTeam(h.config.UsersFile, team); err != nil {
			outcome = "error"
			h.writeError(w, http.StatusInternalServerError, "Akun tim tidak dapat disimpan.")
			return
		}
		h.dropMemberSessions(input.Username)
		h.writeJSON(w, http.StatusOK, credentials)
	case "delete":
		if index < 0 {
			outcome = "not_found"
			h.writeError(w, http.StatusNotFound, "Akun tidak ditemukan.")
			return
		}
		team.Users = append(team.Users[:index], team.Users[index+1:]...)
		if err := writeTeam(h.config.UsersFile, team); err != nil {
			outcome = "error"
			h.writeError(w, http.StatusInternalServerError, "Akun tim tidak dapat disimpan.")
			return
		}
		h.dropMemberSessions(input.Username)
		w.WriteHeader(http.StatusNoContent)
	default:
		outcome = "invalid"
		h.writeError(w, http.StatusBadRequest, "Aksi tidak dikenal.")
	}
}

// removeSiteFromTeam revokes access to a deleted site.
func (h *Handler) removeSiteFromTeam(site string) {
	if h.config.UsersFile == "" {
		return
	}
	h.teamMu.Lock()
	defer h.teamMu.Unlock()
	team, err := readTeam(h.config.UsersFile)
	if err != nil {
		h.logger.Printf("read team: %v", err)
		return
	}
	changed := false
	for index := range team.Users {
		kept := team.Users[index].Sites[:0]
		for _, name := range team.Users[index].Sites {
			if name != site {
				kept = append(kept, name)
			} else {
				changed = true
			}
		}
		team.Users[index].Sites = kept
	}
	if changed {
		if err := writeTeam(h.config.UsersFile, team); err != nil {
			h.logger.Printf("write team: %v", err)
		}
	}
}

func (h *Handler) changeMemberPassword(w http.ResponseWriter, r *http.Request, actor principal) {
	var input passwordRequest
	if !decodeJSON(w, r, &input) {
		h.writeError(w, http.StatusBadRequest, "Format permintaan tidak valid.")
		return
	}
	if len(input.NewPassword) < 14 || len(input.NewPassword) > 72 {
		h.writeError(w, http.StatusBadRequest, "Kata sandi baru harus terdiri dari 14 hingga 72 byte.")
		return
	}
	h.teamMu.Lock()
	team, err := readTeam(h.config.UsersFile)
	index := -1
	if err == nil {
		index = team.find(actor.Member)
	}
	if index < 0 || bcrypt.CompareHashAndPassword([]byte(team.Users[index].PasswordHash), []byte(input.CurrentPassword)) != nil {
		h.teamMu.Unlock()
		h.audit(r, actor, "password.change", actor.Member, "denied")
		h.writeError(w, http.StatusUnauthorized, "Kata sandi saat ini salah.")
		return
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(input.NewPassword), bcrypt.DefaultCost)
	if err == nil {
		team.Users[index].PasswordHash = string(hash)
		err = writeTeam(h.config.UsersFile, team)
	}
	h.teamMu.Unlock()
	if err != nil {
		h.writeError(w, http.StatusInternalServerError, "Kata sandi tidak dapat disimpan.")
		return
	}
	h.audit(r, actor, "password.change", actor.Member, "ok")
	h.dropMemberSessions(actor.Member)
	h.deleteSession(w, r)
	w.WriteHeader(http.StatusNoContent)
}

type auditEntry struct {
	Time    time.Time `json:"time"`
	Actor   string    `json:"actor"`
	IP      string    `json:"ip"`
	Action  string    `json:"action"`
	Target  string    `json:"target,omitempty"`
	Outcome string    `json:"outcome"`
}

func (h *Handler) audit(r *http.Request, actor principal, action, target, outcome string) {
	entry := auditEntry{Time: h.now().UTC(), Actor: actor.actor(h.config.Username), IP: clientIP(r.RemoteAddr), Action: action, Target: target, Outcome: outcome}
	h.logger.Printf("audit actor=%q ip=%s action=%s target=%q outcome=%s", entry.Actor, entry.IP, entry.Action, entry.Target, entry.Outcome)
	if h.config.AuditFile == "" {
		return
	}
	data, err := json.Marshal(entry)
	if err != nil {
		return
	}
	h.auditMu.Lock()
	defer h.auditMu.Unlock()
	if info, err := os.Stat(h.config.AuditFile); err == nil && info.Size() > maxAuditFileBytes {
		if err := os.Rename(h.config.AuditFile, h.config.AuditFile+".1"); err != nil {
			h.logger.Printf("rotate audit log: %v", err)
		}
	}
	file, err := os.OpenFile(h.config.AuditFile, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0600)
	if err != nil {
		h.logger.Printf("open audit log: %v", err)
		return
	}
	defer file.Close()
	if _, err := file.Write(append(data, '\n')); err != nil {
		h.logger.Printf("write audit log: %v", err)
	}
}

func (h *Handler) readAudit(limit int) ([]auditEntry, error) {
	h.auditMu.Lock()
	defer h.auditMu.Unlock()
	file, err := os.Open(h.config.AuditFile)
	if errors.Is(err, os.ErrNotExist) {
		return []auditEntry{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > auditReadBytes {
		if _, err := file.Seek(info.Size()-auditReadBytes, io.SeekStart); err != nil {
			return nil, err
		}
	}
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64<<10), 64<<10)
	var entries []auditEntry
	for scanner.Scan() {
		var entry auditEntry
		if json.Unmarshal(scanner.Bytes(), &entry) == nil && entry.Action != "" {
			entries = append(entries, entry)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	result := make([]auditEntry, 0, limit)
	for index := len(entries) - 1; index >= 0 && len(result) < limit; index-- {
		result = append(result, entries[index])
	}
	return result, nil
}
