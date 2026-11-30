package wiki

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/textnorm"
)

// Clickstream reports, for each context article, how many times readers
// clicked from it to other articles in the latest monthly clickstream dump
// (https://meta.wikimedia.org/wiki/Research:Wikipedia_clickstream). It
// measures popularity *in context*: clicks from "Copa Libertadores" to each
// club, rather than how famous each club is overall.
//
// Dumps are large (hundreds of MB for English), so the dump is streamed once
// and only the rows for the requested contexts are kept; those are cached
// per context so later runs don't download anything. Titles are keyed with
// spaces, e.g. result["Copa Libertadores"]["Santos FC"].
func (c *Client) Clickstream(ctx context.Context, project string, contexts []string, now time.Time) (map[string]map[string]int64, error) {
	lang, kind, _ := strings.Cut(project, ".")
	if kind != "wikipedia" {
		return nil, fmt.Errorf("clickstream only exists for Wikipedias, not %s", project)
	}
	out := map[string]map[string]int64{}
	if len(contexts) == 0 {
		return out, nil
	}
	month, err := c.latestClickstream(ctx, lang, now)
	if err != nil {
		return nil, err
	}

	// Serve what we can from the cache.
	var missing []string
	for _, ctxTitle := range contexts {
		if hit, ok := c.readClickCache(lang, month, ctxTitle); ok {
			out[ctxTitle] = hit
		} else {
			missing = append(missing, ctxTitle)
		}
	}
	if len(missing) == 0 {
		return out, nil
	}

	want := map[string]string{} // "Copa_Libertadores" -> "Copa Libertadores"
	for _, t := range missing {
		want[strings.ReplaceAll(t, " ", "_")] = t
		out[t] = map[string]int64{}
	}
	u := c.dumpURL(lang, month)
	fmt.Fprintf(c.Log, "  streaming %s for %d context article(s) - this can take a few minutes\n", u, len(missing))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", c.UserAgent)
	resp, err := c.Dumps.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: HTTP %d", u, resp.StatusCode)
	}
	if err := scanClickstream(resp.Body, want, out); err != nil {
		return nil, fmt.Errorf("reading %s: %w", u, err)
	}
	for _, t := range missing {
		c.writeClickCache(lang, month, t, out[t])
	}
	return out, nil
}

// scanClickstream reads a gzipped clickstream TSV (prev, curr, type, n) and
// adds up clicks from the wanted source articles.
func scanClickstream(r io.Reader, want map[string]string, out map[string]map[string]int64) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return err
	}
	defer gz.Close()
	sc := bufio.NewScanner(gz)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		line := sc.Text()
		tab := strings.IndexByte(line, '\t')
		if tab < 0 {
			continue
		}
		ctxTitle, ok := want[line[:tab]]
		if !ok {
			continue
		}
		f := strings.Split(line, "\t")
		if len(f) != 4 || f[2] != "link" {
			continue
		}
		n, err := strconv.ParseInt(f[3], 10, 64)
		if err != nil {
			continue
		}
		out[ctxTitle][strings.ReplaceAll(f[1], "_", " ")] += n
	}
	return sc.Err()
}

func (c *Client) dumpURL(lang, month string) string {
	return fmt.Sprintf("%s/%s/clickstream-%swiki-%s.tsv.gz", strings.TrimRight(c.DumpsURL, "/"), month, lang, month)
}

// latestClickstream finds the newest published month (dumps appear a few
// days into the following month).
func (c *Client) latestClickstream(ctx context.Context, lang string, now time.Time) (string, error) {
	first := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	for back := 1; back <= 3; back++ {
		month := first.AddDate(0, -back, 0).Format("2006-01")
		req, err := http.NewRequestWithContext(ctx, http.MethodHead, c.dumpURL(lang, month), nil)
		if err != nil {
			return "", err
		}
		req.Header.Set("User-Agent", c.UserAgent)
		resp, err := c.HTTP.Do(req)
		if err != nil {
			return "", err
		}
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			return month, nil
		}
	}
	return "", errors.New("no clickstream dump found for the last three months")
}

func (c *Client) clickCachePath(lang, month, ctxTitle string) string {
	if c.CacheDir == "" {
		return ""
	}
	name := textnorm.Compact(textnorm.Key(ctxTitle))
	if len(name) > 60 {
		name = name[:60]
	}
	return filepath.Join(c.CacheDir, "clickstream", lang+"-"+month, fmt.Sprintf("%s-%x.json", name, fnv32(ctxTitle)))
}

func (c *Client) readClickCache(lang, month, ctxTitle string) (map[string]int64, bool) {
	p := c.clickCachePath(lang, month, ctxTitle)
	if p == "" {
		return nil, false
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return nil, false
	}
	var m map[string]int64
	if json.Unmarshal(raw, &m) != nil {
		return nil, false
	}
	return m, true
}

func (c *Client) writeClickCache(lang, month, ctxTitle string, m map[string]int64) {
	p := c.clickCachePath(lang, month, ctxTitle)
	if p == "" {
		return
	}
	if raw, err := json.Marshal(m); err == nil {
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		_ = os.WriteFile(p, raw, 0o644)
	}
}

func fnv32(s string) uint32 {
	h := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h
}
