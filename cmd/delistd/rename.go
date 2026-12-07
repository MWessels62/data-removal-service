package main

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/drumandbytes/delistd/internal/schedule"
)

// quietCommand is a command that shouldn't print notices or touch the
// schedule: the web UI shows its own, and the rest never need either.
func quietCommand(cmd *cobra.Command) bool {
	switch cmd.Name() {
	case "serve", "init", "help", "completion", "version", "validate-brokers", "list-brokers", "mcp":
		return true
	}
	return false
}

// migrateSchedule points an OS schedule installed before the rename at delistd
// instead of the deprecated `eraser` alias (see schedule.Migrate). It runs on
// every command, including the scheduled run itself, and is a no-op unless there
// is something to change; it only speaks when it changes the schedule or when
// that fails.
func migrateSchedule(cmd *cobra.Command) {
	if quietCommand(cmd) {
		return
	}
	if err := schedule.Migrate(os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "warning: could not move your OS schedule to delistd:", err, "- re-run `delistd schedule install` to fix it")
	}
}
