package cmd

import (
	"os"

	"github.com/calghar/gas-cli/internal/mcp"
	"github.com/spf13/cobra"
)

var mcpCmd = &cobra.Command{
	Use:   "mcp",
	Short: "Run an MCP (Model Context Protocol) server over stdio",
	Long: `Start a Model Context Protocol server on stdin/stdout.

Exposes gascli tools for profile management, PAT setup, directory rules,
repo configuration, and configuration health checks to MCP-capable AI clients.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		server := mcp.NewServer(version)
		return server.Serve(os.Stdin, os.Stdout)
	},
}

func init() {
	rootCmd.AddCommand(mcpCmd)
}
