package main

import (
	"fmt"
	"strings"

	"github.com/drumandbytes/delistd/internal/broker"
	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/email"
	"github.com/drumandbytes/delistd/internal/history"
	emailtmpl "github.com/drumandbytes/delistd/internal/template"
)

// stageFlagHelp is the --stage help text shared by send, draft and mark-sent.
const stageFlagHelp = "Pipeline step: remove (a removal request, the default) or check (a letter that only asks whether the broker holds anything, with your name and email only)"

// parseStage reads --stage: "remove" (the default) or "check".
func parseStage(s string) (history.Stage, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "remove", "removal":
		return history.StageRemove, nil
	case "check":
		return history.StageCheck, nil
	}
	return "", fmt.Errorf("invalid --stage %q: must be remove or check", s)
}

// checkScoped keeps the brokers whose countries list names the profile's
// country. With no broker named and no filter given, a check goes to these:
// they are the brokers a check letter is written for (the POPIA letter for a
// South African profile), and they are the ones most likely to answer it.
func checkScoped(brokers []broker.Broker, profileCountry string) []broker.Broker {
	var out []broker.Broker
	for _, b := range brokers {
		if b.ScopedTo(profileCountry) {
			out = append(out, b)
		}
	}
	return out
}

// requestTemplate is the letter a request in this step uses for b: the
// configured template for a removal request, the letter chosen for b for a check.
func requestTemplate(stage history.Stage, removalTemplate string, b broker.Broker) string {
	if stage == history.StageCheck {
		return emailtmpl.CheckTemplateFor(b)
	}
	return removalTemplate
}

// renderRequest renders the request for b in this step. A check always uses
// the minimal profile.
func renderRequest(engine *emailtmpl.Engine, stage history.Stage, removalTemplate string, p config.Profile, b broker.Broker) (*emailtmpl.Email, error) {
	return renderRequestWith(engine, stage, removalTemplate, p, b, email.RequestOptions{})
}

// renderRequestWith is renderRequest for a reminder or a minimal removal letter.
func renderRequestWith(engine *emailtmpl.Engine, stage history.Stage, removalTemplate string, p config.Profile, b broker.Broker, opts email.RequestOptions) (*emailtmpl.Email, error) {
	return email.RenderRequest(engine, stage, requestTemplate(stage, removalTemplate, b), p, b, opts)
}

// dueSettings are the config values that decide when a check is due a
// reminder or a re-check.
func dueSettings(cfg *config.Config) history.DueSettings {
	return history.DueSettings{
		SilenceDays:  cfg.Options.CheckSilenceDays,
		NotFoundDays: cfg.Options.RecheckNotFoundDays(),
		NoDataDays:   cfg.Options.RecheckNoDataDays(),
		Reminders:    cfg.Options.CheckReminderOn(),
	}
}

// unverifiable keeps the brokers no check covers: not scoped to the
// profile's country, not a people-search site you can search yourself, and
// never sent a check. options.unverifiable_brokers decides what they get
// under flow: check_first.
func unverifiable(brokers []broker.Broker, profileCountry string, checked map[string]history.BrokerStatus) []broker.Broker {
	var out []broker.Broker
	for _, b := range brokers {
		if _, ok := checked[b.ID]; ok || b.ScopedTo(profileCountry) || b.SiteSearchable() {
			continue
		}
		out = append(out, b)
	}
	return out
}

// filterChecksByStatus is filterBrokersByStatus for the check step. A check
// isn't re-sent on the removal cooldown: "eligible" means the broker has never
// been sent one, the last one failed to go out, or it is due a reminder or a
// re-check (see history.DueChecks).
func filterChecksByStatus(brokers []broker.Broker, statuses map[string]history.BrokerStatus, statusFilter string, due map[string]history.Due) []broker.Broker {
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
			d := due[b.ID]
			include = !exists || status.Status != history.StatusSent || d.Kind == history.DueReminder || d.Kind == history.DueRecheck
		}
		if include {
			filtered = append(filtered, b)
		}
	}
	return filtered
}

// checkFirstHold explains why a removal send did nothing under flow:
// check_first, and how to send the brokers that are ready.
func checkFirstHold(ready []history.Record) {
	fmt.Println("🔒 options.flow is check_first, so removal requests only go to brokers you name with --broker.")
	if len(ready) == 0 {
		fmt.Println("   No broker is Ready for removal yet. Send checks with: delistd send --stage check")
		return
	}
	ids := make([]string, 0, len(ready))
	for _, r := range ready {
		ids = append(ids, r.BrokerID)
	}
	fmt.Printf("   %d broker(s) are Ready for removal (their check says they hold data): %s\n", len(ready), strings.Join(ids, ", "))
	fmt.Printf("   Send their removal requests with: delistd send --broker %s\n", strings.Join(ids, ","))
}
