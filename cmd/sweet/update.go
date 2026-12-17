package main

import (
	"context"
	"flag"
	"fmt"
	"os"

	"github.com/justdoswift/sweet/sweet"
)

// runUpdate implements `sweet update` / `sweet upgrade`. It replaces the
// installed release in place; the current conversation, if any, is not
// touched, and the new version starts on the next launch.
func runUpdate(args []string) int {
	fs := flag.NewFlagSet("sweet update", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	check := fs.Bool("check", false, "only report whether a newer version is available")
	force := fs.Bool("force", false, "reinstall even when the version is not newer")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 {
		fmt.Fprintf(os.Stderr, "sweet update: unexpected argument %q\n", fs.Arg(0))
		return 2
	}

	res, err := sweet.Update(context.Background(), sweet.UpdateOptions{
		CurrentVersion: sweet.Version,
		CheckOnly:      *check,
		Force:          *force,
		Progress:       func(s string) { fmt.Fprintln(os.Stderr, s) },
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "sweet update:", err)
		return 1
	}
	switch {
	case res.Updated:
		fmt.Printf("Updated sweet %s → %s\n", res.Current, res.Latest)
		fmt.Printf("Installed at %s; restart Sweet to use it.\n", res.Path)
	case res.Available && *check:
		fmt.Printf("New version available: sweet %s → %s\n", res.Current, res.Latest)
		fmt.Println("Run `sweet update` to install it.")
	case res.Available && !*check:
		fmt.Printf("sweet %s is up to date\n", res.Current)
	default:
		if res.Latest != "" && res.Latest != res.Current {
			if cmp, err := sweet.CompareVersions(res.Latest, res.Current); err == nil && cmp < 0 {
				fmt.Printf("sweet %s is newer than the latest release %s; nothing to update.\n", res.Current, res.Latest)
				return 0
			}
		}
		fmt.Printf("sweet %s is up to date\n", res.Current)
	}
	return 0
}
