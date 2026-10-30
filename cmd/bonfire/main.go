// Command bonfire is the per-machine daemon, its CLI, and the agent hook
// helper (docs/architecture.md §3).
package main

import (
	"fmt"
	"os"

	"github.com/YukiagoTpf/bonfire/internal/version"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println("bonfire", version.Version)
		return
	}
	fmt.Fprintln(os.Stderr, "usage: bonfire version")
	os.Exit(2)
}
