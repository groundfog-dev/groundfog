// Command groundfog is a local emulator for Google Cloud services.
package main

import (
	"errors"
	"fmt"
	"os"

	"groundfog.dev/internal/agent"
	"groundfog.dev/internal/cli"
	"groundfog.dev/services"
)

func main() {
	agent.Main() // runs an in-container agent and exits when GROUNDFOG_AGENT is set
	if err := cli.New(services.Factories()).Execute(); err != nil {
		var exit *cli.ExitError
		if errors.As(err, &exit) {
			os.Exit(exit.Code)
		}
		fmt.Fprintln(os.Stderr, "groundfog:", err)
		os.Exit(1)
	}
}
