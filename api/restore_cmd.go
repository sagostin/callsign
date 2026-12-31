package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"callsign/config"
	"callsign/models"
	"callsign/services/backup"

	"filippo.io/age"
)

const restoreUsage = `Usage: callsign-api restore [--dry-run] [--yes] [--force] [--files-only] [--identity <file>] <archive>

Checks a system backup (every file against its checksum, the database
dump, and that this server's ENCRYPTION_KEY and ENCRYPTION_SALT open its
secrets), then replaces this server's database with the backup's and
writes its files back. Run it with the API stopped, on a fresh install
with the backed-up server's .env secrets.

  --dry-run  check only; change nothing
  --yes      don't ask before restoring
  --force    restore even while something else is connected to the database
  --files-only  write the files back and leave the database alone: for one of
             several servers on a database, that has lost its files
  --identity an age private key file, for an encrypted off-site copy (.age)
`

// restoreMain runs "callsign-api restore …" and returns the exit code.
func restoreMain(cfg *config.Config, args []string, in io.Reader, out io.Writer) int {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.Usage = func() { fmt.Fprint(out, restoreUsage) }
	dry := fs.Bool("dry-run", false, "")
	yes := fs.Bool("yes", false, "")
	force := fs.Bool("force", false, "")
	files := fs.Bool("files-only", false, "")
	identity := fs.String("identity", "", "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 1 {
		if err == nil {
			fs.Usage()
		}
		return 2
	}
	if err := models.FindDatabase(cfg); err != nil && !*files {
		fmt.Fprintln(out, err)
		return 1
	}
	rs := backup.NewRestorer(cfg)
	rs.FilesOnly = *files
	if *identity != "" {
		f, err := os.Open(*identity)
		if err != nil {
			fmt.Fprintf(out, "Can't read the identity file: %v\n", err)
			return 1
		}
		ids, err := age.ParseIdentities(f)
		f.Close()
		if err != nil {
			fmt.Fprintf(out, "The identity file has no age private key: %v\n", err)
			return 1
		}
		rs.Identities = ids
	}
	return runRestore(rs, fs.Arg(0), *dry, *yes, *force, in, out)
}

func runRestore(rs *backup.Restorer, archive string, dry, yes, force bool, in io.Reader, out io.Writer) int {
	ctx := context.Background()
	fmt.Fprintf(out, "Checking %s…\n", archive)
	rep, err := rs.Check(ctx, archive)
	if err != nil {
		fmt.Fprintf(out, "Can't restore: %v\n", err)
		return 1
	}
	defer rep.Close()

	if !rep.CreatedAt.IsZero() {
		fmt.Fprintf(out, "Backup of %s, made %s", orUnknown(rep.Host), rep.CreatedAt.Local().Format("2006-01-02 15:04 MST"))
		if !rep.IncludesRecordings {
			fmt.Fprint(out, " (without call recordings)")
		}
		fmt.Fprintln(out)
	}
	folders := make([]string, 0, len(rep.Files))
	for f := range rep.Files {
		folders = append(folders, f)
	}
	sort.Strings(folders)
	parts := []string{"the database"}
	for _, f := range folders {
		parts = append(parts, fmt.Sprintf("%d %s", rep.Files[f], f))
	}
	fmt.Fprintf(out, "Contains %s; %s checked.\n", strings.Join(parts, ", "), size(rep.Bytes))
	if rep.Key != "" {
		fmt.Fprintf(out, "Key: %s.\n", rep.Key)
	}
	for _, w := range rep.Warnings {
		fmt.Fprintf(out, "Warning: %s\n", w)
	}
	if !rep.OK() {
		fmt.Fprintln(out, "Can't restore:")
		for _, p := range rep.Problems {
			fmt.Fprintf(out, "  - %s\n", p)
		}
		return 1
	}
	fmt.Fprintln(out, "The archive checks out.")
	if dry {
		fmt.Fprintln(out, "Dry run: nothing was changed.")
		return 0
	}

	if !yes {
		what := "This replaces this server's whole database and writes the backup's files over its own."
		if rs.FilesOnly {
			what = "This writes the backup's files over this server's own. The database stays as it is."
		}
		fmt.Fprint(out, what+" Type RESTORE to go on: ")
		line, _ := bufio.NewReader(in).ReadString('\n')
		if strings.TrimSpace(line) != "RESTORE" {
			fmt.Fprintln(out, "Stopped: nothing was changed.")
			return 1
		}
	}
	n, err := rs.Restore(ctx, rep, force, func(s string) { fmt.Fprintln(out, s) })
	if err != nil {
		fmt.Fprintf(out, "Restore failed: %v\n", err)
		return 1
	}
	if rs.FilesOnly {
		fmt.Fprintf(out, "Restored %d files. Start the API.\n", n)
		return 0
	}
	fmt.Fprintf(out, "Restored the database and %d files. Start the API: it rewrites FreeSWITCH's configuration from the restored database.\n", n)
	return 0
}

func orUnknown(s string) string {
	if s == "" {
		return "an unnamed server"
	}
	return s
}

func size(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	f, i := float64(n), 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", f, units[i])
}

// restoreRequested says whether the binary was run as the restore command.
func restoreRequested() bool { return len(os.Args) > 1 && os.Args[1] == "restore" }
