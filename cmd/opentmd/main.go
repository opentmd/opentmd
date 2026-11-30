// Command opentmd is the OpenTMD terminal AI coding assistant.
package main

import (
	"os"

	"github.com/opentmd/opentmd-cli/internal/cli"
)

func main() {
	os.Exit(cli.Execute())
}
