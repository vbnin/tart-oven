package main

import (
	"flag"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"

	tartoven "tart-oven"
	"tart-oven/internal/server"
)

// uninstallWords splits the arguments of "uninstall" into the words the command
// reads (--all, --yes, and anything else for the usage error) and the -state
// flag with its value, which the flag set reads.
func uninstallWords(args []string) (words, flagArgs []string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-state" || a == "--state":
			flagArgs = append(flagArgs, a)
			if i+1 < len(args) {
				i++
				flagArgs = append(flagArgs, args[i])
			}
		case strings.HasPrefix(a, "-state=") || strings.HasPrefix(a, "--state="):
			flagArgs = append(flagArgs, a)
		default:
			words = append(words, a)
		}
	}
	return words, flagArgs
}

func main() {
	home, _ := os.UserHomeDir()
	defaultState := filepath.Join(home, ".tart-oven", "state.json")

	// An optional leading command ("start", "status", ...) comes before flags.
	cmd, args := "serve", os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}

	// `token agent create name -state path`, `run-app vm App.app -state path`,
	// `crash-reports vm -state path` and `crash-report vm file -state path`: the
	// leading words precede the flags too.
	var sub []string
	if cmd == "token" || cmd == "run-app" || cmd == "crash-reports" || cmd == "crash-report" {
		n := 0
		for n < len(args) && !strings.HasPrefix(args[n], "-") {
			n++
		}
		sub, args = args[:n], args[n:]
	}
	// `uninstall --all --yes`: those words go to the command, -state to the flags.
	if cmd == "uninstall" {
		sub, args = uninstallWords(args)
	}

	flags := flag.NewFlagSet("tart-oven", flag.ExitOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	listenFlag := flags.String("listen", "", "host:port to bind (overrides config)")
	stateFlag := flags.String("state", defaultState, "path to state.json")
	versionFlag := flags.Bool("version", false, "print version and exit")
	flags.Parse(args)
	if *versionFlag {
		fmt.Println(tartoven.Version)
		return
	}
	if cmd != "serve" {
		// Positional arguments after the flags (run-app's VM and app) go to the command too.
		os.Exit(runCommand(cmd, *stateFlag, append(sub, flags.Args()...)...))
	}

	if err := os.MkdirAll(filepath.Dir(*stateFlag), 0o755); err != nil {
		log.Fatalf("cannot create state dir: %v", err)
	}

	if err := server.Run(*stateFlag, *listenFlag); err != nil {
		log.Fatalf("server: %v", err)
	}
}
