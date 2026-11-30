package autofill

import (
	"context"
	"os/exec"
	"syscall"
)

// shellCommand runs a command line through cmd.exe exactly as written (Go's
// usual argument quoting would mangle quotes for cmd).
func shellCommand(ctx context.Context, line string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "cmd")
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: `cmd /S /C "` + line + `"`}
	return cmd
}
