package main

import (
	"context"
	"os"

	"github.com/yujinping/ces/ces-cli/internal/app"
)

var version = "0.8.0"

func main() {
	os.Exit(app.Run(context.Background(), os.Args[1:], app.Dependencies{
		Stdout:    os.Stdout,
		Stderr:    os.Stderr,
		LookupEnv: os.LookupEnv,
		HomeDir:   os.UserHomeDir,
		Version:   version,
	}))
}
