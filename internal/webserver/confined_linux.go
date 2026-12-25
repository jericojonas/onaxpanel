//go:build linux

package webserver

import (
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

func openConfinedFile(root, requestPath string) (*os.File, os.FileInfo, string, error) {
	cleaned := path.Clean("/" + requestPath)
	relative := strings.TrimPrefix(cleaned, "/")
	for _, part := range strings.Split(relative, "/") {
		if strings.HasPrefix(part, ".") && part != ".well-known" {
			return nil, nil, "", errHiddenPath
		}
	}
	rootFD, err := unix.Open(root, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
	if err != nil {
		return nil, nil, "", err
	}
	defer unix.Close(rootFD)
	if relative == "" {
		relative = "."
	}
	fd, err := unix.Openat2(rootFD, relative, &unix.OpenHow{
		Flags:   unix.O_PATH | unix.O_CLOEXEC,
		Resolve: unix.RESOLVE_BENEATH | unix.RESOLVE_NO_SYMLINKS | unix.RESOLVE_NO_XDEV,
	})
	if err != nil {
		if errors.Is(err, unix.ELOOP) || errors.Is(err, unix.EXDEV) || errors.Is(err, unix.ENOTDIR) {
			return nil, nil, "", errHiddenPath
		}
		return nil, nil, "", err
	}
	file := os.NewFile(uintptr(fd), filepath.Join(root, filepath.FromSlash(relative)))
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, nil, "", err
	}
	if info.Mode().IsRegular() {
		// Reopen the pinned inode rather than resolving the mutable path again.
		readFD, err := unix.Open(fmt.Sprintf("/proc/self/fd/%d", fd), unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
		file.Close()
		if err != nil {
			return nil, nil, "", err
		}
		file = os.NewFile(uintptr(readFD), filepath.Join(root, filepath.FromSlash(relative)))
	}
	return file, info, cleaned, nil
}

func checkConfinedFileSupport(root string) error {
	file, _, _, err := openConfinedFile(root, "/")
	if err != nil {
		return fmt.Errorf("Linux openat2 confinement unavailable: %w", err)
	}
	return file.Close()
}

func (s *Server) serveConfinedSite(w http.ResponseWriter, r *http.Request, site Site) {
	file, info, scriptName, err := openConfinedFile(site.Root, r.URL.Path)
	if err != nil && site.FrontController && site.PHPFpmSocket != "" && errors.Is(err, os.ErrNotExist) && !errors.Is(err, errHiddenPath) {
		file, info, scriptName, err = openConfinedFile(site.Root, "/index.php")
	}
	if err != nil {
		s.confinedFileError(w, r, err)
		return
	}
	defer func() {
		if file != nil {
			file.Close()
		}
	}()

	if info.IsDir() {
		if !strings.HasSuffix(r.URL.Path, "/") {
			target := r.URL.Path + "/"
			if r.URL.RawQuery != "" {
				target += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, target, http.StatusPermanentRedirect)
			return
		}
		file.Close()
		file = nil
		for _, indexFile := range []string{"index.html", "index.php"} {
			candidate, candidateInfo, candidateName, candidateErr := openConfinedFile(site.Root, path.Join(r.URL.Path, indexFile))
			if candidateErr != nil {
				if errors.Is(candidateErr, os.ErrNotExist) || errors.Is(candidateErr, errHiddenPath) {
					continue
				}
				s.confinedFileError(w, r, candidateErr)
				return
			}
			if !candidateInfo.IsDir() {
				file, info, scriptName = candidate, candidateInfo, candidateName
				break
			}
			candidate.Close()
		}
		if file == nil {
			http.NotFound(w, r)
			return
		}
	}

	if !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	if strings.EqualFold(path.Ext(scriptName), ".php") {
		if site.PHPFpmSocket == "" {
			http.Error(w, "PHP is not configured for this site", http.StatusServiceUnavailable)
			return
		}
		scriptPath := filepath.Join(site.PHPFpmRoot, filepath.FromSlash(strings.TrimPrefix(scriptName, "/")))
		s.serveSitePHP(w, r, site, scriptPath, scriptName)
		return
	}
	if containsPHPExtension(scriptName) {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	http.ServeContent(w, r, path.Base(scriptName), info.ModTime(), file)
}

func containsPHPExtension(name string) bool {
	parts := strings.Split(strings.ToLower(path.Base(name)), ".")
	for _, extension := range parts[1:] {
		switch extension {
		case "php", "phtml", "phar", "inc":
			return true
		}
		if strings.HasPrefix(extension, "php") && len(extension) > 3 && strings.Trim(extension[3:], "0123456789") == "" {
			return true
		}
	}
	return false
}

func (s *Server) confinedFileError(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, errHiddenPath) || errors.Is(err, os.ErrNotExist) {
		http.NotFound(w, r)
		return
	}
	s.logger.Printf("open confined file host=%q path=%q: %v", r.Host, r.URL.Path, err)
	http.Error(w, "Internal Server Error", http.StatusInternalServerError)
}
