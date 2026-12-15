package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jobop/bard/internal/onboard"
	"github.com/mattn/go-isatty"
)

func startupSetup(mode string) error {
	if mode == "skip" {
		return nil
	}
	if mode == "prompt" && (!isatty.IsTerminal(os.Stdin.Fd()) || !isatty.IsTerminal(os.Stderr.Fd())) {
		return nil
	}
	return setup(mode, nil, os.Stdin, os.Stderr)
}

func setup(mode string, names []string, in io.Reader, out io.Writer) error {
	plans, err := onboard.Plans(names, mode == "uninstall")
	if err != nil {
		return err
	}
	var pending []onboard.Plan
	conflicts := false
	for _, p := range plans {
		if mode == "doctor" || p.Conflict() || len(p.Changes) > 0 || len(names) > 0 {
			fmt.Fprintf(out, "%s: %s (%s)\n", p.Name, p.Status, p.Root)
		}
		if p.Conflict() {
			conflicts = true
		}
		if len(p.Changes) > 0 {
			pending = append(pending, p)
		}
	}
	if mode == "doctor" {
		return nil
	}
	if conflicts && mode != "prompt" {
		return fmt.Errorf("resolve conflicts or select one harness with bard %s NAME", mode)
	}
	if len(pending) == 0 {
		return nil
	}
	if mode == "prompt" {
		fmt.Fprint(out, "Install or update the listed Bard plugins and skills for this user? [y/N] ")
		line, _ := bufio.NewReader(in).ReadString('\n')
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "yes", "y":
		default:
			return nil
		}
	}
	for _, p := range pending {
		if err := p.Apply(); err != nil {
			return fmt.Errorf("%s: %w", p.Name, err)
		}
		fmt.Fprintf(out, "%s: %s completed\n", p.Name, p.Status)
	}
	fmt.Fprintln(out, "Restart any running harness to pick up the changes.")
	return nil
}
