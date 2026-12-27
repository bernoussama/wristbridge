package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"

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
	// A fresh folder needs nothing but serve. Where the environment names the
	// database, as in the container, whatever set it also prepares it.
	serving := len(os.Args) == 1 || os.Args[1] == "serve"
	if serving && os.Getenv("DATABASE_URL") == "" {
		if err := prepare(); err != nil {
			fmt.Fprintln(os.Stderr, "can't prepare this folder:", err)
			os.Exit(1)
		}
	}
	laravel.Run(bootstrap.Options())
}

// prepare writes the settings file and brings the database up to date.
func prepare() error {
	if err := errors.Join(commands.WriteEnv(".env"), os.MkdirAll("storage", 0o700)); err != nil {
		return err
	}
	program, err := os.Executable()
	if err != nil {
		return err
	}
	migrate := exec.Command(program, "migrate", "--force")
	migrate.Stdout, migrate.Stderr = os.Stderr, os.Stderr

	return migrate.Run()
}
