package main

import (
	"os"

	"missioncontrol/providers/mock"
)

func init() {
	register("mock-agent", subcommand{hidden: true, summary: "Scripted agent of the mock provider", run: func(args []string) int {
		return mock.Agent(args, os.Stdin, os.Stdout, os.Stderr)
	}})
}
