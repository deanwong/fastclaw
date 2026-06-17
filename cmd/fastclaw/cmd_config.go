package main

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/fastclaw-ai/fastclaw/internal/agentcli"
)

// configCmd manages system-scope runtime configuration without requiring
// an existing agent. Per-agent settings stay under `agents config`.
func configCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Read or update system runtime configuration",
	}
	cmd.AddCommand(configGetCmd())
	cmd.AddCommand(configSetCmd())
	return cmd
}

func configGetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "get [key]",
		Short: "Read system runtime configuration",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := openStoreFromEnv()
			if err != nil {
				return err
			}
			defer st.Close()
			key := ""
			if len(args) == 1 {
				key = args[0]
			}
			value, err := agentcli.GetSystemConfig(context.Background(), st, key)
			if err != nil {
				return err
			}
			return printValue(value)
		},
	}
}

func configSetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "set <key> <value>",
		Short: "Update system runtime configuration",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			st, err := openStoreFromEnv()
			if err != nil {
				return err
			}
			defer st.Close()
			if err := agentcli.SetSystemConfig(context.Background(), st, args[0], args[1]); err != nil {
				return err
			}
			fmt.Printf("Set %s\n", args[0])
			notifyGatewayReload()
			return nil
		},
	}
}
