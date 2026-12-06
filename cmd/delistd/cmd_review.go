package main

import (
	"fmt"

	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/inbox"
	"github.com/spf13/cobra"
)

func reviewCmd() *cobra.Command {
	var accept, dismiss int64
	cmd := &cobra.Command{
		Use:   "review",
		Short: "List broker replies that need your review, and accept or dismiss them",
		Long: `Replies the classifier wasn't sure about wait under Needs Review and don't
move the broker. With no flags this lists them, with what accepting each
would do.

  --accept <id>   agree with the reply's reading: the broker's latest
                  request in the step the reply answered moves to that
                  status (for example No data held), recorded as your
                  decision, and the reply leaves Needs Review.
  --dismiss <id>  take the reply off Needs Review and change nothing else.

The web UI does the same from each reply's Review page.

Examples:
  delistd review
  delistd review --accept 2
  delistd review --dismiss 5`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runReview(accept, dismiss)
		},
	}
	cmd.Flags().Int64Var(&accept, "accept", 0, "accept the reply with this id")
	cmd.Flags().Int64Var(&dismiss, "dismiss", 0, "dismiss the reply with this id, changing no status")
	cmd.MarkFlagsMutuallyExclusive("accept", "dismiss")
	return cmd
}

func runReview(accept, dismiss int64) error {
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

	switch {
	case accept != 0:
		plan, err := inbox.AcceptReview(store, activeProfile.ID, accept)
		if err != nil {
			return err
		}
		if plan.OK {
			fmt.Printf("✅ Accepted. %s: its latest %s is now %q, as your decision.\n", plan.Reply.BrokerName, stepNoun(plan.Stage), plan.Status)
		} else {
			fmt.Printf("✅ Reviewed. A %s reply changes no status, so %s stays where it is.\n", plan.Reply.ResponseType, plan.Reply.BrokerName)
		}
		return nil
	case dismiss != 0:
		if _, err := inbox.PlanReview(store, activeProfile.ID, dismiss); err != nil {
			return err
		}
		if err := inbox.DismissReview(store, activeProfile.ID, dismiss); err != nil {
			return err
		}
		fmt.Println("✅ Dismissed: off Needs Review, no status changed.")
		return nil
	}

	replies, err := store.GetBrokerResponses(activeProfile.ID, "", true, -1)
	if err != nil {
		return fmt.Errorf("failed to read replies: %w", err)
	}
	if len(replies) == 0 {
		fmt.Println("No replies need review.")
		return nil
	}
	fmt.Printf("👁️  %d repl(ies) need review\n", len(replies))
	fmt.Println("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	for _, r := range replies {
		fmt.Printf("[%d] %s · %s · %s\n    %s\n", r.ID, r.BrokerName, r.ResponseType, r.ReceivedAt.Format("2 Jan 2006"), r.EmailSubject)
		if plan, err := inbox.PlanReview(store, activeProfile.ID, r.ID); err == nil && plan.OK {
			fmt.Printf("    --accept moves its latest %s to %q\n", stepNoun(plan.Stage), plan.Status)
		} else {
			fmt.Println("    --accept only clears the flag (this kind of reply changes no status)")
		}
	}
	fmt.Println()
	fmt.Println("Read a reply in the web UI (Pipeline → Responses), then: delistd review --accept <id> | --dismiss <id>")
	return nil
}

func stepNoun(stage history.Stage) string {
	if stage == history.StageCheck {
		return "check"
	}
	return "removal request"
}
