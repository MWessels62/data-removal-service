package web

import (
	"strings"
	"testing"
	"time"

	"github.com/drumandbytes/delistd/internal/history"
	"github.com/drumandbytes/delistd/internal/smtptest"
)

func TestRelativeDates(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	for d, want := range map[time.Duration]string{
		-30 * time.Second:    "just now",
		-5 * time.Minute:     "5 minutes ago",
		-3 * time.Hour:       "3 hours ago",
		-30 * time.Hour:      "yesterday",
		-72 * time.Hour:      "3 days ago",
		5 * 24 * time.Hour:   "in 5 days",
		-60 * 24 * time.Hour: "7 Oct 2026",
		1 * time.Hour:        "in 1 hour",
	} {
		if got := relative(now.Add(d), now); got != want {
			t.Errorf("relative(%v) = %q, want %q", d, got, want)
		}
	}
	if got := string(when(now)); !strings.Contains(got, `title="6 Dec 2026, 12:00"`) {
		t.Errorf("when = %s", got)
	}
}

func TestDueChip(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	for days, want := range map[int][2]string{
		20: {"Reply due in 20 days", "neutral"},
		5:  {"Reply due in 5 days", "warning"},
		1:  {"Reply due tomorrow", "warning"},
		-1: {"1 day overdue", "error"},
		-9: {"9 days overdue", "error"},
	} {
		text, tone := dueChip(now.AddDate(0, 0, days), now)
		if text != want[0] || tone != want[1] {
			t.Errorf("%d days: %q %q, want %v", days, text, tone, want)
		}
	}
}

func TestStatusTones(t *testing.T) {
	for kind, want := range map[string]string{
		"confirmed": "success", "no_data_held": "success", "check_holds_data": "warning", "identity_required": "warning",
		"rejected": "error", "check_no_reply": "error", "email_sent": "neutral", "pending": "neutral",
	} {
		if got := statusTone(kind); got != want {
			t.Errorf("statusTone(%q) = %q, want %q", kind, got, want)
		}
	}
}

func TestDashboardWhatsNextAndCountdowns(t *testing.T) {
	s := checkServer(t, smtptest.Start(t), nil)
	page := checkGET(s, "/").Body.String()
	if !strings.Contains(page, "What's next") || !strings.Contains(page, "Nothing needs you right now") {
		t.Error("an empty history should say nothing needs you")
	}

	now := time.Now()
	seedWebCheck(t, s, "za-one", now.AddDate(0, 0, -40), "smtp", history.PipelineCheckSent) // overdue: reminder + complaint
	seedWebCheck(t, s, "za-two", now.AddDate(0, 0, -5), "smtp", history.PipelineCheckHoldsData)
	seedWebCheck(t, s, "eu-one", now.AddDate(0, 0, -2), "smtp", history.PipelineCheckSent) // waiting, due later
	page = checkGET(s, "/").Body.String()
	for _, want := range []string{"1 broker is ready for its removal request", "1 reminder or re-check is due", "1 broker is past its reply deadline", `href="/complaints/za-one"`} {
		if !strings.Contains(page, want) {
			t.Errorf("What's next is missing %q", want)
		}
	}
	if strings.Index(page, "ready for its removal") > strings.Index(page, "past its reply deadline") {
		t.Error("What's next is out of order")
	}

	reqs := checkGET(s, "/pipeline?view=requests").Body.String()
	if !strings.Contains(reqs, "Reply due in 28 days") && !strings.Contains(reqs, "Reply due in 29 days") {
		t.Error("the waiting broker has no countdown")
	}
	if !strings.Contains(reqs, "days overdue") || !strings.Contains(reqs, "status-legend") {
		t.Error("the overdue broker has no overdue chip, or the legend is missing")
	}
	if tl := checkGET(s, "/brokers/za-one/timeline").Body.String(); !strings.Contains(tl, "days overdue") {
		t.Error("the timeline has no countdown")
	}
}
