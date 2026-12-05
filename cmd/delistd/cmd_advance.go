package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/drumandbytes/delistd/internal/broker"
	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/history"
	"github.com/spf13/cobra"
)

func advanceCmd() *cobra.Command {
	var (
		yes  bool
		dry  bool
		only []string
	)
	cmd := &cobra.Command{
		Use:   "advance",
		Short: "Send removal requests to the brokers whose check says they hold data",
		Long: `Move brokers from Step 1 (the check) to Step 2 (removal): list the brokers
that are Ready for removal, say which details the full removal letter gives
them beyond the check, and send a removal request to each one you approve.

It asks about each broker in turn; --yes approves them all. This is the
decision that options.flow: check_first waits for, so it is also how the
removal requests go out under that flow.

Examples:
  delistd advance                  # review and approve one by one
  delistd advance --dry-run        # show what would go out
  delistd advance --yes --broker experian-south-africa`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runAdvance(yes, dry, only)
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "approve every broker that is Ready for removal without asking")
	cmd.Flags().BoolVar(&dry, "dry-run", false, "show what would be sent, without sending")
	cmd.Flags().StringSliceVar(&only, "broker", nil, "only these Ready-for-removal brokers (comma-separated or repeated)")
	return cmd
}

func runAdvance(yes, dry bool, only []string) error {
	cfg, err := config.Load(resolveConfigPath())
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}
	activeProfile, err := resolveProfile(cfg)
	if err != nil {
		return err
	}
	store, err := openHistoryStore(history.DBPathFor(resolveConfigPath()))
	if err != nil {
		return fmt.Errorf("failed to open history: %w", err)
	}
	ready, err := store.ReadyForRemoval(activeProfile.ID)
	_ = store.Close()
	if err != nil {
		return fmt.Errorf("failed to read the pipeline: %w", err)
	}
	if len(only) > 0 {
		want := broker.Set(only)
		kept := ready[:0:0]
		for _, r := range ready {
			if want[strings.ToLower(r.BrokerID)] {
				kept = append(kept, r)
			}
		}
		if len(kept) < len(want) {
			return fmt.Errorf("only brokers that are Ready for removal can be advanced; check `delistd pipeline`")
		}
		ready = kept
	}
	if len(ready) == 0 {
		fmt.Println("No broker is Ready for removal. A broker gets there when its reply to a check says it holds data about you.")
		return nil
	}

	fmt.Printf("📬 %d broker(s) say they hold data about you.\n", len(ready))
	if extra := activeProfile.ExtraDisclosed(); len(extra) > 0 {
		fmt.Printf("   A removal request is the full letter: besides your name and email it gives them %s.\n", strings.Join(extra, ", "))
	} else {
		fmt.Println("   A removal request is the full letter. Your profile has nothing beyond your name and email, so it gives them nothing new.")
	}
	fmt.Println()

	var approved []string
	reader := bufio.NewReader(os.Stdin)
	for i, r := range ready {
		to := r.Email
		if to == "" {
			to = "no email on file: it will be skipped, use its web form and `delistd mark-sent " + r.BrokerID + "`"
		}
		fmt.Printf("[%d/%d] %s (%s) → %s\n", i+1, len(ready), r.BrokerName, r.BrokerID, to)
		if yes || dry {
			approved = append(approved, r.BrokerID)
			continue
		}
		ans := strings.ToLower(prompt(reader, "   Send its removal request? [s]end / [n]ext / [q]uit: "))
		switch {
		case strings.HasPrefix(ans, "q"):
			return advanceSend(approved, dry)
		case strings.HasPrefix(ans, "s"), strings.HasPrefix(ans, "y"):
			approved = append(approved, r.BrokerID)
		}
	}
	fmt.Println()
	return advanceSend(approved, dry)
}

// advanceSend sends the approved removal requests through `send`, so they
// get its limits, rate limit, manual mode and history exactly as usual.
func advanceSend(ids []string, dry bool) error {
	if len(ids) == 0 {
		fmt.Println("Nothing approved; nothing sent.")
		return nil
	}
	saved := struct {
		dry, resend, ignore, manual bool
		list, status, stage         string
		ids, regions, cats, excl    []string
	}{dryRun, resend, ignoreDailyLimit, manualSend, listFlag, statusFilter, sendStage, brokerIDs, regions, categories, excludedIDs}
	defer func() {
		dryRun, resend, ignoreDailyLimit, manualSend = saved.dry, saved.resend, saved.ignore, saved.manual
		listFlag, statusFilter, sendStage = saved.list, saved.status, saved.stage
		brokerIDs, regions, categories, excludedIDs = saved.ids, saved.regions, saved.cats, saved.excl
	}()
	// Naming the brokers is the approval; "all" because the decision overrides
	// the cooldown (a broker that is Ready has had no removal request since its check).
	dryRun, resend, ignoreDailyLimit, manualSend = dry, false, false, false
	listFlag, statusFilter, sendStage = "", "all", "remove"
	brokerIDs, regions, categories, excludedIDs = ids, nil, nil, nil
	return runSend()
}
