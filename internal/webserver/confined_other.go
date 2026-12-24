//go:build !linux

package webserver

import (
	"errors"
	"net/http"
	"os"
)

var errConfinedUnsupported = errors.New("confined files require Linux openat2")

func checkConfinedFileSupport(string) error {
	return errConfinedUnsupported
}

func openConfinedFile(string, string) (*os.File, os.FileInfo, string, error) {
	return nil, nil, "", errConfinedUnsupported
}

func (s *Server) confinedFileError(w http.ResponseWriter, r *http.Request, _ error) {
	http.NotFound(w, r)
}

func (s *Server) serveConfinedSite(w http.ResponseWriter, _ *http.Request, _ Site) {
	http.Error(w, "Confined files require Linux", http.StatusServiceUnavailable)
}
