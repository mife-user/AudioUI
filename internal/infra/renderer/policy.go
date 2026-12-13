package renderer

import (
	"bytes"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"audio-ui/internal/infra/paths"
)

const (
	// OffscreenWindowName identifies the dedicated offscreen WebView2 renderer window.
	OffscreenWindowName = "audioui-offscreen-renderer"

	// RendererHTTPPrefix is the sole HTTP path prefix accessible to the offscreen renderer window.
	RendererHTTPPrefix = "/__audioui__/renderer/"

	// HeaderWailsWindowName is injected host-side by Wails v3 per WebView window and cannot be forged by page JS.
	HeaderWailsWindowName = "X-Wails-Window-Name"

	// HeaderRendererSession carries the per-run session token when not passed via query parameter.
	HeaderRendererSession = "X-AudioUI-Renderer-Session"

	// HeaderSandboxBlocked identifies the reason a request was rejected by SandboxMiddleware.
	HeaderSandboxBlocked = "X-AudioUI-Sandbox-Blocked"

	// DefaultStrictCSP enforces zero external network access and disables inline/eval script execution.
	DefaultStrictCSP = "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; media-src 'self' blob:; font-src 'self' data:; connect-src 'self'; worker-src 'none'; frame-src 'none'; object-src 'none'; base-uri 'none'; form-action 'none'"

	defaultMaxReportBytes int64 = 4 * 1024 * 1024
	maxAssetIDLength            = 128
)

var (
	ErrInvalidAssetID   = errors.New("invalid renderer asset id")
	ErrInvalidAssetPath = errors.New("invalid renderer asset path")
	ErrInvalidSession   = errors.New("invalid renderer session")
)

// AuthorizedAsset describes a single read-only local media file exposed to a renderer session.
type AuthorizedAsset struct {
	ID       string
	FilePath string
	FileName string
	MIMEType string
}

// SessionConfig configures an isolated offscreen renderer session.
type SessionConfig struct {
	Assets         []AuthorizedAsset
	AllowedRoots   []string
	PageHTML       []byte
	ScriptJS       []byte
	MaxReportBytes int64
	OnReport       func([]byte) error
}

// Session holds the per-run token, authorized assets, static page payload, and audit counters.
type Session struct {
	Token          string
	Assets         map[string]AuthorizedAsset
	AllowedRoots   []string
	PageHTML       []byte
	ScriptJS       []byte
	MaxReportBytes int64
	OnReport       func([]byte) error

	assetRequests   atomic.Int64
	blockedRequests atomic.Int64
	reportSubmitted atomic.Int64
	closed          atomic.Bool
}

// Close marks the session closed so further asset or report requests are rejected.
func (s *Session) Close() {
	if s == nil {
		return
	}
	s.closed.Store(true)
}

// AssetRequests returns the number of authorized asset requests served in this session.
func (s *Session) AssetRequests() int64 {
	if s == nil {
		return 0
	}
	return s.assetRequests.Load()
}

// BlockedRequests returns the number of unauthorized asset or method requests blocked in this session.
func (s *Session) BlockedRequests() int64 {
	if s == nil {
		return 0
	}
	return s.blockedRequests.Load()
}

// ReportSubmitted returns how many reports were accepted by this session.
func (s *Session) ReportSubmitted() int64 {
	if s == nil {
		return 0
	}
	return s.reportSubmitted.Load()
}

func (s *Session) recordBlocked() {
	if s != nil {
		s.blockedRequests.Add(1)
	}
}

// SessionRegistry manages active offscreen renderer sessions and global sandbox counters.
type SessionRegistry struct {
	mu                    sync.RWMutex
	sessions              map[string]*Session
	blockedWindowRequests atomic.Int64
	blockedTotalRequests  atomic.Int64
}

// NewSessionRegistry creates an empty thread-safe SessionRegistry.
func NewSessionRegistry() *SessionRegistry {
	return &SessionRegistry{
		sessions: make(map[string]*Session),
	}
}

// Register validates all authorized asset paths, allocates a random 32-byte hex token, and registers the session.
func (r *SessionRegistry) Register(cfg SessionConfig) (*Session, error) {
	if r == nil {
		return nil, ErrInvalidSession
	}
	allowedRoots, err := normalizeAllowedRoots(cfg.AllowedRoots)
	if err != nil {
		return nil, err
	}
	if len(cfg.Assets) > 0 && len(allowedRoots) == 0 {
		return nil, fmt.Errorf("%w: allowedRoots is required when registering assets", ErrInvalidAssetPath)
	}
	assets := make(map[string]AuthorizedAsset, len(cfg.Assets))
	for _, item := range cfg.Assets {
		if err := ValidateAssetID(item.ID); err != nil {
			return nil, err
		}
		if _, dup := assets[item.ID]; dup {
			return nil, fmt.Errorf("%w: duplicate asset id %q", ErrInvalidAssetID, item.ID)
		}
		absPath, err := validateAssetFile(item.FilePath, allowedRoots)
		if err != nil {
			return nil, err
		}
		fileName := strings.TrimSpace(item.FileName)
		if fileName == "" {
			fileName = filepath.Base(absPath)
		}
		mimeType := strings.TrimSpace(item.MIMEType)
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		assets[item.ID] = AuthorizedAsset{
			ID:       item.ID,
			FilePath: absPath,
			FileName: fileName,
			MIMEType: mimeType,
		}
	}

	token, err := generateSessionToken()
	if err != nil {
		return nil, err
	}
	maxReport := cfg.MaxReportBytes
	if maxReport <= 0 {
		maxReport = defaultMaxReportBytes
	}

	session := &Session{
		Token:          token,
		Assets:         assets,
		AllowedRoots:   allowedRoots,
		PageHTML:       append([]byte(nil), cfg.PageHTML...),
		ScriptJS:       append([]byte(nil), cfg.ScriptJS...),
		MaxReportBytes: maxReport,
		OnReport:       cfg.OnReport,
	}

	r.mu.Lock()
	r.sessions[token] = session
	r.mu.Unlock()
	return session, nil
}

// Unregister closes and removes a session from the registry.
func (r *SessionRegistry) Unregister(token string) {
	if r == nil || token == "" {
		return
	}
	r.mu.Lock()
	session := r.sessions[token]
	delete(r.sessions, token)
	r.mu.Unlock()
	if session != nil {
		session.Close()
	}
}

// Lookup finds an active (non-closed) session using constant-time token comparison.
func (r *SessionRegistry) Lookup(token string) (*Session, bool) {
	if r == nil || token == "" {
		return nil, false
	}
	tokenBytes := []byte(token)
	r.mu.RLock()
	var matched *Session
	for k, s := range r.sessions {
		if len(k) == len(tokenBytes) && subtle.ConstantTimeCompare([]byte(k), tokenBytes) == 1 {
			matched = s
		}
	}
	r.mu.RUnlock()
	if matched == nil || matched.closed.Load() {
		return nil, false
	}
	return matched, true
}

// BlockedWindowRequests returns the count of requests from the offscreen window blocked for escaping RendererHTTPPrefix.
func (r *SessionRegistry) BlockedWindowRequests() int64 {
	if r == nil {
		return 0
	}
	return r.blockedWindowRequests.Load()
}

// TotalBlockedRequests returns the total count of requests blocked by SandboxMiddleware.
func (r *SessionRegistry) TotalBlockedRequests() int64 {
	if r == nil {
		return 0
	}
	return r.blockedTotalRequests.Load()
}

func (r *SessionRegistry) recordWindowBlocked() {
	if r != nil {
		r.blockedWindowRequests.Add(1)
		r.blockedTotalRequests.Add(1)
	}
}

func (r *SessionRegistry) recordOtherBlocked() {
	if r != nil {
		r.blockedTotalRequests.Add(1)
	}
}

// ValidateAssetID validates that an asset identifier is safe and contains no path traversal characters.
func ValidateAssetID(id string) error {
	if len(id) == 0 || len(id) > maxAssetIDLength {
		return fmt.Errorf("%w: length out of bounds", ErrInvalidAssetID)
	}
	if strings.Contains(id, "..") {
		return fmt.Errorf("%w: traversal sequence forbidden", ErrInvalidAssetID)
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		isValid := (c >= 'a' && c <= 'z') ||
			(c >= 'A' && c <= 'Z') ||
			(c >= '0' && c <= '9') ||
			c == '.' || c == '_' || c == '-'
		if !isValid {
			return fmt.Errorf("%w: illegal character %q", ErrInvalidAssetID, c)
		}
	}
	return nil
}

func generateSessionToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate renderer session token: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

func normalizeAllowedRoots(roots []string) ([]string, error) {
	if len(roots) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(roots))
	for _, root := range roots {
		trimmed := strings.TrimSpace(root)
		if trimmed == "" {
			continue
		}
		abs, err := filepath.Abs(trimmed)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid allowed root %q: %v", ErrInvalidAssetPath, root, err)
		}
		isReparse, err := paths.IsReparsePoint(abs)
		if err != nil && !os.IsNotExist(err) {
			return nil, fmt.Errorf("%w: inspect allowed root %q: %v", ErrInvalidAssetPath, abs, err)
		}
		if isReparse {
			return nil, fmt.Errorf("%w: allowed root %q is a reparse point", ErrInvalidAssetPath, abs)
		}
		out = append(out, abs)
	}
	return out, nil
}

func validateAssetFile(filePath string, allowedRoots []string) (string, error) {
	trimmed := strings.TrimSpace(filePath)
	if trimmed == "" {
		return "", fmt.Errorf("%w: empty path", ErrInvalidAssetPath)
	}
	abs, err := filepath.Abs(trimmed)
	if err != nil {
		return "", fmt.Errorf("%w: resolve path %q: %v", ErrInvalidAssetPath, filePath, err)
	}
	matchedRoot := ""
	if len(allowedRoots) > 0 {
		for _, root := range allowedRoots {
			if isWithinRoot(root, abs) {
				matchedRoot = root
				break
			}
		}
		if matchedRoot == "" {
			return "", fmt.Errorf("%w: %q is outside allowed roots", ErrInvalidAssetPath, abs)
		}
		if err := rejectReparseWithinRoot(abs, matchedRoot); err != nil {
			return "", err
		}
	} else {
		isReparse, err := paths.IsReparsePoint(abs)
		if err != nil {
			return "", fmt.Errorf("%w: inspect %q: %v", ErrInvalidAssetPath, abs, err)
		}
		if isReparse {
			return "", fmt.Errorf("%w: %q is a reparse point", ErrInvalidAssetPath, abs)
		}
	}

	info, err := os.Lstat(abs)
	if err != nil {
		return "", fmt.Errorf("%w: stat %q: %v", ErrInvalidAssetPath, abs, err)
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return "", fmt.Errorf("%w: %q must be a regular non-symlink file", ErrInvalidAssetPath, abs)
	}
	return abs, nil
}

func rejectReparseWithinRoot(target, root string) error {
	curr := target
	for {
		isReparse, err := paths.IsReparsePoint(curr)
		if err != nil {
			return fmt.Errorf("%w: inspect %q: %v", ErrInvalidAssetPath, curr, err)
		}
		if isReparse {
			return fmt.Errorf("%w: %q is a reparse point", ErrInvalidAssetPath, curr)
		}
		if strings.EqualFold(curr, root) {
			return nil
		}
		parent := filepath.Dir(curr)
		if parent == curr {
			return fmt.Errorf("%w: reached filesystem root before %q", ErrInvalidAssetPath, root)
		}
		curr = parent
	}
}

func isWithinRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == "." {
		return true
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// NewSandboxMiddleware enforces strict isolation between the offscreen renderer window
// and the rest of the application, including Wails runtime, media HTTP, and session assets.
func NewSandboxMiddleware(registry *SessionRegistry) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			windowName := strings.TrimSpace(r.Header.Get(HeaderWailsWindowName))
			if windowName == OffscreenWindowName {
				serveOffscreenRequest(w, r, registry)
				return
			}

			if strings.HasPrefix(r.URL.Path, RendererHTTPPrefix) {
				registry.recordOtherBlocked()
				writeBlockedResponse(w, http.StatusForbidden, "non-renderer-window", "renderer endpoint restricted to offscreen window")
				return
			}

			if next != nil {
				next.ServeHTTP(w, r)
				return
			}
			http.NotFound(w, r)
		})
	}
}

// ComposeMiddleware wraps inner with outer so outer inspects every request first.
func ComposeMiddleware(outer, inner func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		handler := next
		if inner != nil {
			handler = inner(handler)
		}
		if outer != nil {
			handler = outer(handler)
		}
		return handler
	}
}

func serveOffscreenRequest(w http.ResponseWriter, r *http.Request, registry *SessionRegistry) {
	if !strings.HasPrefix(r.URL.Path, RendererHTTPPrefix) {
		registry.recordWindowBlocked()
		writeBlockedResponse(w, http.StatusForbidden, "window-path-denied", "offscreen renderer path denied")
		return
	}

	queryToken := strings.TrimSpace(r.URL.Query().Get("session"))
	headerToken := strings.TrimSpace(r.Header.Get(HeaderRendererSession))
	if queryToken != "" && headerToken != "" && (len(queryToken) != len(headerToken) || subtle.ConstantTimeCompare([]byte(queryToken), []byte(headerToken)) != 1) {
		registry.recordOtherBlocked()
		writeBlockedResponse(w, http.StatusForbidden, "invalid-session", "conflicting renderer session tokens")
		return
	}
	token := queryToken
	if token == "" {
		token = headerToken
	}
	session, ok := registry.Lookup(token)
	if !ok {
		registry.recordOtherBlocked()
		writeBlockedResponse(w, http.StatusForbidden, "invalid-session", "invalid or expired renderer session")
		return
	}

	subPath := strings.TrimPrefix(r.URL.Path, RendererHTTPPrefix)
	switch subPath {
	case "probe.html":
		serveStaticPayload(w, r, registry, session, "text/html; charset=utf-8", session.PageHTML)
	case "probe.js":
		serveStaticPayload(w, r, registry, session, "text/javascript; charset=utf-8", session.ScriptJS)
	case "asset":
		serveAuthorizedAsset(w, r, registry, session)
	case "report":
		serveReportSubmission(w, r, registry, session)
	default:
		http.NotFound(w, r)
	}
}

func serveStaticPayload(w http.ResponseWriter, r *http.Request, registry *SessionRegistry, session *Session, contentType string, payload []byte) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		session.recordBlocked()
		registry.recordOtherBlocked()
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	applySandboxSecurityHeaders(w)
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(payload))
}

func serveAuthorizedAsset(w http.ResponseWriter, r *http.Request, registry *SessionRegistry, session *Session) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		session.recordBlocked()
		registry.recordOtherBlocked()
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	assetID := r.URL.Query().Get("assetId")
	if err := ValidateAssetID(assetID); err != nil {
		session.recordBlocked()
		registry.recordOtherBlocked()
		writeBlockedResponse(w, http.StatusForbidden, "unauthorized-asset", "invalid asset id")
		return
	}
	asset, ok := session.Assets[assetID]
	if !ok {
		session.recordBlocked()
		registry.recordOtherBlocked()
		writeBlockedResponse(w, http.StatusForbidden, "unauthorized-asset", "asset not authorized for session")
		return
	}

	if _, err := validateAssetFile(asset.FilePath, session.AllowedRoots); err != nil {
		session.recordBlocked()
		registry.recordOtherBlocked()
		writeBlockedResponse(w, http.StatusForbidden, "unauthorized-asset", "asset failed file safety check")
		return
	}

	file, err := os.Open(asset.FilePath)
	if err != nil {
		if os.IsNotExist(err) {
			http.Error(w, "asset not found", http.StatusNotFound)
			return
		}
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer file.Close()

	session.assetRequests.Add(1)
	w.Header().Set("Content-Type", asset.MIMEType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Cache-Control", "private, no-store")
	http.ServeContent(w, r, asset.FileName, time.Time{}, file)
}

func serveReportSubmission(w http.ResponseWriter, r *http.Request, registry *SessionRegistry, session *Session) {
	if r.Method != http.MethodPost {
		session.recordBlocked()
		registry.recordOtherBlocked()
		w.Header().Set("Allow", "POST")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	maxBytes := session.MaxReportBytes
	if maxBytes <= 0 {
		maxBytes = defaultMaxReportBytes
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxBytes+1))
	if err != nil {
		http.Error(w, "failed to read report body", http.StatusBadRequest)
		return
	}
	if int64(len(body)) > maxBytes {
		http.Error(w, "report payload too large", http.StatusRequestEntityTooLarge)
		return
	}
	if session.OnReport != nil {
		if err := session.OnReport(body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	session.reportSubmitted.Add(1)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"ok":true}`))
}

func applySandboxSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Security-Policy", DefaultStrictCSP)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
}

func writeBlockedResponse(w http.ResponseWriter, status int, reason, message string) {
	w.Header().Set(HeaderSandboxBlocked, reason)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-store")
	http.Error(w, message, status)
}
