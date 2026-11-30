package app

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/dorkcubed/Make-Your-Own-Illion/internal/manage"
)

// GitSync commits whatever changed under the games folder (new questions,
// filled answers, admin edits) and pushes it, so the repository stays a
// backup of the host. It never force-pushes: if the remote moved, it rebases
// first, and if that fails it stops and reports.
//
// Keep that repository PRIVATE when you host the game yourself - a public one
// shows tomorrow's answers to anyone.
func GitSync(ctx context.Context, gamesDir string) (string, error) {
	manage.Mu.Lock()
	defer manage.Mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	git := func(args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		err := cmd.Run()
		return strings.TrimSpace(out.String()), err
	}
	if _, err := git("rev-parse", "--is-inside-work-tree"); err != nil {
		return "", fmt.Errorf("%s isn't in a git repository", gamesDir)
	}
	if out, err := git("add", "-A", "--", gamesDir); err != nil {
		return "", fmt.Errorf("git add: %s", out)
	}
	committed := false
	if _, err := git("diff", "--cached", "--quiet"); err != nil { // exit 1 = there are changes
		msg := "illion: content update " + time.Now().UTC().Format("2006-01-02 15:04")
		if out, err := git("commit", "-m", msg); err != nil {
			return "", fmt.Errorf("git commit: %s", out)
		}
		committed = true
	}
	if out, err := git("pull", "--rebase", "--autostash"); err != nil {
		git("rebase", "--abort")
		return "", fmt.Errorf("git pull --rebase failed, nothing pushed (resolve it by hand): %s", lastLine(out))
	}
	ahead, _ := git("rev-list", "--count", "@{u}..HEAD")
	if ahead == "0" || ahead == "" {
		if committed {
			return "committed", nil
		}
		return "", nil
	}
	if out, err := git("push"); err != nil {
		return "", fmt.Errorf("git push: %s", lastLine(out))
	}
	return "pushed " + ahead + " commit(s)", nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}
