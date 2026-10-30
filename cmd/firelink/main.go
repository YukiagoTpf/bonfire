// Command firelink is the hub (docs/architecture.md §3).
package main

import (
	"fmt"
	"os"

	"github.com/YukiagoTpf/bonfire/internal/version"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println("firelink", version.Version)
		return
	}
	fmt.Fprintln(os.Stderr, "usage: firelink version")
	os.Exit(2)
}
