package main

import (
	"fmt"

	"github.com/drumandbytes/delistd/internal/broker"
	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/history"
	"github.com/spf13/cobra"
)

func markSentCmd() *cobra.Command {
	var (
		regions    []string
		categories []string
		dryRun     bool
		stageFlag  string
	)

	cmd := &cobra.Command{
		Use:   "mark-sent [broker-id ...]",
		Short: "Record that you sent a removal request by hand",
		Long: `Record one or more brokers as having been sent a removal request that
you sent yourself (from your own mail client), so 'status', 'pipeline' and
'export' account for it. Pairs with 'delistd draft'.

Each broker gets a history row: status "sent", method "manual", dated now.
Re-running is harmless - it just adds another row (same as re-sending).
With --stage check the row records a check you sent by hand (see
'delistd draft --stage check'), so the broker shows as "Check sent".

Examples:
  delistd mark-sent spokeo beenverified
  delistd mark-sent --region eu
  delistd mark-sent --region eu,global
  delistd mark-sent --category people-search --dry-run
  delistd mark-sent --stage check experian-south-africa`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runMarkSentForStage(args, regions, categories, dryRun, stageFlag)
		},
	}

	cmd.Flags().StringSliceVar(&regions, "region", nil, "mark every broker in these regions: us, eu, global (comma-separated or repeated)")
	cmd.Flags().StringSliceVar(&categories, "category", nil, "mark every broker in these categories (comma-separated or repeated)")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "list what would be recorded without writing")
	cmd.Flags().StringVar(&stageFlag, "stage", "remove", stageFlagHelp)

	return cmd
}

// runMarkSent records removal requests; runMarkSentForStage takes the --stage value.
func runMarkSent(args, regions, categories []string, dryRun bool) error {
	return runMarkSentForStage(args, regions, categories, dryRun, "")
}

func runMarkSentForStage(args, regions, categories []string, dryRun bool, stageFlag string) error {
	stage, err := parseStage(stageFlag)
	if err != nil {
		return err
	}
	if len(args) == 0 && len(regions) == 0 && len(categories) == 0 {
		return fmt.Errorf("give one or more broker ids, or a --region / --category filter")
	}

	cfg, err := config.Load(resolveConfigPath())
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}
	activeProfile, err := resolveProfile(cfg)
	if err != nil {
		return err
	}

	brokerDB, err := broker.LoadList(brokerFile, cfg.Options.BrokerFile, cfg.Options.BrokerList)
	if err != nil {
		return fmt.Errorf("failed to load brokers: %w", err)
	}
	brokers, err := selectBrokers(brokerDB, args, regions, categories, activeProfile.Country)
	if err != nil {
		return err
	}
	if len(brokers) == 0 {
		fmt.Println("No brokers match.")
		return nil
	}

	tmpl := cfg.Options.Template
	if tmpl == "" {
		tmpl = "gdpr"
	}

	if dryRun && stage == history.StageCheck {
		fmt.Printf("🔍 Would record a check sent by hand to %d broker(s):\n", len(brokers))
		for _, b := range brokers {
			fmt.Printf("   - %s (%s)\n", b.Name, b.ID)
		}
		return nil
	}
	if dryRun {
		fmt.Printf("🔍 Would record %d broker(s) as sent manually (template %q):\n", len(brokers), tmpl)
		for _, b := range brokers {
			fmt.Printf("   - %s (%s)\n", b.Name, b.ID)
		}
		return nil
	}

	store, err := openHistoryStore(history.DBPathFor(resolveConfigPath()))
	if err != nil {
		return fmt.Errorf("failed to open history: %w", err)
	}
	defer func() { _ = store.Close() }()

	recorded := 0
	for _, b := range brokers {
		if err := store.Add(manualSentRecord(activeProfile.ID, b, requestTemplate(stage, tmpl, b), stage)); err != nil {
			return fmt.Errorf("failed to record %s: %w", b.ID, err)
		}
		recorded++
	}

	if stage == history.StageCheck {
		fmt.Println("✅ Recorded the check as sent (manually)")
	} else {
		fmt.Println("✅ Recorded as sent (manually)")
	}
	fmt.Println("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	if len(cfg.GetProfiles()) > 1 {
		fmt.Printf("   Profile: %s\n", activeProfile.ID)
	}
	fmt.Printf("   %d broker(s). See `delistd status` or `delistd export`.\n", recorded)
	return nil
}
