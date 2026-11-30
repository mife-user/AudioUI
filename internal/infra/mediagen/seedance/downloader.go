package seedance

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"audio-ui/internal/domain/port"
	"audio-ui/internal/domain/valueobject"
)

const (
	defaultDownloadTimeout = 5 * time.Minute
	maxDownloadRedirects   = 5
)

type DownloaderOptions struct {
	HTTPClient        *http.Client
	AllowInsecureHTTP bool
	MaxBytes          int64
}

// Downloader streams remote media URLs over HTTPS without buffering payloads in memory.
type Downloader struct {
	httpClient        *http.Client
	allowInsecureHTTP bool
	maxBytes          int64
}

func NewDownloader(opts DownloaderOptions) *Downloader {
	maxBytes := opts.MaxBytes
	if maxBytes <= 0 {
		maxBytes = valueobject.MaxMediaArtifactSize
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: defaultDownloadTimeout}
	}
	// Clone client config so CheckRedirect never mutates caller-supplied http.Client.
	cloned := *client
	allowHTTP := opts.AllowInsecureHTTP
	cloned.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxDownloadRedirects {
			return fmt.Errorf("too many redirects (%d)", len(via))
		}
		return validateDownloadURL(req.URL, allowHTTP)
	}
	return &Downloader{
		httpClient:        &cloned,
		allowInsecureHTTP: allowHTTP,
		maxBytes:          maxBytes,
	}
}

func (d *Downloader) Download(ctx context.Context, rawURL string, writeFn func(io.Reader) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if writeFn == nil {
		return fmt.Errorf("%w: writeFn is required", port.ErrVideoDownloadFailed)
	}
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return fmt.Errorf("%w: invalid url: %v", port.ErrVideoDownloadFailed, err)
	}
	if err := validateDownloadURL(parsed, d.allowInsecureHTTP); err != nil {
		return fmt.Errorf("%w: %v", port.ErrVideoDownloadFailed, err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return fmt.Errorf("%w: %v", port.ErrVideoDownloadFailed, err)
	}
	resp, err := d.httpClient.Do(req)
	if err != nil {
		if ctx.Err() == nil {
			return fmt.Errorf("%w: %w: %v", port.ErrVideoDownloadFailed, port.ErrVideoTransient, err)
		}
		return fmt.Errorf("%w: %v", port.ErrVideoDownloadFailed, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if isTransientHTTPStatus(resp.StatusCode) {
			return fmt.Errorf("%w: %w: http %d", port.ErrVideoDownloadFailed, port.ErrVideoTransient, resp.StatusCode)
		}
		return fmt.Errorf("%w: http %d", port.ErrVideoDownloadFailed, resp.StatusCode)
	}
	if resp.ContentLength > d.maxBytes {
		return fmt.Errorf("%w: content length %d exceeds %d", port.ErrMediaTooLarge, resp.ContentLength, d.maxBytes)
	}

	bounded := &maxBytesReader{
		reader:   resp.Body,
		maxBytes: d.maxBytes,
	}
	if err := writeFn(bounded); err != nil {
		return err
	}
	return nil
}

type maxBytesReader struct {
	reader   io.Reader
	maxBytes int64
	read     int64
}

func (m *maxBytesReader) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	remaining := m.maxBytes - m.read
	if remaining <= 0 {
		var probe [1]byte
		n, err := m.reader.Read(probe[:])
		if n > 0 {
			return 0, fmt.Errorf("%w: downloaded stream exceeds %d bytes", port.ErrMediaTooLarge, m.maxBytes)
		}
		if err != nil {
			return 0, err
		}
		return 0, nil
	}
	if int64(len(p)) > remaining {
		p = p[:remaining]
	}
	n, err := m.reader.Read(p)
	m.read += int64(n)
	return n, err
}

func validateDownloadURL(u *url.URL, allowInsecureHTTP bool) error {
	if u == nil || strings.TrimSpace(u.Host) == "" {
		return fmt.Errorf("empty host")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "https" {
		return nil
	}
	if allowInsecureHTTP && scheme == "http" {
		return nil
	}
	return fmt.Errorf("scheme %q is forbidden (https required)", u.Scheme)
}
