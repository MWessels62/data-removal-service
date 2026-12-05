package main

import (
	"fmt"
	"time"

	"github.com/drumandbytes/delistd/internal/broker"
	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/history"
	"github.com/spf13/cobra"
)

func markCheckedCmd() *cobra.Command {
	var (
		found    string
		notFound bool
		blocked  bool
		dryRun   bool
	)
	cmd := &cobra.Command{
		Use:   "mark-checked [broker-id ...]",
		Short: "Record what you found when you searched a people-search site yourself",
		Long: `Record the result of searching a people-search site for yourself, as the
check step for that broker. Only people-search brokers can be checked this
way: they are the ones with a public search page.

Search the site in your own browser, then record one of:
  --found <link>   it lists you; give the link to that page. The broker
                   moves to Ready for removal, and 'delistd advance' sends
                   its removal request once you approve it.
  --not-found      no listing. The broker shows as Not found, which is not
                   the same as "holds no data": search again later.
  --blocked        a bot check, CAPTCHA, login or paywall stopped you. The
                   broker shows as Needs you. Don't get round the block.

Each result is a history row of its own, so an earlier result stays on record.
Nothing is sent to the broker, and a search doesn't count toward
options.daily_send_limit.

With no broker and no result, it lists the people-search sites, where to
search each one, and the last result you recorded.

Examples:
  delistd mark-checked
  delistd mark-checked intelius --found https://www.intelius.com/people-search/...
  delistd mark-checked spokeo whitepages --blocked
  delistd mark-checked beenverified --not-found`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runMarkChecked(args, found, notFound, blocked, dryRun)
		},
	}
	cmd.Flags().StringVar(&found, "found", "", "the site lists you: the link to the page that does")
	cmd.Flags().BoolVar(&notFound, "not-found", false, "the site has no listing for you")
	cmd.Flags().BoolVar(&blocked, "blocked", false, "a bot check, CAPTCHA, login or paywall stopped the search")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be recorded without writing")
	cmd.MarkFlagsMutuallyExclusive("found", "not-found", "blocked")
	return cmd
}

func runMarkChecked(args []string, found string, notFound, blocked, dryRun bool) error {
	var result history.SearchResult
	switch {
	case found != "":
		result = history.SearchFound
	case notFound:
		result = history.SearchNotFound
	case blocked:
		result = history.SearchBlocked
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

	if len(args) == 0 {
		if result != "" {
			return fmt.Errorf("name the broker you searched, e.g. delistd mark-checked intelius --not-found")
		}
		return listSiteSearches(brokerDB, activeProfile.ID)
	}
	if result == "" {
		return fmt.Errorf("say what the search showed: --found <link>, --not-found or --blocked")
	}
	if result == history.SearchFound && len(args) > 1 {
		return fmt.Errorf("--found takes one broker at a time, with the link to its listing")
	}

	var brokers []broker.Broker
	for _, id := range args {
		b := brokerDB.FindByID(id)
		if b == nil {
			return fmt.Errorf("no broker with id %q (see `delistd mark-checked` for the sites you can search)", id)
		}
		if !b.SiteSearchable() {
			return fmt.Errorf("%s isn't a people-search site, so it can't be checked by searching it: send it a check letter instead (delistd send --stage check --broker %s)", b.Name, b.ID)
		}
		brokers = append(brokers, *b)
	}
	listing := ""
	if result == history.SearchFound {
		if listing, err = brokers[0].CheckListingURL(found); err != nil {
			return err
		}
	}

	if dryRun {
		fmt.Printf("🔍 Would record %q for:\n", result.Label())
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

	now := time.Now()
	for _, b := range brokers {
		if err := store.Add(history.SearchRecord(activeProfile.ID, b.ID, b.Name, b.Email, result, listing, now)); err != nil {
			return fmt.Errorf("failed to record %s: %w", b.ID, err)
		}
	}

	if len(cfg.GetProfiles()) > 1 {
		fmt.Printf("Profile: %s\n", activeProfile.ID)
	}
	for _, b := range brokers {
		switch result {
		case history.SearchFound:
			fmt.Printf("✅ %s lists you. It is now Ready for removal.\n", b.Name)
			if b.Email != "" {
				fmt.Printf("   Send its removal request with: delistd advance --broker %s\n", b.ID)
			} else {
				fmt.Printf("   It takes removals through its web form only: %s\n", b.OptOutURL)
				fmt.Printf("   Use your listing link there, then record it with: delistd mark-sent %s\n", b.ID)
			}
		case history.SearchNotFound:
			fmt.Printf("✅ %s: no listing found. It shows as Not found; search again in a few months.\n", b.Name)
		case history.SearchBlocked:
			fmt.Printf("✅ %s: search blocked. It shows as Needs you in the Pipeline.\n", b.Name)
		}
	}
	return nil
}

// listSiteSearches prints the people-search sites, where to search each, and
// the last site search recorded for it.
func listSiteSearches(db *broker.BrokerDatabase, profileID string) error {
	var sites []broker.Broker
	for _, b := range db.Brokers {
		if b.SiteSearchable() {
			sites = append(sites, b)
		}
	}
	if len(sites) == 0 {
		fmt.Println("No people-search sites in your broker list.")
		return nil
	}

	last := map[string]history.Record{}
	store, err := openHistoryStore(history.DBPathFor(resolveConfigPath()))
	if err != nil {
		return fmt.Errorf("failed to open history: %w", err)
	}
	all, err := store.GetAllRequests(profileID)
	_ = store.Close()
	if err != nil {
		return fmt.Errorf("failed to read history: %w", err)
	}
	for _, r := range all { // oldest first, so the last one wins
		if r.SentMethod == history.SentMethodSearch {
			last[r.BrokerID] = r
		}
	}

	fmt.Printf("🔎 %d people-search sites you can search yourself\n", len(sites))
	fmt.Println("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	for _, b := range sites {
		state := "not searched yet"
		if r, ok := last[b.ID]; ok {
			if res, ok := history.SearchResultFor(r); ok {
				state = fmt.Sprintf("%s on %s", res.Label(), r.SentAt.Format("2 Jan 2006"))
			}
		}
		fmt.Printf("%-24s %s\n   %s\n", b.ID, state, b.SearchURL())
	}
	fmt.Println()
	fmt.Println("Record a result with: delistd mark-checked <id> --found <link> | --not-found | --blocked")
	return nil
}
