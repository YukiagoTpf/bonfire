//go:build windows

package daemon

import (
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

// exec.Command puts each argument on the Windows command line with
// syscall.EscapeArg; wsl.exe splits it again like CommandLineToArgvW. The
// install scripts must come out as they went in.
func TestWSLScriptsSurviveTheWindowsCommandLine(t *testing.T) {
	for _, script := range []string{WSLInstallScript, WSLHolderInstallScript()} {
		args, err := windows.DecomposeCommandLine("wsl.exe -e sh -c " + syscall.EscapeArg(script))
		if err != nil || len(args) != 5 || args[4] != script {
			t.Fatalf("%q came out as %q (%v)", script, args, err)
		}
	}
}
