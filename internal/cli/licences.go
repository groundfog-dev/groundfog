package cli

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"groundfog.dev/internal/notices"
)

func licencesCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "licences",
		Aliases: []string{"licenses"},
		Short:   "Print groundfog's licence and the Third-party notices",
		Long: `Print groundfog's own licence and then the Third-party notices: the
copyright and licence texts of the third-party code in this binary, with each
package's version and the URL of its source.

Release binaries have the notices. A build without them prints groundfog's
licence alone and exits 1.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()
			if _, err := fmt.Fprint(out, notices.Licence); err != nil {
				return err
			}
			if notices.ThirdParty == "" {
				return errors.New("this build has no Third-party notices; in a groundfog checkout, `just notices` generates them for the next build")
			}
			_, err := fmt.Fprintf(out, "\n%s", notices.ThirdParty)
			return err
		},
	}
}
