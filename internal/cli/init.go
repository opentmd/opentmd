package cli

import (
	"fmt"

	"github.com/opentmd/opentmd-cli/internal/project"
	"github.com/spf13/cobra"
)

var initForce bool

var initCmd = &cobra.Command{
	Use:   "init",
	Short: "Generate an OPENTMD.md project instruction draft",
	Long: "Scan the working directory and write OPENTMD.md (stack, commands, layout).\n" +
		"Refuses to run when OPENTMD.md / CLAUDE.md / .atomcode.md already exists; --force replaces OPENTMD.md only.",
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		workDir, err := project.ResolveWorkDir("")
		if err != nil {
			return err
		}
		path, err := project.Init(workDir, initForce)
		if err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "已生成 %s\n", path)
		return nil
	},
}

func init() {
	initCmd.Flags().BoolVar(&initForce, "force", false, "Overwrite an existing OPENTMD.md")
	rootCmd.AddCommand(initCmd)
}
