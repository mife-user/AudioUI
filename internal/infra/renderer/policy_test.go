package renderer

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSandboxMiddlewareBlocksOffscreenWindowOutsideRendererPrefix(t *testing.T) {
	registry := NewSessionRegistry()
	var nextCalled bool
	mw := NewSandboxMiddleware(registry)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
		w.WriteHeader(http.StatusOK)
	}))

	blockedPaths := []string{
		"/wails/runtime",
		"/wails/runtime.js",
		"/wails/transport.js",
		"/__audioui__/media?projectId=p1&nodeId=n1&version=1",
		"/",
		"/index.html",
	}
	for _, p := range blockedPaths {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		req.Header.Set(HeaderWailsWindowName, OffscreenWindowName)
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Fatalf("path %s returned status %d, want 403", p, rec.Code)
		}
		if got := rec.Header().Get(HeaderSandboxBlocked); got != "window-path-denied" {
			t.Fatalf("path %s blocked header = %q, want window-path-denied", p, got)
		}
	}
	if nextCalled {
		t.Fatal("next handler should never be called for offscreen window")
	}
	if got := registry.BlockedWindowRequests(); got != int64(len(blockedPaths)) {
		t.Fatalf("BlockedWindowRequests = %d, want %d", got, len(blockedPaths))
	}
}

func TestSandboxMiddlewareIsolatesMainWindowFromRendererRoutes(t *testing.T) {
	registry := NewSessionRegistry()
	var nextCount int
	mw := NewSandboxMiddleware(registry)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCount++
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	}))

	for _, winName := range []string{"main", ""} {
		req := httptest.NewRequest(http.MethodGet, RendererHTTPPrefix+"probe.html", nil)
		if winName != "" {
			req.Header.Set(HeaderWailsWindowName, winName)
		}
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("window %q accessing renderer route returned %d, want 403", winName, rec.Code)
		}
		if got := rec.Header().Get(HeaderSandboxBlocked); got != "non-renderer-window" {
			t.Fatalf("blocked header = %q, want non-renderer-window", got)
		}

		passReq := httptest.NewRequest(http.MethodGet, "/index.html", nil)
		if winName != "" {
			passReq.Header.Set(HeaderWailsWindowName, winName)
		}
		passRec := httptest.NewRecorder()
		mw.ServeHTTP(passRec, passReq)
		if passRec.Code != http.StatusOK {
			t.Fatalf("window %q accessing /index.html returned %d, want 200", winName, passRec.Code)
		}
	}
	if nextCount != 2 {
		t.Fatalf("nextCount = %d, want 2", nextCount)
	}
}

func TestSandboxMiddlewareSessionTokensAssetsRangeCSPAndReportLimits(t *testing.T) {
	tempDir := t.TempDir()
	assetPath := filepath.Join(tempDir, "sample.bin")
	payload := []byte("0123456789abcdefghijklmnopqrstuvwxyz")
	if err := os.WriteFile(assetPath, payload, 0o644); err != nil {
		t.Fatal(err)
	}

	var gotReport []byte
	registry := NewSessionRegistry()
	session, err := registry.Register(SessionConfig{
		Assets: []AuthorizedAsset{
			{
				ID:       "clip_01",
				FilePath: assetPath,
				FileName: "sample.bin",
				MIMEType: "application/octet-stream",
			},
		},
		AllowedRoots:   []string{tempDir},
		PageHTML:       []byte("<html><body>ok</body></html>"),
		ScriptJS:       []byte("console.log('ok');"),
		MaxReportBytes: 64,
		OnReport: func(body []byte) error {
			gotReport = append([]byte(nil), body...)
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}

	mw := NewSandboxMiddleware(registry)(http.NotFoundHandler())

	// 1. Strict CSP headers on probe.html and probe.js
	for _, sub := range []string{"probe.html", "probe.js"} {
		req := httptest.NewRequest(http.MethodGet, RendererHTTPPrefix+sub+"?session="+session.Token, nil)
		req.Header.Set(HeaderWailsWindowName, OffscreenWindowName)
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s returned %d, want 200", sub, rec.Code)
		}
		if got := rec.Header().Get("Content-Security-Policy"); got != DefaultStrictCSP {
			t.Fatalf("%s CSP = %q, want DefaultStrictCSP", sub, got)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Fatalf("%s X-Content-Type-Options = %q, want nosniff", sub, got)
		}
	}

	// 2. Missing/invalid/conflicting session tokens rejected
	for _, tok := range []string{"", "forged-token"} {
		req := httptest.NewRequest(http.MethodGet, RendererHTTPPrefix+"asset?session="+tok+"&assetId=clip_01", nil)
		req.Header.Set(HeaderWailsWindowName, OffscreenWindowName)
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("token %q returned %d, want 403", tok, rec.Code)
		}
	}
	conflictReq := httptest.NewRequest(http.MethodGet, RendererHTTPPrefix+"asset?session="+session.Token+"&assetId=clip_01", nil)
	conflictReq.Header.Set(HeaderWailsWindowName, OffscreenWindowName)
	conflictReq.Header.Set(HeaderRendererSession, "different-token")
	conflictRec := httptest.NewRecorder()
	mw.ServeHTTP(conflictRec, conflictReq)
	if conflictRec.Code != http.StatusForbidden {
		t.Fatalf("conflicting token returned %d, want 403", conflictRec.Code)
	}

	// 3. Traversal / unauthorized assetId rejected
	for _, assetID := range []string{"../secret", "a/b", "unknown", ""} {
		req := httptest.NewRequest(http.MethodGet, RendererHTTPPrefix+"asset?session="+session.Token+"&assetId="+assetID, nil)
		req.Header.Set(HeaderWailsWindowName, OffscreenWindowName)
		rec := httptest.NewRecorder()
		mw.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("assetId %q returned %d, want 403", assetID, rec.Code)
		}
	}

	// 4. Full 200 and HTTP Range 206 Partial Content on authorized asset
	fullReq := httptest.NewRequest(http.MethodGet, RendererHTTPPrefix+"asset?session="+session.Token+"&assetId=clip_01", nil)
	fullReq.Header.Set(HeaderWailsWindowName, OffscreenWindowName)
	fullRec := httptest.NewRecorder()
	mw.ServeHTTP(fullRec, fullReq)
	if fullRec.Code != http.StatusOK || !bytes.Equal(fullRec.Body.Bytes(), payload) {
		t.Fatalf("full asset got status=%d body=%q", fullRec.Code, fullRec.Body.String())
	}

	rangeReq := httptest.NewRequest(http.MethodGet, RendererHTTPPrefix+"asset?session="+session.Token+"&assetId=clip_01", nil)
	rangeReq.Header.Set(HeaderWailsWindowName, OffscreenWindowName)
	rangeReq.Header.Set("Range", "bytes=0-15")
	rangeRec := httptest.NewRecorder()
	mw.ServeHTTP(rangeRec, rangeReq)
	if rangeRec.Code != http.StatusPartialContent {
		t.Fatalf("range status = %d, want 206", rangeRec.Code)
	}
	if !bytes.Equal(rangeRec.Body.Bytes(), payload[:16]) {
		t.Fatalf("range body = %q, want %q", rangeRec.Body.String(), string(payload[:16]))
	}
	if got := rangeRec.Header().Get("Cache-Control"); !strings.Contains(got, "no-store") {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}

	// 5. Report limit enforcement (413 when > MaxReportBytes, 200 when within limit)
	tooLarge := bytes.Repeat([]byte("a"), 65)
	largeReq := httptest.NewRequest(http.MethodPost, RendererHTTPPrefix+"report?session="+session.Token, bytes.NewReader(tooLarge))
	largeReq.Header.Set(HeaderWailsWindowName, OffscreenWindowName)
	largeRec := httptest.NewRecorder()
	mw.ServeHTTP(largeRec, largeReq)
	if largeRec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized report status = %d, want 413", largeRec.Code)
	}

	okBody := []byte(`{"ok":true}`)
	okReq := httptest.NewRequest(http.MethodPost, RendererHTTPPrefix+"report?session="+session.Token, bytes.NewReader(okBody))
	okReq.Header.Set(HeaderWailsWindowName, OffscreenWindowName)
	okRec := httptest.NewRecorder()
	mw.ServeHTTP(okRec, okReq)
	if okRec.Code != http.StatusOK || !bytes.Equal(gotReport, okBody) {
		t.Fatalf("valid report status=%d got=%q", okRec.Code, string(gotReport))
	}

	// 6. Unregistered session is immediately rejected
	registry.Unregister(session.Token)
	afterReq := httptest.NewRequest(http.MethodGet, RendererHTTPPrefix+"asset?session="+session.Token+"&assetId=clip_01", nil)
	afterReq.Header.Set(HeaderWailsWindowName, OffscreenWindowName)
	afterRec := httptest.NewRecorder()
	mw.ServeHTTP(afterRec, afterReq)
	if afterRec.Code != http.StatusForbidden {
		t.Fatalf("unregistered session returned %d, want 403", afterRec.Code)
	}
}

func TestSessionRegistryRegisterRejectsInvalidPathsAndIDs(t *testing.T) {
	allowedDir := t.TempDir()
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "outside.mp4")
	if err := os.WriteFile(outsideFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	insideFile := filepath.Join(allowedDir, "inside.mp4")
	if err := os.WriteFile(insideFile, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	registry := NewSessionRegistry()

	cases := []struct {
		name string
		cfg  SessionConfig
	}{
		{
			name: "directory instead of file",
			cfg: SessionConfig{
				AllowedRoots: []string{allowedDir},
				Assets:       []AuthorizedAsset{{ID: "dir", FilePath: allowedDir}},
			},
		},
		{
			name: "missing file",
			cfg: SessionConfig{
				AllowedRoots: []string{allowedDir},
				Assets:       []AuthorizedAsset{{ID: "missing", FilePath: filepath.Join(allowedDir, "missing.mp4")}},
			},
		},
		{
			name: "outside allowed root",
			cfg: SessionConfig{
				AllowedRoots: []string{allowedDir},
				Assets:       []AuthorizedAsset{{ID: "outside", FilePath: outsideFile}},
			},
		},
		{
			name: "traversal asset id",
			cfg: SessionConfig{
				AllowedRoots: []string{allowedDir},
				Assets:       []AuthorizedAsset{{ID: "../bad", FilePath: insideFile}},
			},
		},
		{
			name: "slash in asset id",
			cfg: SessionConfig{
				AllowedRoots: []string{allowedDir},
				Assets:       []AuthorizedAsset{{ID: "a/b", FilePath: insideFile}},
			},
		},
		{
			name: "assets without allowed roots",
			cfg: SessionConfig{
				Assets: []AuthorizedAsset{{ID: "inside", FilePath: insideFile}},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := registry.Register(tc.cfg); err == nil {
				t.Fatalf("expected Register to fail for %s", tc.name)
			}
		})
	}
}
