package main

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"missioncontrol/providers/claudecode"
)

func init() {
	register("integrate", subcommand{summary: "Show, add or remove the hooks of a provider", run: func(args []string) int {
		if err := integrate(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return 0
			}
			return fail(err)
		}
		return 0
	}})
}

func integrate(args []string) error {
	fs := flag.NewFlagSet("amc integrate", flag.ContinueOnError)
	fs.Usage = func() {
		fmt.Fprint(fs.Output(), "Usage: amc integrate claude-code [--write | --remove] [--settings-file PATH]\n\nWithout --write or --remove it only prints the hooks.\n\n")
		fs.PrintDefaults()
	}
	write := fs.Bool("write", false, "add the hooks to the settings file; a backup is made next to it")
	remove := fs.Bool("remove", false, "remove the hooks of Mission Control from the settings file")
	file := fs.String("settings-file", "", "the settings file to change; there is no default")
	amc := fs.String("amc", "", "path of the amc program to put into the hooks (default: this program)")
	provider := ""
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		provider, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return err
	}
	if provider != claudecode.ID || fs.NArg() > 0 {
		return fmt.Errorf("name the provider: amc integrate %s", claudecode.ID)
	}
	if *amc == "" {
		self, err := os.Executable()
		if err != nil {
			return err
		}
		*amc = self
	}
	path, err := filepath.Abs(*amc)
	if err != nil {
		return err
	}
	if *write && *remove {
		return errors.New("use --write or --remove, not both")
	}
	if !*write && !*remove {
		b, err := claudecode.ObservationHooks(path)
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(b)
		return err
	}
	if *file == "" {
		return errors.New("--settings-file is required: name the file that may be changed")
	}
	target, err := filepath.Abs(*file)
	if err != nil {
		return err
	}
	backup, err := claudecode.Integrate(target, path, *remove)
	if err != nil {
		return err
	}
	switch {
	case backup != "":
		fmt.Printf("Changed %s\nBackup: %s\n", target, backup)
	case *write:
		fmt.Printf("The hooks are in %s\n", target)
	default:
		fmt.Printf("There are no hooks of Mission Control in %s\n", target)
	}
	return nil
}
