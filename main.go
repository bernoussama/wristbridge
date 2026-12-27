package main

import (
	"fmt"
	"os"

	laravel "go.laravel.com"

	"app/bootstrap"
	"app/commands"
	"app/sandbox"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == sandbox.Argument {
		if err := sandbox.Child(os.Stdin, os.Stdout); err != nil {
			os.Exit(1)
		}

		return
	}

	private()
	// setup needs the settings file before the application reads it.
	if len(os.Args) > 1 && os.Args[1] == "setup" {
		if err := commands.WriteEnv(".env"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	laravel.Run(bootstrap.Options())
}
