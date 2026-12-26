// Command amc is the command line of Agent Mission Control. Each subcommand is in its
// own file and registers itself in init.
package main

import (
	"fmt"
	"os"
	"sort"
	"time"
)

type subcommand struct {
	summary string
	run     func(args []string) int
	hidden  bool
}

var subcommands = map[string]subcommand{}

func register(name string, c subcommand) { subcommands[name] = c }

// processStart is as close to the provider's event as this program can get.
var processStart = time.Now()

func main() { os.Exit(dispatch(os.Args[1:])) }

func dispatch(args []string) int {
	if len(args) == 0 {
		return runStart(nil)
	}
	if args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
		usage(os.Stdout)
		return 0
	}
	c, ok := subcommands[args[0]]
	if !ok {
		fmt.Fprintf(os.Stderr, "amc: unknown command %q\n\n", args[0])
		usage(os.Stderr)
		return 2
	}
	return c.run(args[1:])
}

func usage(w *os.File) {
	fmt.Fprint(w, "Usage: amc [command] [arguments]\n\nWithout a command, amc starts Mission Control and opens the browser.\n\nCommands:\n")
	names := make([]string, 0, len(subcommands))
	for n, c := range subcommands {
		if !c.hidden {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(w, "  %-12s %s\n", n, subcommands[n].summary)
	}
}

func fail(err error) int {
	fmt.Fprintln(os.Stderr, "amc:", err)
	return 1
}
