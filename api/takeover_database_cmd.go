package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"

	"callsign/config"
	"callsign/database"

	log "github.com/sirupsen/logrus"
)

const takeoverDatabaseUsage = `Usage: callsign-api takeover-database [--yes] [--force]

Makes the copy of the database that several servers share the main one. All
servers that have both addresses in POSTGRES_HOST go over to it by themselves.
Run it on any of them.

  --yes    don't ask first
  --force  take over even while the main one still answers; what is saved there
           in the last moments is lost
`

// databases is what the takeover does with them.
type databases interface {
	States(ctx context.Context) []database.State
	Outdated(database.State) bool
	Promote(ctx context.Context, host string) error
}

// takeoverDatabaseMain runs "callsign-api takeover-database …" and returns the
// exit code.
func takeoverDatabaseMain(cfg *config.Config, args []string, in io.Reader, out io.Writer) int {
	log.SetLevel(log.ErrorLevel)
	fs := flag.NewFlagSet("takeover-database", flag.ContinueOnError)
	fs.SetOutput(out)
	fs.Usage = func() { fmt.Fprint(out, takeoverDatabaseUsage) }
	yes := fs.Bool("yes", false, "")
	force := fs.Bool("force", false, "")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 {
		return 2
	}
	set, err := cfg.OpenDatabases()
	if err == nil && set == nil {
		err = errors.New("POSTGRES_HOST has only one address here, so there is no copy to go over to")
	}
	if err != nil {
		fmt.Fprintln(out, err)
		return 1
	}
	return takeoverDatabase(set, *yes, *force, in, out)
}

func takeoverDatabase(set databases, yes, force bool, in io.Reader, out io.Writer) int {
	ctx := context.Background()
	var copy *database.State
	for _, s := range set.States(ctx) {
		switch {
		case s.Err != nil:
			fmt.Fprintf(out, "%s: doesn't answer\n", s.Host)
		case s.Following:
			fmt.Fprintf(out, "%s: a copy, its last change made %s\n", s.Host, ago(s.Changed))
			// The one that got furthest, should there be several.
			if copy == nil || copy.Changed == nil || s.Changed != nil && s.Changed.After(*copy.Changed) {
				copy = &s
			}
		case set.Outdated(s):
			fmt.Fprintf(out, "%s: out of date, not used\n", s.Host)
		case !force:
			fmt.Fprintf(out, "%s: the main one, and it answers.\nTo change on purpose, stop it first (docker compose stop postgres, there), so nothing is lost.\nIf it can't be stopped, --force takes over anyway.\n", s.Host)
			return 1
		default:
			fmt.Fprintf(out, "%s: the main one, and it answers\n", s.Host)
		}
	}
	if copy == nil {
		fmt.Fprintln(out, "There is no copy that can take over.")
		return 1
	}
	fmt.Fprintf(out, "Anything newer that %s doesn't have is lost.\n", copy.Host)
	if !yes {
		fmt.Fprintf(out, "Type TAKEOVER to make %s the main database: ", copy.Host)
		line, _ := bufio.NewReader(in).ReadString('\n')
		if strings.TrimSpace(line) != "TAKEOVER" {
			fmt.Fprintln(out, "Stopped: nothing was changed.")
			return 1
		}
	}
	if err := set.Promote(ctx, copy.Host); err != nil {
		fmt.Fprintf(out, "%s couldn't be made the main database: %v\n", copy.Host, err)
		return 1
	}
	fmt.Fprintf(out, `%s is the main database now. The servers go over to it within some seconds.
System > Servers shows it. The old one isn't used any more: make it a copy with
  ./standby.sh allow-database, on the server with the main database now, and
  ./standby.sh join-database, on the old one's.
`, copy.Host)
	return 0
}
