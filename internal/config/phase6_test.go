package config

import (
	"strings"
	"testing"
)

func TestPhase6OptionsDefaults(t *testing.T) {
	cfg, err := Load(writeTestConfig(t, minimalConfig))
	if err != nil {
		t.Fatal(err)
	}
	o := cfg.Options
	if o.Unverifiable() != UnverifiableHold || !o.CheckReminderOn() || o.AutoAdvance ||
		o.RecheckNotFoundDays() != 90 || o.RecheckNoDataDays() != 180 {
		t.Errorf("defaults: unverifiable %q reminder %v advance %v recheck %d/%d",
			o.Unverifiable(), o.CheckReminderOn(), o.AutoAdvance, o.RecheckNotFoundDays(), o.RecheckNoDataDays())
	}
}

func TestPhase6OptionsRead(t *testing.T) {
	cfg, err := Load(writeTestConfig(t, minimalConfig+`options:
  flow: check_first
  unverifiable_brokers: Minimal
  check_reminder: never
  auto_advance: true
  recheck_days:
    not_found: 30
    no_data: 365
`))
	if err != nil {
		t.Fatal(err)
	}
	o := cfg.Options
	if o.Unverifiable() != UnverifiableMinimal || o.CheckReminderOn() || !o.AutoAdvance ||
		o.RecheckNotFoundDays() != 30 || o.RecheckNoDataDays() != 365 {
		t.Errorf("read: %+v", o)
	}
}

func TestPhase6OptionsRejectTypos(t *testing.T) {
	for name, tc := range map[string]struct{ options, want string }{
		"unverifiable typo": {"  unverifiable_brokers: minimum\n", "options.unverifiable_brokers"},
		"reminder typo":     {"  check_reminder: twice\n", "options.check_reminder"},
		"negative recheck":  {"  recheck_days:\n    not_found: -1\n", "recheck_days.not_found"},
		"huge recheck":      {"  recheck_days:\n    no_data: 4000\n", "recheck_days.no_data"},
	} {
		_, err := Load(writeTestConfig(t, minimalConfig+"options:\n"+tc.options))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want it to name %s", name, err, tc.want)
		}
	}
}

func TestLoginIdleMinutes(t *testing.T) {
	cfg, err := Load(writeTestConfig(t, minimalConfig))
	if err != nil || cfg.Options.LoginIdle().Minutes() != 30 {
		t.Fatalf("default: %v %v", cfg.Options.LoginIdle(), err)
	}
	cfg, err = Load(writeTestConfig(t, minimalConfig+"options:\n  login_idle_minutes: 10\n"))
	if err != nil || cfg.Options.LoginIdle().Minutes() != 10 {
		t.Errorf("10: %v %v", cfg.Options.LoginIdle(), err)
	}
	if _, err := Load(writeTestConfig(t, minimalConfig+"options:\n  login_idle_minutes: 5000\n")); err == nil {
		t.Error("5000 minutes accepted")
	}
}

func TestPlusAddress(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"jane@gmail.com", "experian-south-africa"}: "jane+experian-south-africa@gmail.com",
		{"jane+old@gmail.com", "xds"}:               "jane+xds@gmail.com",
		{"Jane@Gmail.com", "Odd ID!"}:               "Jane+odd-id@Gmail.com",
		{"not-an-address", "xds"}:                   "",
		{"jane@gmail.com", "!!!"}:                   "",
	} {
		if got := PlusAddress(in[0], in[1]); got != want {
			t.Errorf("PlusAddress(%q, %q) = %q, want %q", in[0], in[1], got, want)
		}
	}
	if (Options{}).CheckReplyTo("jane@gmail.com", "xds") != "" {
		t.Error("CheckReplyTo without the option")
	}
}
