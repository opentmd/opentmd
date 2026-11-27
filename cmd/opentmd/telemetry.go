package main

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/opentmd/opentmd-cli/internal/config"
	"github.com/opentmd/opentmd-cli/internal/i18n"
	"github.com/opentmd/opentmd-cli/internal/telemetry"
	"github.com/spf13/cobra"
)

var telemetryUploadEndpoint string

var telemetryCmd = &cobra.Command{
	Use:   "telemetry",
	Short: "Anonymous telemetry (off by default)",
}

func telemetryBaseDir() string {
	dir, err := config.Dir()
	if err != nil {
		return ""
	}
	return dir
}

func telemetrySettings() telemetry.Settings {
	return telemetry.Resolve(telemetryBaseDir(), os.Getenv)
}

var telemetryStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show telemetry state and queued events",
	RunE: func(cmd *cobra.Command, args []string) error {
		s := telemetrySettings()
		fmt.Printf("telemetry: %s\n", enabledWord(s.Enabled))
		fmt.Printf("reason:    %s\n", s.Reason)
		fmt.Printf("queue:     %s\n", s.QueueDir)
		fmt.Printf("pending:   %d event(s)\n", telemetry.PendingEvents(s.QueueDir))
		if s.Endpoint == "" {
			fmt.Printf("endpoint:  (%s)\n", i18n.T(i18n.Resolve(os.Getenv), i18n.MsgTelemetryLocalOnly))
		} else {
			fmt.Printf("endpoint:  %s\n", s.Endpoint)
		}
		return nil
	},
}

var telemetryEnableCmd = &cobra.Command{
	Use:   "enable",
	Short: "Opt in to anonymous telemetry",
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := telemetry.Enable(telemetryBaseDir()); err != nil {
			return err
		}
		fmt.Println("telemetry: enabled (events queue locally; upload only with an explicit endpoint)")
		return nil
	},
}

var telemetryDisableCmd = &cobra.Command{
	Use:   "disable",
	Short: "Opt out of telemetry",
	RunE: func(cmd *cobra.Command, args []string) error {
		if err := telemetry.Disable(telemetryBaseDir()); err != nil {
			return err
		}
		fmt.Println("telemetry: disabled")
		return nil
	},
}

var telemetryDumpCmd = &cobra.Command{
	Use:   "dump",
	Short: "Print queued events to stdout",
	RunE: func(cmd *cobra.Command, args []string) error {
		s := telemetrySettings()
		files, err := telemetry.QueueFiles(s.QueueDir)
		if err != nil {
			return err
		}
		if len(files) == 0 {
			fmt.Println("no queued events")
			return nil
		}
		for _, f := range files {
			data, err := os.ReadFile(f)
			if err != nil {
				continue
			}
			_, _ = cmd.OutOrStdout().Write(data)
		}
		return nil
	},
}

var telemetryClearCmd = &cobra.Command{
	Use:   "clear",
	Short: "Delete queued events",
	RunE: func(cmd *cobra.Command, args []string) error {
		s := telemetrySettings()
		if err := telemetry.Clear(s.QueueDir); err != nil {
			return err
		}
		fmt.Println(i18n.T(i18n.Resolve(os.Getenv), i18n.MsgTelemetryQueueCleared))
		return nil
	},
}

var telemetryUploadCmd = &cobra.Command{
	Use:   "upload",
	Short: "Upload queued events to an explicit endpoint",
	RunE: func(cmd *cobra.Command, args []string) error {
		s := telemetrySettings()
		endpoint := telemetryUploadEndpoint
		if endpoint == "" {
			endpoint = s.Endpoint
		}
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		res := telemetry.Upload(ctx, s.QueueDir, endpoint, &http.Client{Timeout: 30 * time.Second})
		fmt.Printf("uploaded=%d dropped=%d retained=%d\n", res.Uploaded, res.Dropped, res.Retained)
		if res.RetryAfter > 0 {
			fmt.Printf("retry_after=%s\n", res.RetryAfter)
		}
		return res.Err
	},
}

func enabledWord(v bool) string {
	if v {
		return "enabled"
	}
	return "disabled"
}

func init() {
	telemetryUploadCmd.Flags().StringVar(&telemetryUploadEndpoint, "endpoint", "", "Telemetry ingest endpoint")
	telemetryCmd.AddCommand(telemetryStatusCmd, telemetryEnableCmd, telemetryDisableCmd, telemetryDumpCmd, telemetryClearCmd, telemetryUploadCmd)
	rootCmd.AddCommand(telemetryCmd)
}
