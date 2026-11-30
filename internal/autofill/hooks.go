package autofill

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/content"
)

// HookRequest is what a user-written rarity source receives: the question
// and every candidate answer, with whatever the Wikimedia sources measured.
type HookRequest struct {
	Illion   string       `json:"illion"`
	Date     string       `json:"date"` // "pool" for unscheduled questions
	Question HookQuestion `json:"question"`
	Answers  []HookAnswer `json:"answers"`
	Tiers    []string     `json:"tiers"` // tier ids, most common first
}

// HookQuestion describes the question.
type HookQuestion struct {
	ID       string   `json:"id"`
	Prompt   string   `json:"prompt"`
	Hint     string   `json:"hint,omitempty"`
	Contexts []string `json:"contexts,omitempty"`
}

// HookAnswer describes one candidate answer.
type HookAnswer struct {
	ID      string           `json:"id"`
	Name    string           `json:"name"`
	Aliases []string         `json:"aliases,omitempty"`
	Wiki    string           `json:"wiki,omitempty"`    // article title on the primary wiki
	Signals map[string]int64 `json:"signals,omitempty"` // e.g. "pageviews:en.wikipedia": 47372
}

// HookResponse is what it sends back. Every field is optional.
type HookResponse struct {
	// Values are popularity numbers (bigger = more players would say it).
	// They become shares and are averaged with the other sources by weight.
	Values map[string]float64 `json:"values,omitempty"`
	// Tiers force an answer's tier (by tier id), overriding the maths. They
	// never touch answers a human reviewed or locked.
	Tiers map[string]string `json:"tiers,omitempty"`
	// Notes fill in an answer's note when it has none ("why it's worth knowing").
	Notes map[string]string `json:"notes,omitempty"`
}

// HookFunc is a rarity source written in Go (for forks of this engine).
type HookFunc func(ctx context.Context, req HookRequest) (HookResponse, error)

var (
	hooksMu sync.RWMutex
	hooks   = map[string]HookFunc{}
)

// RegisterHook makes fn available as <source kind="go" name="..."/>.
func RegisterHook(name string, fn HookFunc) {
	hooksMu.Lock()
	defer hooksMu.Unlock()
	hooks[name] = fn
}

// callHook runs one user-written source.
func callHook(ctx context.Context, src content.RaritySource, dir string, req HookRequest) (HookResponse, error) {
	timeout := time.Duration(src.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	body, err := json.Marshal(req)
	if err != nil {
		return HookResponse{}, err
	}
	var raw []byte
	switch src.Kind {
	case "go":
		hooksMu.RLock()
		fn, ok := hooks[src.Name]
		hooksMu.RUnlock()
		if !ok {
			return HookResponse{}, fmt.Errorf("no Go hook registered as %q", src.Name)
		}
		return fn(ctx, req)
	case "command":
		cmd := shellCommand(ctx, src.Command)
		cmd.Dir = dir
		cmd.Env = os.Environ() // API keys come from the environment, never from files
		cmd.Stdin = bytes.NewReader(body)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		if raw, err = cmd.Output(); err != nil {
			return HookResponse{}, fmt.Errorf("%s: %v %s", src.Command, err, strings.TrimSpace(lastLine(stderr.String())))
		}
	case "http":
		hr, err := http.NewRequestWithContext(ctx, http.MethodPost, src.URL, bytes.NewReader(body))
		if err != nil {
			return HookResponse{}, err
		}
		hr.Header.Set("Content-Type", "application/json")
		if src.TokenEnv != "" {
			if tok := os.Getenv(src.TokenEnv); tok != "" {
				hr.Header.Set("Authorization", "Bearer "+tok)
			}
		}
		resp, err := http.DefaultClient.Do(hr)
		if err != nil {
			return HookResponse{}, err
		}
		defer resp.Body.Close()
		raw, err = io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		if err != nil {
			return HookResponse{}, err
		}
		if resp.StatusCode != http.StatusOK {
			return HookResponse{}, fmt.Errorf("%s: HTTP %d %s", src.URL, resp.StatusCode, lastLine(string(raw)))
		}
	default:
		return HookResponse{}, fmt.Errorf("unknown hook kind %q", src.Kind)
	}
	var out HookResponse
	if err := json.Unmarshal(raw, &out); err != nil {
		return HookResponse{}, fmt.Errorf("%s replied with something that isn't JSON: %v", src.Key(), err)
	}
	return out, nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}
