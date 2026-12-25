package panel

import (
	"net/http"
	"runtime"
	"runtime/debug"
)

type versionInfo struct {
	Commit   string `json:"commit"`
	Modified bool   `json:"modified"`
	Built    string `json:"built,omitempty"`
	Go       string `json:"go"`
	Repo     string `json:"repo"`
}

func buildVersion() versionInfo {
	info := versionInfo{Go: runtime.Version(), Repo: "https://github.com/jericojap/nusapanel"}
	if build, ok := debug.ReadBuildInfo(); ok {
		for _, setting := range build.Settings {
			switch setting.Key {
			case "vcs.revision":
				info.Commit = setting.Value
			case "vcs.modified":
				info.Modified = setting.Value == "true"
			case "vcs.time":
				info.Built = setting.Value
			}
		}
	}
	return info
}

func (h *Handler) handleVersion(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		h.methodNotAllowed(w, http.MethodGet)
		return
	}
	h.writeJSON(w, http.StatusOK, buildVersion())
}
