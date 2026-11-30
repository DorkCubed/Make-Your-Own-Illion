// Package wiki talks to Wikipedia, Wikidata and the Wikimedia pageviews API.
//
// It follows Wikimedia's API etiquette: a descriptive User-Agent with contact
// details (https://meta.wikimedia.org/wiki/User-Agent_policy), small
// concurrency, batching where the API allows it, and a disk cache so re-runs
// don't hit the servers again.
package wiki

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

// ErrNotFound is returned when the API has no data (e.g. no pageviews).
var ErrNotFound = errors.New("not found")

// Version is sent in the User-Agent.
const Version = "0.2"

// Client is a polite, caching Wikimedia client.
type Client struct {
	HTTP      *http.Client
	Dumps     *http.Client // no overall timeout: dumps are big and streamed
	UserAgent string
	CacheDir  string        // "" disables the cache
	TTL       time.Duration // how long cached responses stay fresh
	DumpsURL  string        // where clickstream dumps live
	Log       io.Writer     // progress for long downloads
}

// NewClient builds a client. contact should be a URL or email someone at
// Wikimedia could use to reach the operator if the client misbehaves.
func NewClient(contact, cacheDir string) *Client {
	ua := "illion-autofill/" + Version
	if contact != "" {
		ua += " (" + contact + ")"
	}
	return &Client{
		HTTP:      &http.Client{Timeout: 30 * time.Second},
		Dumps:     &http.Client{},
		UserAgent: ua,
		CacheDir:  cacheDir,
		TTL:       7 * 24 * time.Hour,
		DumpsURL:  "https://dumps.wikimedia.org/other/clickstream",
		Log:       io.Discard,
	}
}

type cached struct {
	Status  int       `json:"status"`
	Fetched time.Time `json:"fetched"`
	Body    string    `json:"body"`
}

// getJSON fetches a URL (or its cached copy) and decodes it into v.
func (c *Client) getJSON(ctx context.Context, url string, v any) error {
	body, status, err := c.get(ctx, url)
	if err != nil {
		return err
	}
	if status == http.StatusNotFound {
		return ErrNotFound
	}
	if status != http.StatusOK {
		return fmt.Errorf("GET %s: HTTP %d", url, status)
	}
	return json.Unmarshal([]byte(body), v)
}

func (c *Client) get(ctx context.Context, url string) (string, int, error) {
	path := c.cachePath(url)
	if path != "" {
		if raw, err := os.ReadFile(path); err == nil {
			var hit cached
			if json.Unmarshal(raw, &hit) == nil && time.Since(hit.Fetched) < c.TTL {
				return hit.Body, hit.Status, nil
			}
		}
	}

	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return "", 0, ctx.Err()
			case <-time.After(backoff(attempt, lastErr)):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return "", 0, err
		}
		req.Header.Set("User-Agent", c.UserAgent)
		req.Header.Set("Accept", "application/json")
		resp, err := c.HTTP.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			lastErr = &retryAfter{status: resp.StatusCode, wait: parseRetryAfter(resp.Header.Get("Retry-After"))}
			continue
		}
		if path != "" && (resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNotFound) {
			if raw, err := json.Marshal(cached{Status: resp.StatusCode, Fetched: time.Now(), Body: string(b)}); err == nil {
				_ = os.MkdirAll(filepath.Dir(path), 0o755)
				_ = os.WriteFile(path, raw, 0o644)
			}
		}
		return string(b), resp.StatusCode, nil
	}
	return "", 0, fmt.Errorf("GET %s: %w", url, lastErr)
}

func (c *Client) cachePath(url string) string {
	if c.CacheDir == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(url))
	h := hex.EncodeToString(sum[:])
	return filepath.Join(c.CacheDir, h[:2], h+".json")
}

type retryAfter struct {
	status int
	wait   time.Duration
}

func (r *retryAfter) Error() string { return "HTTP " + strconv.Itoa(r.status) }

func backoff(attempt int, last error) time.Duration {
	var ra *retryAfter
	if errors.As(last, &ra) && ra.wait > 0 {
		return min(ra.wait, 30*time.Second)
	}
	return time.Duration(1<<attempt) * 500 * time.Millisecond
}

func parseRetryAfter(s string) time.Duration {
	if n, err := strconv.Atoi(s); err == nil {
		return time.Duration(n) * time.Second
	}
	return 0
}
