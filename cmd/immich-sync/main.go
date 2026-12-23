package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/zydtiger/immich-sync/internal/immichsync"
)

type boolFlag interface {
	IsBoolFlag() bool
}

func main() {
	if len(os.Args) < 2 {
		printUsage()
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch os.Args[1] {
	case "-h", "--help", "help":
		printUsage()
		os.Exit(0)
	case "preflight":
		os.Exit(runPreflight(ctx, os.Args[2:]))
	case "download":
		os.Exit(runDownload(ctx, os.Args[2:]))
	case "export":
		os.Exit(runExport(ctx, os.Args[2:]))
	case "post-sync":
		os.Exit(runPostSync(ctx, os.Args[2:]))
	case "run":
		os.Exit(runFull(ctx, os.Args[2:]))
	default:
		fmt.Fprintf(os.Stderr, "immich-sync: unknown command %q\n", os.Args[1])
		printUsage()
		os.Exit(2)
	}
}

func printUsage() {
	fmt.Fprintf(os.Stderr, `Usage:
  immich-sync preflight [--library PATH] [--auth PATH] [--pictures-dir DIR] [--offline] [--json]
  immich-sync download  [--library PATH] [--pictures-dir DIR] [--offline] [--json]
  immich-sync export    --out DIR [--library PATH] [--pictures-dir DIR] [--offline] [--json]
  immich-sync post-sync [--library PATH] [--auth PATH] [--pictures-dir DIR] [--offline] [--no-flags] [--no-stack] [--dry-run] [--json]
  immich-sync run       [--library PATH] [--auth PATH] [--pictures-dir DIR] [--offline] [--skip-download] [--skip-post-sync] [--keep-staging] [--dry-run] [--json]
`)
}

type commonFlags struct {
	library     string
	authPath    string
	picturesDir string
	offline     bool
	asJSON      bool
}

func bindCommonFlags(fs *flag.FlagSet) *commonFlags {
	c := &commonFlags{}
	fs.StringVar(&c.library, "library", "", "path to Apple Photos library (default: ~/Pictures/Photos Library.photoslibrary)")
	fs.StringVar(&c.authPath, "auth", "", "path to Immich auth.yml (default: ~/.config/immich/auth.yml)")
	fs.StringVar(&c.picturesDir, "pictures-dir", "", "APFS staging root directory (default: ~/Pictures)")
	fs.BoolVar(&c.offline, "offline", false, "pass --offline to uvx when invoking osxphotos")
	fs.BoolVar(&c.asJSON, "json", false, "emit structured JSON output")
	return c
}

func (c *commonFlags) toOptions() immichsync.CommonOptions {
	return immichsync.CommonOptions{
		Library:     c.library,
		AuthPath:    c.authPath,
		PicturesDir: c.picturesDir,
		Offline:     c.offline,
	}
}

func runPreflight(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("preflight", flag.ContinueOnError)
	common := bindCommonFlags(fs)
	if handled, code := parseFlags(fs, args, "immich-sync preflight [flags]"); handled {
		return code
	}
	report, err := immichsync.NewSyncer().Preflight(ctx, common.toOptions())
	if err != nil {
		fmt.Fprintf(os.Stderr, "immich-sync preflight: %v\n", err)
		return 1
	}
	return emitOutput(common.asJSON, report, immichsync.FormatPreflight(report))
}

func runDownload(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("download", flag.ContinueOnError)
	common := bindCommonFlags(fs)
	if handled, code := parseFlags(fs, args, "immich-sync download [flags]"); handled {
		return code
	}
	report, err := immichsync.NewSyncer().Download(ctx, common.toOptions())
	if err != nil {
		fmt.Fprintf(os.Stderr, "immich-sync download: %v\n", err)
		return 1
	}
	return emitOutput(common.asJSON, report, immichsync.FormatDownload(report))
}

func runExport(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	common := bindCommonFlags(fs)
	var outDir string
	fs.StringVar(&outDir, "out", "", "staging output directory on the same APFS volume as Photos library")
	if handled, code := parseFlags(fs, args, "immich-sync export --out DIR [flags]"); handled {
		return code
	}
	if strings.TrimSpace(outDir) == "" {
		fmt.Fprintln(os.Stderr, "immich-sync export: --out is required")
		return 2
	}
	report, err := immichsync.NewSyncer().Export(ctx, immichsync.ExportOptions{
		CommonOptions: common.toOptions(),
		OutDir:        outDir,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "immich-sync export: %v\n", err)
		return 1
	}
	return emitOutput(common.asJSON, report, immichsync.FormatExport(report))
}

func runPostSync(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("post-sync", flag.ContinueOnError)
	common := bindCommonFlags(fs)
	var noFlags, noStack, dryRun bool
	fs.BoolVar(&noFlags, "no-flags", false, "skip syncing Hidden and Favorite flags")
	fs.BoolVar(&noStack, "no-stack", false, "skip stacking RAW+JPEG pairs and pruning album RAWs")
	fs.BoolVar(&dryRun, "dry-run", false, "resolve server asset IDs and report planned updates without mutating Immich")
	if handled, code := parseFlags(fs, args, "immich-sync post-sync [flags]"); handled {
		return code
	}
	report, err := immichsync.NewSyncer().PostSync(ctx, immichsync.PostSyncOptions{
		CommonOptions: common.toOptions(),
		NoFlags:       noFlags,
		NoStack:       noStack,
		DryRun:        dryRun,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "immich-sync post-sync: %v\n", err)
		return 1
	}
	return emitOutput(common.asJSON, report, immichsync.FormatPostSync(report))
}

func runFull(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	common := bindCommonFlags(fs)
	var skipDownload, skipPostSync, keepStaging, dryRun bool
	fs.BoolVar(&skipDownload, "skip-download", false, "skip PhotoKit download of missing cloud originals")
	fs.BoolVar(&skipPostSync, "skip-post-sync", false, "skip Hidden/Favorite flag sync and RAW+JPEG stacking")
	fs.BoolVar(&keepStaging, "keep-staging", false, "preserve hardlinked staging directory after upload")
	fs.BoolVar(&dryRun, "dry-run", false, "run preflight only without downloading, exporting, uploading, or mutating Immich")
	if handled, code := parseFlags(fs, args, "immich-sync run [flags]"); handled {
		return code
	}
	report, err := immichsync.NewSyncer().Run(ctx, immichsync.RunOptions{
		CommonOptions: common.toOptions(),
		SkipDownload:  skipDownload,
		SkipPostSync:  skipPostSync,
		KeepStaging:   keepStaging,
		DryRun:        dryRun,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "immich-sync run: %v\n", err)
		return 1
	}
	return emitOutput(common.asJSON, report, immichsync.FormatRun(report))
}

func emitOutput(asJSON bool, payload any, formatted string) int {
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(payload); err != nil {
			fmt.Fprintf(os.Stderr, "immich-sync: encode json: %v\n", err)
			return 1
		}
		return 0
	}
	fmt.Print(formatted)
	return 0
}

func permuteFlags(fs *flag.FlagSet, args []string) []string {
	var flags, pos []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			pos = append(pos, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") && arg != "-" {
			flags = append(flags, arg)
			trimmed := strings.TrimLeft(arg, "-")
			if strings.Contains(trimmed, "=") || trimmed == "h" || trimmed == "help" {
				continue
			}
			f := fs.Lookup(trimmed)
			if f == nil {
				continue
			}
			if bf, ok := f.Value.(boolFlag); ok && bf.IsBoolFlag() {
				continue
			}
			if i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
			continue
		}
		pos = append(pos, arg)
	}
	if len(pos) == 0 {
		return flags
	}
	return append(append(flags, "--"), pos...)
}

func parseFlags(fs *flag.FlagSet, args []string, usage string) (handled bool, code int) {
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: %s\n", usage)
		fs.PrintDefaults()
	}
	if err := fs.Parse(permuteFlags(fs, args)); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return true, 0
		}
		return true, 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "immich-sync: unexpected positional arguments: %s\n", strings.Join(fs.Args(), " "))
		return true, 2
	}
	return false, 0
}
