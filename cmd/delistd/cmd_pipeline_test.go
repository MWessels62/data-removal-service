package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/history"
)

func TestPipelineBreakdownWithoutTheCheckStepIsTheOldList(t *testing.T) {
	var buf bytes.Buffer
	writePipelineBreakdown(&buf, map[history.PipelineStatus]int{history.PipelineConfirmed: 3, history.PipelineEmailSent: 7}, false)
	out := buf.String()
	if strings.Contains(out, "Step") || strings.Contains(out, "Check") {
		t.Errorf("a setup without the check step should not see it:\n%s", out)
	}
	if lines := strings.Split(strings.TrimSpace(out), "\n"); len(lines) != 12 { // heading plus the eleven statuses
		t.Errorf("expected the heading and 11 status lines, got %d:\n%s", len(lines), out)
	}
	if !strings.Contains(out, "Confirmed:             3") || !strings.Contains(out, "Email sent:            7") {
		t.Errorf("counts missing:\n%s", out)
	}
}

func TestPipelineBreakdownWithTheCheckStepListsItFirst(t *testing.T) {
	var buf bytes.Buffer
	writePipelineBreakdown(&buf, map[history.PipelineStatus]int{
		history.PipelineCheckSent: 4, history.PipelineCheckNeedsYou: 2, history.PipelineCheckHoldsData: 5,
		history.PipelineCheckNoReply: 1, history.PipelineCheckNotFound: 6, history.PipelineConfirmed: 3,
	}, true)
	out := buf.String()
	last := -1
	for _, marker := range []string{"Step 1 · Check", "Check sent:          4", "Check needs you:     2", "Ready for removal:   5",
		"No reply:            1", "Not found:           6", "Step 2 · Removal", "Email sent:", "Confirmed:             3"} {
		at := strings.Index(out, marker)
		if at < 0 || at < last {
			t.Fatalf("%q is missing or out of order:\n%s", marker, out)
		}
		last = at
	}
}

func TestShowCheckStep(t *testing.T) {
	off := &config.Config{}
	on := &config.Config{Options: config.Options{Flow: config.FlowCheckFirst}}
	none := map[history.PipelineStatus]int{history.PipelineEmailSent: 9}
	some := map[history.PipelineStatus]int{history.PipelineCheckNotFound: 1}
	for _, c := range []struct {
		name  string
		cfg   *config.Config
		stats map[history.PipelineStatus]int
		want  bool
	}{
		{"no config, no checks", nil, none, false},
		{"flow off, no checks", off, none, false},
		{"flow on, no checks", on, none, true},
		{"flow off, a broker is in the check step", off, some, true},
	} {
		if got := showCheckStep(c.cfg, c.stats); got != c.want {
			t.Errorf("%s: showCheckStep = %v, want %v", c.name, got, c.want)
		}
	}
}
