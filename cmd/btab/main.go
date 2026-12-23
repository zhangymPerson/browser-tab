package main

import (
	"os"

	"browser-tab/internal/cli"
)

func main() {
	os.Exit(cli.Execute())
}
