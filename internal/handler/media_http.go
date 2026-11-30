package handler

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/service/mediagen"
	projectsvc "audio-ui/internal/service/project"
)

// NodeMediaHTTPPath is the local Wails asset middleware endpoint serving
// project-authorized, node-version-scoped CAS image and video streams.
const NodeMediaHTTPPath = "/__audioui__/media"

// NewNodeMediaMiddleware intercepts NodeMediaHTTPPath requests and streams
// authorized local CAS media artifacts with HTTP Range support.
func NewNodeMediaMiddleware(resolve func() *mediagen.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != NodeMediaHTTPPath {
				if next != nil {
					next.ServeHTTP(w, r)
				} else {
					http.NotFound(w, r)
				}
				return
			}
			if r.Method != http.MethodGet && r.Method != http.MethodHead {
				w.Header().Set("Allow", "GET, HEAD")
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			svc := resolve()
			if svc == nil {
				http.Error(w, "media service unavailable", http.StatusServiceUnavailable)
				return
			}

			query := r.URL.Query()
			projectID, err := requireProjectID(query.Get("projectId"))
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			nodeID := strings.TrimSpace(query.Get("nodeId"))
			if nodeID == "" {
				http.Error(w, "nodeId is required", http.StatusBadRequest)
				return
			}
			version, err := strconv.Atoi(strings.TrimSpace(query.Get("version")))
			if err != nil || version < 1 {
				http.Error(w, "version must be a positive integer", http.StatusBadRequest)
				return
			}
			assetTarget := strings.TrimSpace(query.Get("asset"))
			expectedManifest := strings.TrimSpace(query.Get("v"))

			artifact, blobPath, err := svc.ResolveNodeVersionMedia(r.Context(), projectID, nodeID, version, assetTarget, expectedManifest)
			if err != nil {
				if r.Context().Err() != nil {
					return
				}
				http.Error(w, err.Error(), mapMediaHTTPStatus(err))
				return
			}

			file, err := os.Open(blobPath)
			if err != nil {
				if os.IsNotExist(err) {
					http.Error(w, "media blob not found", http.StatusNotFound)
					return
				}
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			defer file.Close()

			w.Header().Set("Content-Type", artifact.MIMEType)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			if expectedManifest != "" {
				w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "private, no-cache")
			}
			http.ServeContent(w, r, artifact.BlobFile, time.Time{}, file)
		})
	}
}

func mapMediaHTTPStatus(err error) int {
	switch {
	case errors.Is(err, port.ErrInvalidInput),
		errors.Is(err, port.ErrNodeKindMismatch):
		return http.StatusBadRequest
	case errors.Is(err, port.ErrProjectChanged),
		errors.Is(err, projectsvc.ErrNoActiveProject):
		return http.StatusConflict
	case errors.Is(err, port.ErrNodeNotFound),
		errors.Is(err, port.ErrSourceVersionNotFound),
		errors.Is(err, port.ErrArtifactNotFound):
		return http.StatusNotFound
	case errors.Is(err, context.Canceled),
		errors.Is(err, context.DeadlineExceeded):
		return http.StatusRequestTimeout
	default:
		return http.StatusInternalServerError
	}
}
