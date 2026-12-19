package cmd

import (
	"fmt"
	"os"

	"github.com/calghar/gas-cli/internal/doctor"
	"github.com/spf13/cobra"
)

var doctorCmd = &cobra.Command{
	Use:     "doctor",
	Aliases: []string{"check", "validate"},
	Short:   "Validate git, credentials, and GitHub CLI configuration files",
	Long: `Check configuration files for format, permissions, and consistency.

Validates:
  - ~/.gascli/config.json
  - ~/.gitconfig and includeIf targets
  - ~/.config/git/profiles/*.gitconfig
  - ~/.config/git/credentials/*.git-credentials
  - ~/.config/gh/* files (YAML syntax and permissions)`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		report, err := doctor.Run()
		if err != nil {
			return err
		}
		report.Render(os.Stdout)
		if !report.OK() {
			return fmt.Errorf("%d configuration check(s) failed", report.Failed)
		}
		return nil
	},
}

func init() {
	rootCmd.AddCommand(doctorCmd)
}
