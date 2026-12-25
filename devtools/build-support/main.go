package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"

	"github.com/asari194617/audacity-tools/devtools/internal/buildsource"
)

const usage = `Usage:
  build-support pins {audacity-version|qt-version|qt-source-url|qt-checksums|github-outputs}
  build-support verify-audacity [--packaging] SOURCE
  build-support dependencies {go|audacity|qt} {--check|--version VERSION}`

func main() {
	root, err := os.Getwd()
	if err == nil {
		err = run(root, os.Args[1:], os.Stdout)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
}

func run(root string, args []string, output io.Writer) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	pins, err := buildsource.Load(root)
	if err != nil {
		return err
	}
	switch args[0] {
	case "pins":
		if len(args) == 2 {
			return printPin(output, pins, args[1])
		}
	case "verify-audacity":
		flags := flag.NewFlagSet("verify-audacity", flag.ContinueOnError)
		packaging := flags.Bool("packaging", false, "verify Git checkout and emit the NUL-delimited tracked file list")
		if err := flags.Parse(args[1:]); err != nil {
			return err
		}
		if flags.NArg() == 1 {
			list, err := buildsource.Verify(flags.Arg(0), pins.Audacity, *packaging)
			if err == nil && *packaging {
				_, err = output.Write(list)
			}
			return err
		}
	case "dependencies":
		if len(args) >= 3 {
			updater := dependencyUpdater{root: root, pins: pins, fetch: releaseFetch(nil)}
			return updater.run(args[1], args[2:], output)
		}
	}
	return errors.New(usage)
}

func printPin(output io.Writer, pins buildsource.Pins, field string) error {
	var err error
	switch field {
	case "audacity-version":
		_, err = fmt.Fprintln(output, pins.Audacity.Version)
	case "qt-version":
		_, err = fmt.Fprintln(output, pins.QT.Version)
	case "qt-source-url":
		_, err = fmt.Fprintln(output, buildsource.QtSourceURL(pins.QT.Version))
	case "qt-checksums":
		for _, module := range slices.Sorted(maps.Keys(pins.QT.SourceSHA256)) {
			if _, err := fmt.Fprintln(output, module, pins.QT.SourceSHA256[module]); err != nil {
				return err
			}
		}
	case "github-outputs":
		_, err = fmt.Fprintf(output, "audacity_version=%s\naudacity_revision=%s\nqt_version=%s\n",
			pins.Audacity.Version, pins.Audacity.Revision, pins.QT.Version)
	default:
		err = errors.New(usage)
	}
	return err
}
