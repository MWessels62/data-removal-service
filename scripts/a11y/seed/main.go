// Seeds a throwaway HOME with a fictional profile and a spread of history so
// the accessibility scan sees every status colour, badge and task type.
// usage: go run ./scripts/a11y/seed <home-dir>
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/history"
)

const cfg = `profiles:
  - id: default
    first_name: Jane
    last_name: Doe
    email: jane@example.com
    country: Latvia
email:
  provider: smtp
  from: jane@example.com
  smtp:
    host: smtp.example.com
    port: 465
    username: jane@example.com
    password: xxxxxxxxxxxxxxxx
    use_tls: true
options:
  template: gdpr
  send_mode: manual
  flow: check_first
`

func main() {
	if len(os.Args) != 2 {
		log.Fatal("usage: seed <home-dir>")
	}
	dir := filepath.Join(os.Args[1], ".eraser")
	must(os.MkdirAll(dir, 0o700))
	must(os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(cfg), 0o600))
	// An encrypted profile, locked in the server, so the scan sees the
	// switcher's locked entry, the Log in button and the login page.
	c, err := config.Load(filepath.Join(dir, "config.yaml"))
	must(err)
	c.Profiles = append(c.Profiles, config.NamedProfile{ID: "private", Profile: config.Profile{FirstName: "Jane", LastName: "Private", Email: "jane.private@example.com"}})
	must(c.SealProfile("private", "a fictional passphrase"))
	must(config.Save(filepath.Join(dir, "config.yaml"), c))
	s, err := history.NewStore(filepath.Join(dir, "history.db"))
	must(err)
	defer func() { must(s.Close()) }()

	now := time.Now()
	rows := []struct {
		id     string
		status history.Status
		stage  history.PipelineStatus
	}{
		{"spokeo", history.StatusSent, history.PipelineAwaitingResponse},
		{"beenverified", history.StatusSent, history.PipelineAwaitingResponse},
		{"whitepages", history.StatusSent, history.PipelineConfirmed},
		{"intelius", history.StatusSent, history.PipelineConfirmed},
		{"radaris", history.StatusSent, history.PipelineNoData},
		{"peoplefinders", history.StatusSent, history.PipelineRejected},
		{"acme", history.StatusSent, history.PipelineFormRequired},
		{"globex", history.StatusFailed, history.PipelineFailed},
	}
	for _, r := range rows {
		rec := &history.Record{ProfileID: "default", BrokerID: r.id, BrokerName: r.id, Email: "privacy@" + r.id + ".test",
			Template: "gdpr", Status: r.status, SentAt: now, SentMethod: "manual"}
		if r.status == history.StatusFailed {
			rec.Error = "connection refused"
		}
		must(s.Add(rec))
		must(s.UpdatePipelineStatus("default", r.id, r.stage))
	}
	// The check step: a letter in each state, a reminder and a re-search due,
	// and site searches, so the Pipeline groups, Run check, Search sites and
	// Send removal pages all have something to show.
	checks := []struct {
		id      string
		daysAgo int
		stage   history.PipelineStatus
	}{
		{"nuwber", 2, history.PipelineCheckSent},
		{"mylife", 5, history.PipelineCheckHoldsData},
		{"thatsthem", 8, history.PipelineCheckNeedsYou},
		{"usphonebook", 45, history.PipelineCheckSent}, // No reply, and a reminder is due
	}
	for _, c := range checks {
		must(s.Add(&history.Record{ProfileID: "default", BrokerID: c.id, BrokerName: c.id, Email: "privacy@" + c.id + ".test",
			Template: "access-generic", Status: history.StatusSent, SentAt: now.AddDate(0, 0, -c.daysAgo), SentMethod: "manual",
			Stage: history.StageCheck, PipelineStatus: c.stage}))
	}
	must(s.Add(history.SearchRecord("default", "truepeoplesearch", "TruePeopleSearch", "", history.SearchFound,
		"https://www.truepeoplesearch.com/find/person/jane-doe", now.AddDate(0, 0, -3))))
	must(s.Add(history.SearchRecord("default", "fastpeoplesearch", "FastPeopleSearch", "", history.SearchNotFound, "", now.AddDate(0, 0, -100))))
	must(s.Add(history.SearchRecord("default", "searchpeoplefree", "SearchPeopleFree", "", history.SearchBlocked, "", now.AddDate(0, 0, -1))))
	must(s.Add(&history.Record{ProfileID: "default", BrokerID: "acxiom", BrokerName: "acxiom", Email: "privacy@acxiom.test",
		Template: "gdpr", Status: history.StatusSent, SentAt: now, SentMethod: "manual", MinimalProfile: true}))

	for i, t := range []history.TaskType{history.TaskManualForm, history.TaskCaptcha, history.TaskConfirm, history.TaskReview} {
		must(s.AddPendingTask(&history.PendingTask{ProfileID: "default", BrokerID: rows[6].id, BrokerName: fmt.Sprintf("Example Data Co %d", i+1),
			TaskType: t, FormURL: "https://privacy.example-data.test/optout", Status: "pending", ReviewReason: "reply is ambiguous"}))
	}
	must(s.CreateBatchApproval(history.BatchApproval{PlanID: "b7c0f3e91d2a4c58", ProfileID: "default", Digest: "d",
		Preview:   `{"profile_fields":{"first_name":"Jane","last_name":"Doe","email":"jane@example.com","country":"Latvia"},"forms":[{"broker":"Example Data Co","url":"https://privacy.example-data.test/optout"}],"emails":[]}`,
		ExpiresAt: now.Add(15 * time.Minute)}))
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}
