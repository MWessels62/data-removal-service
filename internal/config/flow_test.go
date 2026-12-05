package config

import (
	"os"
	"strings"
	"testing"
)

func TestFlowDefaultsToRemoveAll(t *testing.T) {
	cfg, err := Load(writeTestConfig(t, minimalConfig))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Options.CheckFirst() {
		t.Error("the check step must be off unless the config turns it on")
	}
	if cfg.Options.Flow != "" || cfg.Options.CheckSilenceDays != 0 || cfg.Options.CustomTemplateLaw != "" {
		t.Errorf("new options should stay unset, got %+v", cfg.Options)
	}
}

func TestFlowAcceptsBothValuesInAnyCase(t *testing.T) {
	for flow, want := range map[string]bool{
		"remove_all":   false,
		"check_first":  true,
		"CHECK_FIRST":  true,
		" check_first": true,
	} {
		cfg, err := Load(writeTestConfig(t, minimalConfig+"options:\n  flow: \""+flow+"\"\n"))
		if err != nil {
			t.Fatalf("flow %q: %v", flow, err)
		}
		if got := cfg.Options.CheckFirst(); got != want {
			t.Errorf("flow %q: CheckFirst() = %v, want %v", flow, got, want)
		}
	}
}

func TestFlowOptionsRejectValuesThatWouldBeIgnored(t *testing.T) {
	for name, tc := range map[string]struct{ options, want string }{
		"misspelt flow":        {"flow: chek_first", "options.flow"},
		"negative silence":     {"check_silence_days: -1", "check_silence_days"},
		"absurd silence":       {"check_silence_days: 100000", "check_silence_days"},
		"unknown law":          {"custom_template_law: hipaa", "custom_template_law"},
		"law in the wrong key": {"flow: popia", "options.flow"},
	} {
		_, err := Load(writeTestConfig(t, minimalConfig+"options:\n  "+tc.options+"\n"))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: want an error naming %q, got %v", name, tc.want, err)
		}
	}
}

func TestFlowOptionsRoundTripThroughSave(t *testing.T) {
	path := writeTestConfig(t, minimalConfig+"options:\n  flow: check_first\n  check_silence_days: 45\n  custom_template_law: popia\n")
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	again, err := Load(path)
	if err != nil {
		t.Fatalf("Load after Save: %v", err)
	}
	if !again.Options.CheckFirst() || again.Options.CheckSilenceDays != 45 || again.Options.CustomTemplateLaw != "popia" {
		t.Errorf("options changed across a save: %+v", again.Options)
	}

	// A config that never set them must not gain the keys when saved.
	plain := writeTestConfig(t, minimalConfig)
	c, _ := Load(plain)
	if err := Save(plain, c); err != nil {
		t.Fatal(err)
	}
	if raw, _ := os.ReadFile(plain); strings.Contains(string(raw), "flow:") || strings.Contains(string(raw), "check_silence_days") || strings.Contains(string(raw), "custom_template_law") {
		t.Errorf("unset options leaked into the saved config:\n%s", raw)
	}
}
