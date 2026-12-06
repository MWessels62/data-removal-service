package main

import (
	"fmt"
	"os"
	"time"

	"github.com/drumandbytes/delistd/internal/broker"
	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/evidence"
	"github.com/drumandbytes/delistd/internal/history"
	emailtmpl "github.com/drumandbytes/delistd/internal/template"
	"github.com/spf13/cobra"
)

func complaintCmd() *cobra.Command {
	var output string
	cmd := &cobra.Command{
		Use:   "complaint [broker-id]",
		Short: "Prepare a complaint about a broker that let its reply deadline pass",
		Long: `With no broker, lists the brokers whose reply deadline has passed without
a substantive answer. With one, writes a printable complaint pack for it:
the complaint form's details filled in from your profile (add your identity
number yourself), a factual draft of the reasons, and your letters and
their replies as evidence. For South Africa it follows the Information
Regulator's Form 5 and points to its eService Portal.

Nothing is sent: you submit the complaint yourself. Not legal advice.

Examples:
  delistd complaint
  delistd complaint experian-south-africa -o complaint.html`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := ""
			if len(args) == 1 {
				id = args[0]
			}
			return runComplaint(id, output)
		},
	}
	cmd.Flags().StringVarP(&output, "output", "o", "", "file to write (default: delistd-complaint-<broker>-<date>.html)")
	return cmd
}

func runComplaint(brokerID, output string) error {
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
	defer func() { _ = store.Close() }()
	requests, err := store.GetAllRequests(activeProfile.ID)
	if err != nil {
		return fmt.Errorf("failed to read requests: %w", err)
	}
	responses, err := store.GetBrokerResponsesForExport(activeProfile.ID)
	if err != nil {
		return fmt.Errorf("failed to read responses: %w", err)
	}
	brokerDB, err := broker.Load(brokerFile)
	if err != nil {
		return fmt.Errorf("failed to load brokers: %w", err)
	}
	engine, err := emailtmpl.NewEngine()
	if err != nil {
		return err
	}
	if err := engine.UseConfig(cfg); err != nil {
		return fmt.Errorf("custom template: %w", err)
	}
	now := time.Now()
	report := evidence.Build(activeProfile.Profile, requests, responses, brokerDB, engine, time.Time{}, now)

	if brokerID == "" {
		candidates := evidence.ComplaintCandidates(report)
		if len(candidates) == 0 {
			fmt.Println("No broker is past its reply deadline without an answer.")
			return nil
		}
		fmt.Printf("⚖️  %d broker(s) past their reply deadline without an answer:\n", len(candidates))
		for _, b := range candidates {
			due := b.DeadlineDate
			if !b.PastDeadline {
				due = b.CheckDeadlineDate
			}
			fmt.Printf("  • %s (%s), reply was due %s\n", b.BrokerName, b.BrokerID, due.Format("2 Jan 2006"))
		}
		fmt.Println("Prepare one with: delistd complaint <broker-id>")
		return nil
	}

	c, err := evidence.BuildComplaint(activeProfile.Profile, report, brokerID, now)
	if err != nil {
		return err
	}
	html, err := evidence.RenderComplaintHTML(c)
	if err != nil {
		return err
	}
	if output == "" {
		output = fmt.Sprintf("delistd-complaint-%s-%s.html", brokerID, now.Format("2006-01-02"))
	}
	if err := os.WriteFile(output, html, 0o600); err != nil {
		return fmt.Errorf("failed to write %s: %w", output, err)
	}
	fmt.Printf("✅ Complaint pack for %s written to %s\n", c.Broker.BrokerName, output)
	fmt.Println("   Open it in a browser, add your identity number, check every detail, then submit it yourself.")
	return nil
}
