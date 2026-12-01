// Command shirase watches an anime library and reports what is new.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "shirase:", err)
		os.Exit(1)
	}
}

const usage = `usage: shirase <command> [flags]

commands:
  run              scheduler: check the library, then send the digest
  sync             re-read the library from Jellyfin
  check            re-read AniList and record new events
  digest           send pending events and mark them delivered
  pending          print pending events without sending
  match list       titles that still need a manual decision
  match set <id> <anilist-id>   pin a title to an AniList entry
  version          print the version

flags:
  --config <path>  configuration file (default /config/config.yml)
  --once           with run: one cycle, then exit
  --dry-run        with digest: render the email, send nothing
  --save <file>    with digest: write the rendered html to a file`

func run(args []string) error {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usage)
		return errors.New("no command given")
	}

	cmd, rest := args[0], args[1:]
	switch cmd {
	case "version":
		fmt.Printf("shirase %s (%s %s/%s)\n", version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
		return nil
	case "run", "sync", "check", "digest", "pending", "match":
	default:
		fmt.Fprintln(os.Stderr, usage)
		return fmt.Errorf("unknown command %q", cmd)
	}

	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	configPath := fs.String("config", "", "path to the configuration file")
	once := fs.Bool("once", false, "run one cycle, then exit")
	dryRun := fs.Bool("dry-run", false, "with digest: render and report, do not send")
	savePath := fs.String("save", "", "with digest: write the rendered html to a file")

	// Flags may appear before or after positional arguments, which the standard
	// flag package does not allow on its own.
	flags, positional := splitArgs(rest)
	if err := fs.Parse(flags); err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	a, err := newApp(ctx, *configPath)
	if err != nil {
		return err
	}
	defer a.close()

	switch cmd {
	case "run":
		return a.run(ctx, *once)
	case "sync":
		return a.sync(ctx)
	case "check":
		return a.check(ctx)
	case "digest":
		return a.digest(ctx, digestOptions{send: !*dryRun, savePath: *savePath})
	case "pending":
		return a.pending(ctx)
	case "match":
		return a.match(ctx, positional)
	}
	return nil
}

// splitArgs separates flags from positional arguments so that
// `match set abc 123 --config x.yml` works as well as `--config x.yml`.
func splitArgs(args []string) (flags, positional []string) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--config" || arg == "-config":
			flags = append(flags, arg)
			if i+1 < len(args) {
				flags = append(flags, args[i+1])
				i++
			}
		case arg == "--once" || arg == "-once", arg == "--dry-run" || arg == "-dry-run":
			flags = append(flags, arg)
		case arg == "--save" || arg == "-save":
			flags = append(flags, arg)
			if i+1 < len(args) {
				flags = append(flags, args[i+1])
				i++
			}
		case strings.HasPrefix(arg, "--config=") || strings.HasPrefix(arg, "-config="):
			flags = append(flags, arg)
		default:
			positional = append(positional, arg)
		}
	}
	return flags, positional
}
