package main

import (
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/history"
	"github.com/spf13/cobra"
)

// showCheckStep reports whether the pipeline output should include Step 1: the
// config turns the check step on, or some broker is already in it.
func showCheckStep(cfg *config.Config, stats map[history.PipelineStatus]int) bool {
	if cfg != nil && cfg.Options.CheckFirst() {
		return true
	}
	for _, s := range []history.PipelineStatus{
		history.PipelineCheckSent, history.PipelineCheckNeedsYou, history.PipelineCheckHoldsData,
		history.PipelineCheckNotFound, history.PipelineCheckNoReply,
	} {
		if stats[s] > 0 {
			return true
		}
	}
	return false
}

// writePipelineBreakdown prints the stage counts. Without the check step the
// output is the same list it has always been; with it, the check statuses come
// first under "Step 1" and the removal statuses under "Step 2".
func writePipelineBreakdown(w io.Writer, stats map[history.PipelineStatus]int, showCheck bool) {
	_, _ = fmt.Fprintln(w, "📊 Pipeline Stage Breakdown:")
	if showCheck {
		_, _ = fmt.Fprintln(w, "  Step 1 · Check")
		_, _ = fmt.Fprintf(w, "    🔎 Check sent:          %d\n", stats[history.PipelineCheckSent])
		_, _ = fmt.Fprintf(w, "    🙋 Check needs you:     %d\n", stats[history.PipelineCheckNeedsYou])
		_, _ = fmt.Fprintf(w, "    📬 Ready for removal:   %d\n", stats[history.PipelineCheckHoldsData])
		_, _ = fmt.Fprintf(w, "    🤷 No reply:            %d\n", stats[history.PipelineCheckNoReply])
		_, _ = fmt.Fprintf(w, "    🔍 Not found:           %d\n", stats[history.PipelineCheckNotFound])
		_, _ = fmt.Fprintln(w, "  Step 2 · Removal")
	}
	// Under the Step 2 heading the removal lines sit two spaces deeper.
	pad := ""
	if showCheck {
		pad = "  "
	}
	_, _ = fmt.Fprintf(w, "%s  📧 Email sent:            %d\n", pad, stats[history.PipelineEmailSent])
	_, _ = fmt.Fprintf(w, "%s  ⏳ Awaiting response:     %d\n", pad, stats[history.PipelineAwaitingResponse])
	_, _ = fmt.Fprintf(w, "%s  📝 Form required:         %d\n", pad, stats[history.PipelineFormRequired])
	_, _ = fmt.Fprintf(w, "%s  ✏️  Form filled:           %d\n", pad, stats[history.PipelineFormFilled])
	_, _ = fmt.Fprintf(w, "%s  🤖 Awaiting CAPTCHA:      %d\n", pad, stats[history.PipelineAwaitingCaptcha])
	_, _ = fmt.Fprintf(w, "%s  ✅ CAPTCHA solved:        %d\n", pad, stats[history.PipelineCaptchaSolved])
	_, _ = fmt.Fprintf(w, "%s  🔗 Awaiting confirmation: %d\n", pad, stats[history.PipelineAwaitingConfirmation])
	_, _ = fmt.Fprintf(w, "%s  ✅ Confirmed:             %d\n", pad, stats[history.PipelineConfirmed])
	_, _ = fmt.Fprintf(w, "%s  ℹ️  No data held:          %d\n", pad, stats[history.PipelineNoData])
	_, _ = fmt.Fprintf(w, "%s  ❌ Rejected:              %d\n", pad, stats[history.PipelineRejected])
	_, _ = fmt.Fprintf(w, "%s  💥 Failed:                %d\n", pad, stats[history.PipelineFailed])
}

func pipelineCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "pipeline",
		Short: "Show pipeline status and statistics",
		Long:  "Display the current status of the removal pipeline, including pending tasks and response classifications.",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runPipelineStatus()
		},
	}

	return cmd
}

func runPipelineStatus() error {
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
	store.SetCheckSilenceDays(cfg.Options.CheckSilenceDays)

	fmt.Println("🔄 Pipeline Status")
	fmt.Println("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	if len(cfg.GetProfiles()) > 1 {
		fmt.Printf("👤 Profile: %s\n", activeProfile.ID)
	}
	fmt.Println()

	pipelineStats, err := store.GetPipelineStats(activeProfile.ID)
	if err != nil {
		return fmt.Errorf("failed to get pipeline stats: %w", err)
	}

	writePipelineBreakdown(os.Stdout, pipelineStats, showCheckStep(cfg, pipelineStats))

	if ready, err := store.ReadyForRemoval(activeProfile.ID); err == nil && len(ready) > 0 {
		fmt.Println()
		fmt.Println("📬 Ready for removal (their check says they hold data):")
		ids := make([]string, 0, len(ready))
		for _, r := range ready {
			fmt.Printf("  • %s (%s)\n", r.BrokerName, r.BrokerID)
			ids = append(ids, r.BrokerID)
		}
		fmt.Printf("  Send their removal requests with: delistd send --broker %s\n", strings.Join(ids, ","))
	}

	responseStats, err := store.GetResponseStats(activeProfile.ID)
	if err != nil {
		fmt.Printf("\n⚠️  Could not get response stats: %v\n", err)
	} else if len(responseStats) > 0 {
		fmt.Println()
		fmt.Println("📬 Response Classification:")
		for responseType, count := range responseStats {
			fmt.Printf("  %s: %d\n", responseType, count)
		}
	}

	pending, completed, skipped, err := store.GetPendingTaskStats(activeProfile.ID)
	if err != nil {
		fmt.Printf("\n⚠️  Could not get task stats: %v\n", err)
	} else if pending+completed+skipped > 0 {
		fmt.Println()
		fmt.Println("📋 Pending Tasks:")
		fmt.Printf("  ⏳ Pending:   %d\n", pending)
		fmt.Printf("  ✅ Completed: %d\n", completed)
		fmt.Printf("  ⏭️  Skipped:   %d\n", skipped)
	}

	tasks, err := store.GetPendingTasks(activeProfile.ID, "", "pending")
	if err == nil && len(tasks) > 0 {
		fmt.Println()
		fmt.Println("🎯 Action Required:")
		for _, task := range tasks {
			fmt.Printf("  • %s [%s] - %s\n", task.BrokerName, task.TaskType, task.FormURL)
		}
	}

	return nil
}
