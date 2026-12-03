package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"tstorm/internal/profile"
)

func newListCommands() *cobra.Command {
	group := &cobra.Command{Use: "list", Short: "Discover implemented components"}
	group.AddCommand(&cobra.Command{
		Use: "profiles", Short: "List implemented rate profiles", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			profiles, err := profile.Builtins()
			if err != nil {
				return err
			}
			for _, name := range profiles.Names() {
				if _, err := fmt.Fprintln(cmd.OutOrStdout(), name); err != nil {
					return err
				}
			}
			return nil
		},
	})
	return group
}
