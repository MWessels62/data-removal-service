package main

import (
	"bufio"
	"context"
	"fmt"
	"github.com/drumandbytes/delistd/internal/country"
	"os"
	"strings"
	"time"

	"github.com/drumandbytes/delistd/internal/broker"
	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/email"
	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/template"
	"github.com/spf13/cobra"
)

var (
	dryRun           bool
	ignoreDailyLimit bool
	resend           bool
	manualSend       bool
	listFlag         string
	brokerIDs        []string
	regions          []string
	categories       []string
	excludedIDs      []string
	statusFilter     string
	sendStage        string
)

func sendCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "send",
		Short: "Send removal requests to data brokers",
		Long: `Send data removal requests to all configured data brokers.

To avoid tripping your email provider's daily sending limit (or looking like
bulk spam to it), each run only sends up to options.daily_send_limit emails
(default 450) and skips brokers it already emailed successfully in the last
25 days. Run it again - the same day or tomorrow - to keep working through
a large broker list; already-sent brokers are automatically skipped, so it's
safe to just re-run 'delistd send' until it reports nothing left to do.

With --stage check it sends the check instead: a letter that only asks whether
the broker holds anything about you, with your name and email and nothing else
(POPIA for South African brokers, GDPR for EU brokers, no law named for the
rest). With no --broker, --region or --category it goes to the brokers scoped
to your profile's country. A check is sent once; --resend sends another.

With options.flow: check_first, removal requests only go to brokers you name
with --broker, so a scheduled run never sends them on its own.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runSend()
		},
		Args: cobra.NoArgs,
	}

	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "Preview emails without sending")
	cmd.Flags().BoolVar(&ignoreDailyLimit, "ignore-daily-limit", false, "Send to all matching brokers in one run, ignoring the daily cap (only if your provider can handle the volume)")
	cmd.Flags().BoolVar(&resend, "resend", false, "Also re-send to brokers already emailed within the last 25 days")
	cmd.Flags().BoolVar(&manualSend, "manual", false, "Don't send: show each email and let you mark it sent after you send it by hand (implied by options.send_mode: manual)")
	cmd.Flags().StringVar(&listFlag, "list", "", "Which broker list to use: full (default) or verified (smaller, registry-sourced). Overrides options.broker_list")
	cmd.Flags().StringSliceVar(&brokerIDs, "broker", nil, "Only send to these broker IDs (comma-separated or repeated)")
	cmd.Flags().StringSliceVar(&regions, "region", nil, "Only send to these regions: us, eu, global (comma-separated or repeated)")
	cmd.Flags().StringSliceVar(&categories, "category", nil, "Only send to these categories (comma-separated or repeated)")
	cmd.Flags().StringSliceVar(&excludedIDs, "exclude", nil, "Skip these broker IDs for this run (comma-separated or repeated)")
	cmd.Flags().StringVar(&statusFilter, "status", "eligible", "History filter: eligible, never, failed, or all")
	cmd.Flags().StringVar(&sendStage, "stage", "remove", stageFlagHelp)

	return cmd
}

func filterBrokersByStatus(brokers []broker.Broker, statuses map[string]history.BrokerStatus, statusFilter string, now time.Time) []broker.Broker {
	filtered := brokers[:0:0]
	for _, b := range brokers {
		status, exists := statuses[b.ID]
		include := false
		switch statusFilter {
		case "all":
			include = true
		case "never":
			include = !exists
		case "failed":
			include = exists && status.Status == history.StatusFailed
		case "eligible":
			include = !exists || status.Status != history.StatusSent || now.Sub(status.LastSent) >= history.ResendCooldown
		}
		if include {
			filtered = append(filtered, b)
		}
	}
	return filtered
}

func countWithEmail(brokers []broker.Broker) int {
	n := 0
	for _, b := range brokers {
		if strings.TrimSpace(b.Email) != "" {
			n++
		}
	}
	return n
}

// capSends keeps brokers up to the n-th one with an email. Email-less ones
// never get a history row and sort first every run; they mustn't eat budget.
func capSends(brokers []broker.Broker, n int) []broker.Broker {
	for i, b := range brokers {
		if strings.TrimSpace(b.Email) == "" {
			continue
		}
		if n == 0 {
			return brokers[:i]
		}
		n--
	}
	return brokers
}

func runSend() error {
	cfg, err := config.Load(resolveConfigPath())
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	manualMode := manualSend || cfg.IsManualSend()

	if err := cfg.Validate(); err != nil && !manualMode {
		return fmt.Errorf("invalid config: %w", err)
	}

	activeProfile, err := resolveProfile(cfg)
	if err != nil {
		return err
	}
	stage, err := parseStage(sendStage)
	if err != nil {
		return err
	}

	// Override dry-run from command line
	if dryRun {
		cfg.Options.DryRun = true
	}

	if listFlag != "" {
		cfg.Options.BrokerList = listFlag
	}
	if cfg.Options.BrokerList != "" && !strings.EqualFold(cfg.Options.BrokerList, "full") && !strings.EqualFold(cfg.Options.BrokerList, "verified") {
		return fmt.Errorf("invalid broker list %q: must be full or verified", cfg.Options.BrokerList)
	}
	brokerDB, err := broker.LoadList(brokerFile, cfg.Options.BrokerFile, cfg.Options.BrokerList)
	if err != nil {
		return fmt.Errorf("failed to load brokers: %w", err)
	}
	if unknown := brokerDB.UnknownIDs(brokerIDs); len(unknown) > 0 {
		return fmt.Errorf("unknown broker ID(s): %s", strings.Join(unknown, ", "))
	}

	selectedRegions := cfg.Options.Regions
	if len(regions) > 0 {
		selectedRegions = regions
	}
	excluded := append(append([]string{}, cfg.Options.ExcludedBrokers...), excludedIDs...)
	brokers := brokerDB.Select(brokerIDs, selectedRegions, categories, excluded, cfg.Options.ExcludedCategories)
	if stage == history.StageCheck && len(brokerIDs) == 0 && len(regions) == 0 && len(categories) == 0 {
		// A check with nothing named goes to the brokers scoped to the
		// profile's country, not to the whole list.
		brokers = checkScoped(brokers, activeProfile.Country)
		if activeProfile.Country == "" {
			fmt.Println("🔎 Your profile has no country, so no broker is scoped to it. Name brokers with --broker, or use --region / --category.")
		} else {
			fmt.Printf("🔎 Checking the %d broker(s) scoped to %s. Name others with --broker, or widen with --region / --category.\n", len(brokers), country.Display(activeProfile.Country))
		}
	} else if inScope := broker.ForCountry(brokers, activeProfile.Country); len(brokerIDs) == 0 && len(inScope) < len(brokers) {
		// Naming brokers with --broker is a deliberate choice (e.g. a past
		// address in their country), so only the default selection is scoped.
		fmt.Printf("Skipping %d broker(s) that only handle other countries than %q.\n", len(brokers)-len(inScope), country.Display(activeProfile.Country))
		brokers = inScope
	}
	if stage == history.StageCheck {
		// A check is a letter: a broker with only a web form can't get one,
		// and listing it on every run would hide that the rest are done.
		withEmail := brokers[:0:0]
		for _, b := range brokers {
			if strings.TrimSpace(b.Email) != "" {
				withEmail = append(withEmail, b)
			}
		}
		if n := len(brokers) - len(withEmail); n > 0 {
			fmt.Printf("Skipping %d broker(s) with no email address: a check is a letter, so use their web form.\n", n)
		}
		brokers = withEmail
	}
	if len(brokers) == 0 {
		fmt.Println("No brokers to process.")
		return nil
	}

	// Initialize history store early - needed for both the resend-cooldown
	// skip and the daily send cap below.
	store, err := openHistoryStore(history.DBPathFor(resolveConfigPath()))
	if err != nil {
		return fmt.Errorf("failed to initialize history: %w", err)
	}
	defer func() { _ = store.Close() }()

	// Under the check-first flow a removal request needs a decision: the
	// broker named with --broker. Nothing else, a scheduled run included,
	// sends one.
	// options.unverifiable_brokers lets the brokers no check covers get a
	// removal request anyway (minimal: name and email only).
	minimalLetters := false
	if stage == history.StageRemove && cfg.Options.CheckFirst() && len(brokerIDs) == 0 {
		ready, err := store.ReadyForRemoval(activeProfile.ID)
		if err != nil {
			return fmt.Errorf("failed to read the pipeline: %w", err)
		}
		checkFirstHold(ready)
		mode := cfg.Options.Unverifiable()
		if mode == config.UnverifiableHold {
			return nil
		}
		checked, err := store.GetBrokerStatusesForStage(activeProfile.ID, history.StageCheck)
		if err != nil {
			return fmt.Errorf("failed to read check history: %w", err)
		}
		brokers = unverifiable(brokers, activeProfile.Country, checked)
		minimalLetters = mode == config.UnverifiableMinimal
		fmt.Println()
		if minimalLetters {
			fmt.Printf("✉️  options.unverifiable_brokers is minimal: %d broker(s) no check covers get a removal request with your name and email only.\n", len(brokers))
		} else {
			fmt.Printf("✉️  options.unverifiable_brokers is full: %d broker(s) no check covers get the full removal letter.\n", len(brokers))
		}
	}

	statusFilter = strings.ToLower(strings.TrimSpace(statusFilter))
	if statusFilter == "" {
		statusFilter = "eligible"
	}
	if statusFilter != "eligible" && statusFilter != "never" && statusFilter != "failed" && statusFilter != "all" {
		return fmt.Errorf("invalid status %q: must be eligible, never, failed, or all", statusFilter)
	}
	if resend {
		statusFilter = "all"
	}
	// Each step has its own history: a check doesn't start the removal
	// cooldown, and a removal request doesn't count as a check.
	statuses, err := store.GetBrokerStatusesForStage(activeProfile.ID, stage)
	if err != nil {
		return fmt.Errorf("failed to check send history: %w", err)
	}
	var due map[string]history.Due
	if stage == history.StageCheck {
		dueList, err := store.DueChecks(activeProfile.ID, dueSettings(cfg), time.Now())
		if err != nil {
			return fmt.Errorf("failed to read due checks: %w", err)
		}
		due = history.DueByBroker(dueList)
		brokers = filterChecksByStatus(brokers, statuses, statusFilter, due)
		reminders, rechecks := 0, 0
		for _, b := range brokers {
			switch due[b.ID].Kind {
			case history.DueReminder:
				reminders++
			case history.DueRecheck:
				rechecks++
			}
		}
		if reminders+rechecks > 0 {
			fmt.Printf("⏰ Includes %d reminder(s) for unanswered checks and %d re-check(s).\n", reminders, rechecks)
		}
	} else {
		brokers = filterBrokersByStatus(brokers, statuses, statusFilter, time.Now())
	}
	history.SortBySendPriority(brokers, func(b broker.Broker) time.Time { return statuses[b.ID].LastSent })

	if len(brokers) == 0 {
		if stage == history.StageCheck && statusFilter == "eligible" {
			fmt.Println("Nothing to send - every selected broker has been sent a check, and none is due a reminder or a re-check. Use --resend to send another.")
			return nil
		}
		fmt.Printf("Nothing to send - no brokers match status %q.\n", statusFilter)
		return nil
	}

	// Manual mode: never touch SMTP. Walk the list, show each email, and
	// record the ones the user confirms they've sent by hand.
	optsFor := func(b broker.Broker) email.RequestOptions {
		var o email.RequestOptions
		if d := due[b.ID]; stage == history.StageCheck && d.Kind == history.DueReminder {
			o.ReminderOf = d.Since
		}
		if stage == history.StageCheck {
			o.ReplyTo = cfg.Options.CheckReplyTo(activeProfile.Email, b.ID)
		}
		o.Minimal = stage == history.StageRemove && minimalLetters
		return o
	}

	if manualMode && !cfg.Options.DryRun {
		return runSendManual(cfg, activeProfile, brokers, store, stage, optsFor)
	}

	// Enforce the rolling daily send cap so a large broker list can't blow
	// past the provider's per-day sending limit or read as bulk-spam
	// behavior. Skipped entirely for --dry-run and --ignore-daily-limit.
	if !cfg.Options.DryRun && !ignoreDailyLimit {
		sentLast24h, err := store.CountSentSince(activeProfile.ID, time.Now().Add(-24*time.Hour))
		if err != nil {
			return fmt.Errorf("failed to check daily send count: %w", err)
		}
		budget := cfg.Options.DailySendLimit - sentLast24h
		if budget <= 0 {
			fmt.Printf("📅 Daily send limit reached (%d/%d sent in the last 24h). Run again later, or use --ignore-daily-limit to override.\n",
				sentLast24h, cfg.Options.DailySendLimit)
			return nil
		}
		if sendable := countWithEmail(brokers); budget < sendable {
			fmt.Printf("📅 Daily send limit: sending %d of %d remaining brokers (%d already sent in the last 24h, cap is %d). Re-run later or tomorrow for the rest.\n",
				budget, sendable, sentLast24h, cfg.Options.DailySendLimit)
			brokers = capSends(brokers, budget)
		}
	}

	tmplEngine, err := template.NewEngine()
	if err != nil {
		return fmt.Errorf("failed to initialize templates: %w", err)
	}
	if err := tmplEngine.UseConfig(cfg); err != nil {
		return fmt.Errorf("custom template: %w", err)
	}

	// Resolve the SMTP account to send from: activeProfile's own mail.email
	// override if it has one, otherwise the shared top-level email: block.
	emailCfg := cfg.EmailForProfile(activeProfile)

	// Initialize email sender (unless dry-run)
	var sender *email.SMTPSender
	if !cfg.Options.DryRun {
		sender = email.NewSMTPSender(emailCfg.SMTP, emailCfg.From)
	}

	if cfg.Options.DryRun {
		fmt.Println("🔍 DRY RUN MODE - No emails will be sent")
		fmt.Println()
	}

	if len(cfg.GetProfiles()) > 1 {
		fmt.Printf("👤 Profile: %s (%s)\n", activeProfile.ID, activeProfile.FullName())
	}
	if stage == history.StageCheck {
		fmt.Printf("📤 Sending checks to %d brokers (name and email only)...\n", len(brokers))
	} else {
		fmt.Printf("📤 Processing %d brokers...\n", len(brokers))
	}
	fmt.Println()

	successCount := 0
	failCount := 0
	authFails := 0

	for i, b := range brokers {
		fmt.Printf("[%d/%d] %s (%s)\n", i+1, len(brokers), b.Name, b.Email)

		// Brokers with no email on file (confirmed defunct, or "use the web
		// form instead" cases documented in their notes) have nothing to
		// send to - skip rather than let the SMTP layer choke on an empty
		// recipient and burn a daily-cap slot on a guaranteed failure.
		if strings.TrimSpace(b.Email) == "" {
			if b.OptOutURL != "" {
				fmt.Printf("  ⏭️  No email on file - use the opt-out form instead: %s\n", b.OptOutURL)
			} else {
				fmt.Printf("  ⏭️  No email on file - see notes in brokers.yaml\n")
			}
			continue
		}

		if cfg.Options.DryRun {
			emailMsg, err := renderRequestWith(tmplEngine, stage, cfg.Options.Template, activeProfile.Profile, b, optsFor(b))
			if err != nil {
				fmt.Printf("  ❌ Failed to render template: %v\n", err)
				failCount++
				continue
			}
			fmt.Printf("  📧 Would send: %s\n", emailMsg.Subject)
			fmt.Printf("  📍 To: %s\n", b.Email)
			successCount++
			continue
		}

		record, err := email.SendRequestWith(context.Background(), sender, tmplEngine, stage, requestTemplate(stage, cfg.Options.Template, b), activeProfile, emailCfg.From, b, optsFor(b))
		if err != nil {
			fmt.Printf("  ❌ %v\n", err)
			failCount++
			continue
		}
		if record.Status == history.StatusSent {
			fmt.Printf("  ✅ Sent successfully\n")
			successCount++
			authFails = 0
		} else {
			fmt.Printf("  ❌ Failed: %s\n", record.Error)
			failCount++
			if strings.Contains(strings.ToLower(record.Error), "auth") {
				authFails++
			}
		}
		if err := store.Add(record); err != nil {
			fmt.Printf("  ⚠️  Failed to record history: %v\n", err)
		}

		// Same cutoff as the web job sender: a bad password or a provider
		// block would otherwise mark every due broker failed, and failed
		// brokers are retried on every run.
		if authFails >= 3 {
			return fmt.Errorf("stopped after %d consecutive authentication failures (%d sent, %d failed) - check your email settings", authFails, successCount, failCount)
		}

		if i < len(brokers)-1 {
			time.Sleep(time.Duration(cfg.Options.RateLimitMs) * time.Millisecond)
		}
	}

	fmt.Println()
	fmt.Println("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	switch {
	case cfg.Options.DryRun && stage == history.StageCheck:
		fmt.Printf("📊 Dry run complete: %d brokers would receive a check\n", successCount)
	case cfg.Options.DryRun:
		fmt.Printf("📊 Dry run complete: %d brokers would receive emails\n", successCount)
	case stage == history.StageCheck:
		fmt.Printf("📊 Complete: %d checks sent, %d failed. They show as \"Check sent\" in the Pipeline.\n", successCount, failCount)
	default:
		fmt.Printf("📊 Complete: %d sent, %d failed\n", successCount, failCount)
	}

	return nil
}

// runSendManual walks the broker list, prints each rendered email, and records
// the ones the user says they've sent. No SMTP. In the check step it prints
// the check letter and records the row as a check.
func runSendManual(cfg *config.Config, activeProfile config.NamedProfile, brokers []broker.Broker, store *history.Store, stage history.Stage, optsFor func(broker.Broker) email.RequestOptions) error {
	tmplEngine, err := template.NewEngine()
	if err != nil {
		return fmt.Errorf("failed to initialize templates: %w", err)
	}
	if err := tmplEngine.UseConfig(cfg); err != nil {
		return fmt.Errorf("custom template: %w", err)
	}
	tmplName := cfg.Options.Template
	if tmplName == "" {
		tmplName = "gdpr"
	}
	from := cfg.EmailForProfile(activeProfile).From
	if from == "" {
		from = activeProfile.Email
	}

	reader := bufio.NewReader(os.Stdin)
	fmt.Println("✋ Manual mode - Delistd will not send anything.")
	fmt.Println("   For each broker: copy the email into your mail client, send it, then answer.")
	fmt.Printf("   %d broker(s) to review.\n\n", len(brokers))

	recorded, skipped := 0, 0
	for i, b := range brokers {
		fmt.Println("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
		fmt.Printf("[%d/%d] %s (%s)\n\n", i+1, len(brokers), b.Name, b.ID)

		if strings.TrimSpace(b.Email) == "" {
			if stage == history.StageCheck {
				// A check is a letter; a broker with only a web form can't get one.
				fmt.Print("No email on file - a check needs an email address. Skipped.\n\n")
				skipped++
				continue
			}
			if b.OptOutURL != "" {
				fmt.Printf("No email on file - use the opt-out form instead:\n  %s\n\n", b.OptOutURL)
			} else {
				fmt.Print("No email on file and no opt-out URL - see notes in brokers.yaml.\n\n")
			}
			ans := strings.ToLower(prompt(reader, "Mark handled? [y]es / [n]ext / [q]uit: "))
			switch {
			case strings.HasPrefix(ans, "q"):
				return finishManual(recorded, skipped)
			case strings.HasPrefix(ans, "y"):
				if err := store.Add(manualSentRecord(activeProfile.ID, b, tmplName, stage)); err != nil {
					return fmt.Errorf("failed to record %s: %w", b.ID, err)
				}
				recorded++
			default:
				skipped++
			}
			continue
		}

		opts := optsFor(b)
		email, err := renderRequestWith(tmplEngine, stage, tmplName, activeProfile.Profile, b, opts)
		if err != nil {
			fmt.Printf("  ❌ Failed to render: %v\n", err)
			skipped++
			continue
		}
		if email.ReplyTo != "" {
			fmt.Printf("From: %s\nTo: %s\nReply-To: %s\nSubject: %s\n\n%s\n", from, b.Email, email.ReplyTo, email.Subject, email.Body)
		} else {
			fmt.Printf("From: %s\nTo: %s\nSubject: %s\n\n%s\n", from, b.Email, email.Subject, email.Body)
		}

		ans := strings.ToLower(prompt(reader, "Sent it? [s]ent / [n]ext / [q]uit: "))
		switch {
		case strings.HasPrefix(ans, "q"):
			return finishManual(recorded, skipped)
		case strings.HasPrefix(ans, "s"):
			rec := manualSentRecord(activeProfile.ID, b, requestTemplate(stage, tmplName, b), stage)
			rec.MinimalProfile = opts.Minimal
			if err := store.Add(rec); err != nil {
				return fmt.Errorf("failed to record %s: %w", b.ID, err)
			}
			recorded++
		default:
			skipped++
		}
	}
	return finishManual(recorded, skipped)
}

func finishManual(recorded, skipped int) error {
	fmt.Println("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	fmt.Printf("📊 Recorded %d as sent, %d left for later.\n", recorded, skipped)
	return nil
}
