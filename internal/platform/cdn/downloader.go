package cdn

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"strings"
	"time"

	"GoBank/internal/shared/config"
)

// Downloader fetches file assets from CDN or public URLs with failover.
type Downloader struct {
	client config.CDNConfig
	http   *http.Client
}

// DownloadResult holds the downloaded file data and metadata.
type DownloadResult struct {
	Content     []byte
	ResolvedURL string
	FileName    string
	ContentType string
}

// NewDownloader builds a CDN Downloader.
func NewDownloader(cfg config.CDNConfig) *Downloader {
	return &Downloader{
		client: cfg,
		http: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// Fetch tries to download the file from CDN candidate URLs.
func (d *Downloader) Fetch(ctx context.Context, filePath, fileURL string) (*DownloadResult, error) {
	var candidates []string

	cleanPath := strings.TrimLeft(filePath, "/")
	if cleanPath != "" {
		if def := d.client.DefaultCDNURL(); def != "" {
			candidates = append(candidates, def+cleanPath)
		}
		if fb := d.client.FallbackCDNURL(); fb != "" {
			candidates = append(candidates, fb+cleanPath)
		}
	}

	if fileURL != "" && (strings.HasPrefix(fileURL, "http://") || strings.HasPrefix(fileURL, "https://")) {
		candidates = append(candidates, fileURL)
	}

	if len(candidates) == 0 {
		return nil, fmt.Errorf("no valid URL candidates for filePath=%q, fileURL=%q", filePath, fileURL)
	}

	var lastErr error
	for _, candidate := range candidates {
		res, err := d.downloadSingle(ctx, candidate)
		if err == nil && len(res.Content) > 0 {
			return res, nil
		}
		if err != nil {
			lastErr = err
		}
	}

	return nil, fmt.Errorf("file fetch failed for all candidates %v: %w", candidates, lastErr)
}

func (d *Downloader) downloadSingle(ctx context.Context, url string) (*DownloadResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	resp, err := d.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http get %s: %w", url, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("http status %d for %s", resp.StatusCode, url)
	}

	content, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read body from %s: %w", url, err)
	}

	fileName := path.Base(url)
	if fileName == "" || fileName == "/" || fileName == "." {
		fileName = "document.jpg"
	}

	ext := strings.ToLower(filepath.Ext(fileName))
	contentType := mime.TypeByExtension(ext)
	if contentType == "" {
		contentType = resp.Header.Get("Content-Type")
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	return &DownloadResult{
		Content:     content,
		ResolvedURL: url,
		FileName:    fileName,
		ContentType: contentType,
	}, nil
}
