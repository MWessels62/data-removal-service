package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/drumandbytes/delistd/internal/broker"
	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/email"
	"github.com/drumandbytes/delistd/internal/history"
	emailtmpl "github.com/drumandbytes/delistd/internal/template"
	"github.com/spf13/cobra"
)

func draftCmd() *cobra.Command {
	var (
		output     string
		regions    []string
		categories []string
		stageFlag  string
	)

	cmd := &cobra.Command{
		Use:   "draft [broker-id ...]",
		Short: "Render removal emails for you to send by hand",
		Long: `Render the removal request email(s) so you can send them yourself from
your own mail client - no SMTP credentials needed. After you send one, record
it with 'delistd mark-sent <broker-id>'.

With no -o, prints one broker's email (recipient, subject, body) to the
terminal. With -o <dir>, writes one .eml file per broker that opens straight
into Mail.app / Thunderbird / Outlook, already addressed.

With --stage check it renders the check instead: the letter that only asks
whether the broker holds anything, with your name and email only. With no
broker named and no filter, that means the brokers scoped to your country.
Record a hand-sent check with 'delistd mark-sent --stage check <broker-id>'.

Examples:
  delistd draft spokeo                 # print Spokeo's email
  delistd draft --stage check experian-south-africa   # print that broker's check
  delistd draft --region eu -o ./out   # one .eml per EU broker
  delistd draft --region eu,global --category people-search -o ./out
  delistd draft -o ./out               # one .eml per broker`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDraftForStage(args, output, regions, categories, stageFlag)
		},
	}

	cmd.Flags().StringVarP(&output, "output", "o", "", "write one .eml file per broker into this directory")
	cmd.Flags().StringSliceVar(&regions, "region", nil, "only brokers in these regions: us, eu, global (comma-separated or repeated)")
	cmd.Flags().StringSliceVar(&categories, "category", nil, "only brokers in these categories (comma-separated or repeated)")
	cmd.Flags().StringVar(&stageFlag, "stage", "remove", stageFlagHelp)

	return cmd
}

// runDraft renders removal requests; runDraftForStage takes the --stage value.
func runDraft(args []string, output string, regions, categories []string) error {
	return runDraftForStage(args, output, regions, categories, "")
}

func runDraftForStage(args []string, output string, regions, categories []string, stageFlag string) error {
	stage, err := parseStage(stageFlag)
	if err != nil {
		return err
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
	if stage == history.StageCheck && len(args) == 0 && len(regions) == 0 && len(categories) == 0 {
		brokers = checkScoped(brokers, activeProfile.Country)
	}
	if len(brokers) == 0 {
		fmt.Println("No brokers match.")
		return nil
	}
	markSent := "delistd mark-sent"
	if stage == history.StageCheck {
		markSent = "delistd mark-sent --stage check"
	}

	engine, err := emailtmpl.NewEngine()
	if err != nil {
		return fmt.Errorf("failed to init template engine: %w", err)
	}
	if err := engine.UseConfig(cfg); err != nil {
		return fmt.Errorf("custom template: %w", err)
	}
	tmpl := cfg.Options.Template
	if tmpl == "" {
		tmpl = "gdpr"
	}

	from := cfg.Email.From
	if from == "" {
		from = activeProfile.Email
	}

	// stdout mode: only sensible for a single broker.
	if output == "" {
		if len(brokers) != 1 {
			return fmt.Errorf("printing to the terminal only works for one broker; pass a single id, or use -o <dir> for %d brokers", len(brokers))
		}
		b := brokers[0]
		if strings.TrimSpace(b.Email) == "" {
			fmt.Printf("⚠️  %s has no email on file", b.Name)
			if b.OptOutURL != "" {
				fmt.Printf(" - use the opt-out form: %s", b.OptOutURL)
			}
			fmt.Println()
		}
		email, err := renderRequestWith(engine, stage, tmpl, activeProfile.Profile, b, draftOpts(cfg, stage, activeProfile, b))
		if err != nil {
			return fmt.Errorf("failed to render email for %s: %w", b.ID, err)
		}
		fmt.Printf("To: %s\n", b.Email)
		if email.ReplyTo != "" {
			fmt.Printf("Reply-To: %s\n", email.ReplyTo)
		}
		fmt.Printf("Subject: %s\n\n", email.Subject)
		fmt.Println(email.Body)
		fmt.Println("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
		fmt.Printf("After sending: %s %s\n", markSent, b.ID)
		return nil
	}

	if err := os.MkdirAll(output, 0o700); err != nil {
		return fmt.Errorf("failed to create %s: %w", output, err)
	}

	written, skipped := 0, 0
	for _, b := range brokers {
		if strings.TrimSpace(b.Email) == "" {
			skipped++
			continue
		}
		email, err := renderRequestWith(engine, stage, tmpl, activeProfile.Profile, b, draftOpts(cfg, stage, activeProfile, b))
		if err != nil {
			return fmt.Errorf("failed to render email for %s: %w", b.ID, err)
		}
		path := filepath.Join(output, b.ID+".eml")
		if err := os.WriteFile(path, emailtmpl.FormatEML(from, b.Email, email), 0o600); err != nil {
			return fmt.Errorf("failed to write %s: %w", path, err)
		}
		written++
	}

	fmt.Println("✉️  Drafts written")
	fmt.Println("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	fmt.Printf("   %d .eml file(s) in %s\n", written, output)
	if skipped > 0 {
		fmt.Printf("   %d broker(s) skipped (no email on file - use their opt-out form)\n", skipped)
	}
	fmt.Printf("   Open each in your mail client, send it, then: %s <broker-id>\n", markSent)
	return nil
}

// draftOpts gives a check its plus address when options.check_plus_address is on.
func draftOpts(cfg *config.Config, stage history.Stage, p config.NamedProfile, b broker.Broker) email.RequestOptions {
	if stage != history.StageCheck {
		return email.RequestOptions{}
	}
	return email.RequestOptions{ReplyTo: cfg.Options.CheckReplyTo(p.Email, b.ID)}
}
