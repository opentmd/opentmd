package main

import (
	"context"
	"fmt"

	"github.com/opentmd/opentmd-cli/internal/upgrade"
	"github.com/spf13/cobra"
)

var (
	upgradeCheck   bool
	upgradeForce   bool
	upgradeVersion string
	upgradeChannel string
)

var upgradeCmd = &cobra.Command{
	Use:     "upgrade",
	Aliases: []string{"update"},
	Short:   "Upgrade opentmd to the latest release",
	Long: "Download the latest GitHub release for this OS/arch, verify its sha256 and replace the running binary.\n" +
		"Channels: stable (default), beta, nightly via --channel or OPENTMD_CHANNEL.\n" +
		"Set OPENTMD_REPO to use a fork.",
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		out := cmd.OutOrStdout()
		res, err := upgrade.Run(context.Background(), upgrade.Options{
			Current: Version,
			Version: upgradeVersion,
			Channel: upgradeChannel,
		}, upgradeCheck, upgradeForce)
		if err != nil {
			return err
		}
		switch {
		case res.Updated:
			fmt.Fprintf(out, "Upgraded %s -> %s\n", res.Current, res.Latest)
		case upgradeCheck && (upgradeForce || upgradeVersion != "" || upgrade.Newer(res.Current, res.Latest)):
			fmt.Fprintf(out, "New version available: %s (current %s). Run `opentmd upgrade`.\n", res.Latest, res.Current)
		default:
			fmt.Fprintf(out, "Already up to date (%s).\n", res.Current)
		}
		return nil
	},
}

func init() {
	upgradeCmd.Flags().BoolVar(&upgradeCheck, "check", false, "Only check for a newer version")
	upgradeCmd.Flags().BoolVar(&upgradeForce, "force", false, "Reinstall even if already up to date")
	upgradeCmd.Flags().StringVar(&upgradeVersion, "version", "", "Install a specific tag (e.g. v0.2.0)")
	upgradeCmd.Flags().StringVar(&upgradeChannel, "channel", "", "Release channel: stable|beta|nightly (default: OPENTMD_CHANNEL or inferred)")
	rootCmd.AddCommand(upgradeCmd)
}
