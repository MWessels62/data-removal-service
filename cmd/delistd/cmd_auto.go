package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/drumandbytes/delistd/internal/broker"
	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/schedule"
	"github.com/drumandbytes/delistd/internal/template"
	"github.com/drumandbytes/delistd/internal/web"
	"github.com/spf13/cobra"
)

// autoInboxDays covers the gap between runs with room to spare; replies
// already stored are skipped by AddBrokerResponse's dedup.
const autoInboxDays = 7

// maxAutoLog is when auto.log (launchd's stdout/stderr file) gets rotated
// to auto.log.1 at the start of a run.
const maxAutoLog = 5 << 20

func autoCmd() *cobra.Command {
	var once bool
	var every time.Duration

	cmd := &cobra.Command{
		Use:   "auto",
		Short: "Send due removal requests and check the inbox, once or on a loop",
		Long: `Run one unattended cycle for every profile: send to brokers that are due
(resend cooldown and daily_send_limit apply, as with 'delistd send'), then
scan each configured inbox for replies.

With options.flow: check_first a cycle follows the check step instead:
  1. checks that are due ('delistd send --stage check'): a first check to
     brokers scoped to your country, one reminder for a check unanswered
     past check_silence_days, and re-checks after options.recheck_days;
  2. removal requests only as options.unverifiable_brokers allows (hold, the
     default, sends none);
  3. removal requests to brokers that are Ready for removal only with
     options.auto_advance: true. Otherwise they wait for 'delistd advance'.

'delistd schedule install' has the OS run 'delistd auto --once' every 6 hours.
Where that isn't available (Windows, containers) or wanted, run 'delistd auto'
in the foreground and it loops every --every until stopped.

Only one cycle runs at a time across all modes; a run that finds another in
progress exits quietly.`,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			if once {
				mode := "once"
				if schedule.UnderOSJob() {
					mode = "os"
				} else if config.Getenv("DELISTD_AUTO_MODE") == "serve" {
					mode = "serve" // started by the web UI's scheduler
				}
				return runAutoCycle(mode)
			}
			return runAutoLoop(every)
		},
	}

	cmd.Flags().BoolVar(&once, "once", false, "Run one cycle and exit")
	cmd.Flags().DurationVar(&every, "every", schedule.Interval, "Time between cycles in loop mode (minimum 1h)")

	return cmd
}

func runAutoLoop(every time.Duration) error {
	if every < time.Hour {
		return fmt.Errorf("--every must be at least 1h, got %s", every)
	}
	if schedule.Installed() {
		return fmt.Errorf("the OS scheduler already runs these cycles ('delistd schedule status'); run 'delistd schedule remove' first to loop here instead")
	}
	// Ask for the passphrase (if one is set) once, up front, so the loop never stalls on it later.
	if cfg, err := config.Load(resolveConfigPath()); err == nil {
		if err := cfg.Unlock(); err != nil {
			return err
		}
	}

	for {
		if err := runAutoCycle("loop"); err != nil {
			// Keep looping: the next cycle may well succeed (flaky IMAP,
			// provider rate limit), and the error is in the state file.
			fmt.Fprintf(os.Stderr, "cycle failed: %v\n", err)
		}
		fmt.Printf("Next cycle at %s\n", time.Now().Add(every).Format("2006-01-02 15:04"))

		if waitForNextCycle(every) {
			return nil
		}
	}
}

// waitForNextCycle reports whether to stop. Signals are caught only here:
// mid-cycle Ctrl+C just kills the process, which is safe (history is per
// broker, the OS drops the lock). A var so tests can end the loop.
var waitForNextCycle = func(every time.Duration) (stop bool) {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	select {
	case <-ctx.Done():
		return true
	case <-time.After(every):
		return false
	}
}

func runAutoCycle(mode string) error {
	cfgPath := resolveConfigPath()
	dir := filepath.Dir(cfgPath)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return fmt.Errorf("failed to create %s: %w", dir, err)
	}

	release, ok, err := schedule.TryLock(dir)
	if err != nil {
		return err
	}
	if !ok {
		fmt.Println("Another Delistd cycle is already running - skipping this one.")
		return nil
	}
	defer release()

	rotateLog(filepath.Join(dir, "auto.log"))

	start := time.Now()
	fmt.Printf("━━ Delistd cycle %s ━━\n", start.Format("2006-01-02 15:04:05"))
	cycleErr := autoCycle(cfgPath, start)

	state := schedule.State{LastRun: start, Mode: mode, Sent: sentSince(cfgPath, start)}
	if cycleErr != nil {
		state.Error = cycleErr.Error()
	}
	if err := schedule.SaveState(dir, state); err != nil {
		fmt.Fprintf(os.Stderr, "⚠️  %v\n", err)
	}
	return cycleErr
}

func autoCycle(cfgPath string, start time.Time) error {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	// Encrypted profiles remembered in the login keyring take part in this
	// cycle; their keys are dropped again when it ends.
	defer config.LockAllProfiles()
	for _, id := range cfg.LockedProfileIDs() {
		ok, err := cfg.UnlockFromKeyring(id)
		switch {
		case err != nil:
			fmt.Fprintf(os.Stderr, "⚠️  %v\n", err)
		case ok:
			fmt.Printf("🔓 Opened encrypted profile %q from your login keyring for this run.\n", id)
		}
	}

	var errs []error
	if cfg.IsManualSend() {
		fmt.Println("⏭️  send_mode is manual - skipping sends (they need you to send each email by hand).")
	} else {
		// runSend reads the --profile global; point it at each profile in
		// turn and put it back afterwards.
		saved, savedStage := profileFlag, sendStage
		for _, p := range cfg.GetProfiles() {
			profileFlag = p.ID
			if cfg.Options.CheckFirst() {
				errs = append(errs, autoCheckFirst(cfg, p.ID)...)
				continue
			}
			if err := runSend(); err != nil {
				errs = append(errs, fmt.Errorf("send (%s): %w", p.ID, err))
			}
		}
		profileFlag, sendStage = saved, savedStage
		for _, id := range cfg.LockedProfileIDs() {
			fmt.Printf("🔒 Skipping profile %q: it's encrypted, and a scheduled run can't ask for its passphrase.\n", id)
		}
	}

	if len(cfg.ConfiguredInboxes()) > 0 {
		if err := runMonitor(autoInboxDays, false); err != nil {
			errs = append(errs, fmt.Errorf("inbox: %w", err))
		}
	}
	if cfg.Options.WeeklySummary {
		errs = append(errs, sendWeeklySummaries(cfgPath, start)...)
	}
	if err := weeklyBackup(cfg, cfgPath, start); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// autoCheckFirst is one profile's sends under flow: check_first: due checks,
// then removal requests as unverifiable_brokers allows, then the Ready for
// removal brokers only with auto_advance. profileFlag is already set.
func autoCheckFirst(cfg *config.Config, profileID string) []error {
	var errs []error
	fmt.Println("── Step 1 · Check")
	sendStage = "check"
	if err := runSend(); err != nil {
		errs = append(errs, fmt.Errorf("check (%s): %w", profileID, err))
	}
	fmt.Println("── Step 2 · Removal")
	sendStage = "remove"
	if err := runSend(); err != nil {
		errs = append(errs, fmt.Errorf("send (%s): %w", profileID, err))
	}
	if !cfg.Options.AutoAdvance {
		return errs
	}
	store, err := openHistoryStore(history.DBPathFor(resolveConfigPath()))
	if err != nil {
		return append(errs, fmt.Errorf("advance (%s): %w", profileID, err))
	}
	ready, err := store.ReadyForRemoval(profileID)
	_ = store.Close()
	if err != nil {
		return append(errs, fmt.Errorf("advance (%s): %w", profileID, err))
	}
	if len(ready) == 0 {
		return errs
	}
	ids := make([]string, 0, len(ready))
	for _, r := range ready {
		ids = append(ids, r.BrokerID)
	}
	fmt.Printf("── options.auto_advance is on: sending removal requests to %d broker(s) that are Ready for removal\n", len(ids))
	if err := advanceSend(ids, false); err != nil {
		errs = append(errs, fmt.Errorf("advance (%s): %w", profileID, err))
	}
	return errs
}

// sentSince counts sends across all profiles since start, for the state file.
func sentSince(cfgPath string, start time.Time) int {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return 0
	}
	store, err := openHistoryStore(history.DBPathFor(cfgPath))
	if err != nil {
		return 0
	}
	defer func() { _ = store.Close() }()
	total := 0
	for _, p := range cfg.GetProfiles() {
		if n, err := store.CountSentSince(p.ID, start); err == nil {
			total += n
		}
	}
	return total
}

// rotateLog moves an oversized auto.log aside. launchd reopens the file for
// every run, so the next run writes a fresh one.
func rotateLog(path string) {
	if fi, err := os.Stat(path); err == nil && fi.Size() > maxAutoLog {
		_ = os.Rename(path, path+".1")
	}
}

// sendWeeklySummaries emails each profile whose weekly summary is due (see
// options.weekly_summary) what is waiting on it, after the cycle's sends and
// inbox scan so the numbers are current.
func sendWeeklySummaries(cfgPath string, now time.Time) []error {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return []error{fmt.Errorf("weekly summary: %w", err)}
	}
	if err := cfg.Unlock(); err != nil {
		return []error{fmt.Errorf("weekly summary: %w", err)}
	}
	dir := filepath.Dir(cfgPath)
	var due []config.NamedProfile
	for _, p := range cfg.GetProfiles() {
		if web.SummaryDue(dir, p.ID, now) {
			due = append(due, p)
		}
	}
	if len(due) == 0 {
		return nil
	}
	brokerDB, err := broker.LoadList(brokerFile, cfg.Options.BrokerFile, cfg.Options.BrokerList)
	if err != nil {
		return []error{fmt.Errorf("weekly summary: %w", err)}
	}
	store, err := openHistoryStore(history.DBPathFor(cfgPath))
	if err != nil {
		return []error{fmt.Errorf("weekly summary: %w", err)}
	}
	defer func() { _ = store.Close() }()
	eng, err := template.NewEngine()
	if err != nil {
		return []error{fmt.Errorf("weekly summary: %w", err)}
	}
	srv, err := web.NewServer(0, cfg, cfgPath, brokerDB, store, eng)
	if err != nil {
		return []error{fmt.Errorf("weekly summary: %w", err)}
	}
	var errs []error
	for _, p := range due {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		err := srv.SendSummary(ctx, p, now)
		cancel()
		if err != nil {
			errs = append(errs, fmt.Errorf("weekly summary (%s): %w", p.ID, err))
			continue
		}
		if err := web.MarkSummarySent(dir, p.ID, now); err != nil {
			errs = append(errs, err)
		}
		fmt.Printf("📬 Sent profile %q its weekly summary, to its own address.\n", p.ID)
	}
	return errs
}
