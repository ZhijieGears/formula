package main

import (
	"os"

	gearkit "github.com/ZhijieGears/gearkit/go"

	"github.com/ZhijieGears/formula"
)

var version = "dev"

func main() {
	os.Exit(gearkit.Main(gearkit.Gear{
		Name: "formula", Version: version, Manifest: formula.Manifest, Open: formula.Open,
	}, os.Args[1:], os.Stdout, os.Stderr))
}
