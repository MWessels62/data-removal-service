package config

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/drumandbytes/delistd/internal/country"
	"gopkg.in/yaml.v3"
)

const defaultRateLimitMs = 2000

// defaultDailySendLimit stays safely under Gmail's ~500/day cap for a
// regular (non-Workspace) account, leaving headroom for other mail you send
// that same day.
const defaultDailySendLimit = 450

func checkFilePermissions(path string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if perm := info.Mode().Perm(); perm&0077 != 0 {
		return fmt.Errorf("config file %s has insecure permissions %04o; should be 0600", path, perm)
	}
	return nil
}

type Config struct {
	// Profiles tracks removal requests for several people against the same
	// brokers, mail account and options; history is kept per profile
	// (profile_id). Takes precedence over Profile.
	Profiles []NamedProfile `yaml:"profiles,omitempty"`
	// PassphraseProtected: mail passwords are encrypted with a passphrase on
	// top of the machine binding (see secret.go). Set with `delistd passphrase set`.
	PassphraseProtected bool        `yaml:"passphrase_protected,omitempty"`
	Email               EmailConfig `yaml:"email"`
	Options             Options     `yaml:"options"`
	Inbox               InboxConfig `yaml:"inbox,omitempty"`
	Pipeline            Pipeline    `yaml:"pipeline,omitempty"`
	Schedule            Schedule    `yaml:"schedule,omitempty"`
	Backup              Backup      `yaml:"backup,omitempty"`

	// locked holds encrypted profiles this process hasn't unlocked. They are
	// kept out of Profiles, so nothing can send for, list or overwrite them,
	// and Save writes them back unchanged. See sealed.go.
	locked []NamedProfile
}

// Backup is where encrypted backups of the config directory go (see
// internal/backup). Password is the backup password, stored like the mail
// passwords; the backups themselves are not bound to this machine.
type Backup struct {
	Folder   string `yaml:"folder,omitempty"`
	Password string `yaml:"password,omitempty"`
	// Weekly: the scheduled run (`delistd auto`) makes one when the newest
	// in Folder is a week old.
	Weekly bool `yaml:"weekly,omitempty"`
	// Keep is how many backups Folder keeps (0 means backup.DefaultKeep).
	Keep int `yaml:"keep,omitempty"`
}

// Ready reports whether a backup can be made without asking anything.
func (b Backup) Ready() bool { return b.Folder != "" && b.Password != "" }

// Schedule is the in-app fallback for automated cycles when the OS scheduler
// ('delistd schedule install') isn't set up.
type Schedule struct {
	// Enabled makes a running 'delistd serve' run a cycle every 6 hours.
	// Ignored while the OS job is installed.
	Enabled bool `yaml:"enabled,omitempty"`
}

// NamedProfile is a person's identity plus the stable ID used by --profile,
// history rows and the web UI's switcher.
type NamedProfile struct {
	// ID: short, lowercase, hyphenated. Stored verbatim in history.db, so
	// renaming it orphans the profile's existing history.
	ID      string `yaml:"id"`
	Profile `yaml:",inline"`
	// Mail overrides the shared email:/inbox: blocks for this profile only
	// (see EmailForProfile/InboxForProfile). nil = use the shared blocks.
	Mail *MailConfig `yaml:"mail,omitempty"`
	// Sealed is the encrypted form of everything above but the ID, for a
	// profile protected by its own passphrase (see sealed.go). On an unlocked
	// profile it only marks it as one to encrypt again on Save.
	Sealed string `yaml:"sealed,omitempty"`
	// ReplyKey is the public half of an encrypted profile's reply key
	// (base64 X25519): inbox scans encrypt its replies with it while it's
	// locked. Not secret; the private half is inside Sealed.
	ReplyKey string `yaml:"reply_key,omitempty"`
}

// MailConfig holds one profile's email/inbox overrides. Either field may be
// set independently - e.g. a profile can send from its own SMTP account
// while still sharing the default inbox for reply monitoring.
type MailConfig struct {
	Email *EmailConfig `yaml:"email,omitempty"`
	Inbox *InboxConfig `yaml:"inbox,omitempty"`
}

// EmailForProfile returns the SMTP config to use for sends made under this
// profile: its Mail.Email override if set, otherwise the shared top-level
// Email block.
func (c *Config) EmailForProfile(p NamedProfile) EmailConfig {
	if p.Mail != nil && p.Mail.Email != nil {
		return *p.Mail.Email
	}
	return c.Email
}

// InboxForProfile returns the IMAP config to use when monitoring replies for
// this profile: its Mail.Inbox override if set, otherwise the shared
// top-level Inbox block.
func (c *Config) InboxForProfile(p NamedProfile) InboxConfig {
	if p.Mail != nil && p.Mail.Inbox != nil {
		return *p.Mail.Inbox
	}
	return c.Inbox
}

// ConfiguredInboxes returns every enabled IMAP inbox across profiles (overrides
// or the shared one), deduplicated by address, so `monitor` covers everyone.
func (c *Config) ConfiguredInboxes() []InboxConfig {
	seen := make(map[string]bool)
	var result []InboxConfig
	for _, p := range c.GetProfiles() {
		inbox := c.InboxForProfile(p)
		if !inbox.Enabled {
			continue
		}
		key := strings.ToLower(inbox.Email)
		if seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, inbox)
	}
	return result
}

// DefaultProfileID is the synthetic ID used for the legacy single Profile
// block when no profiles: list is configured, and is what pre-multi-profile
// history rows are attributed to after the profile_id migration.
const DefaultProfileID = "default"

// GetProfiles returns every profile; before setup that's one empty "default"
// profile, so callers always have someone to edit.
func (c *Config) GetProfiles() []NamedProfile {
	if len(c.Profiles) > 0 {
		return c.Profiles
	}
	return []NamedProfile{{ID: DefaultProfileID}}
}

// PrimaryProfile is the "default" profile if there is one, else the first:
// the one `delistd init` edits and fresh-profile forms prefill from.
func (c *Config) PrimaryProfile() NamedProfile {
	profiles := c.GetProfiles()
	for _, p := range profiles {
		if strings.EqualFold(p.ID, DefaultProfileID) {
			return p
		}
	}
	return profiles[0]
}

// HasProfile reports whether setup has stored anyone's details yet.
func (c *Config) HasProfile() bool {
	for _, p := range c.GetProfiles() {
		if p.FirstName != "" {
			return true
		}
	}
	return false
}

// GetProfile resolves a profile by ID. Empty id works only when exactly one
// profile exists; otherwise it errors with the available IDs.
func (c *Config) GetProfile(id string) (NamedProfile, error) {
	profiles := c.GetProfiles()
	if id == "" {
		if len(profiles) == 1 {
			return profiles[0], nil
		}
		return NamedProfile{}, fmt.Errorf("multiple profiles configured (%s) - specify one with --profile", strings.Join(profileIDs(profiles), ", "))
	}
	for _, p := range profiles {
		if strings.EqualFold(p.ID, id) {
			return p, nil
		}
	}
	if c.IsLocked(id) {
		return NamedProfile{}, &LockedError{ID: id}
	}
	return NamedProfile{}, fmt.Errorf("no profile %q configured (available: %s)", id, strings.Join(profileIDs(profiles), ", "))
}

func profileIDs(profiles []NamedProfile) []string {
	ids := make([]string, len(profiles))
	for i, p := range profiles {
		ids[i] = p.ID
	}
	return ids
}

var nonSlugChars = regexp.MustCompile(`[^a-z0-9]+`)

// SlugifyID lowercases and hyphenates s, keeping only [a-z0-9]. Every profile
// ID must go through it: net/http silently drops non-ASCII bytes from
// Set-Cookie, so an ID with diacritics breaks the web UI's profile cookie.
func SlugifyID(s string) string {
	base := nonSlugChars.ReplaceAllString(strings.ToLower(strings.TrimSpace(s)), "-")
	base = strings.Trim(base, "-")
	if base == "" {
		return "profile"
	}
	return base
}

// SlugifyProfileID derives an ID from first/last name (see SlugifyID),
// appending -2, -3, ... when taken.
func SlugifyProfileID(firstName, lastName string, existing []NamedProfile) string {
	base := SlugifyID(firstName + "-" + lastName)

	taken := make(map[string]bool, len(existing))
	for _, p := range existing {
		taken[strings.ToLower(p.ID)] = true
	}

	id := base
	for n := 2; taken[id]; n++ {
		id = fmt.Sprintf("%s-%d", base, n)
	}
	return id
}

// InboxConfig holds IMAP settings for monitoring broker responses
type InboxConfig struct {
	Enabled       bool   `yaml:"enabled"`
	Provider      string `yaml:"provider,omitempty"`  // preset id (see Providers) that fills Server/Port; optional when they're set
	Server        string `yaml:"server"`              // e.g., "imap.fastmail.com"
	Port          int    `yaml:"port"`                // 993 = implicit TLS, anything else = STARTTLS
	Email         string `yaml:"email"`               // Email address to monitor
	Password      string `yaml:"password"`            // App password (not main password); with auth: oauth2, the refresh token
	Auth          string `yaml:"auth,omitempty"`      // "oauth2" signs in with OAuth (see AuthOAuth2); empty = password
	ClientID      string `yaml:"client_id,omitempty"` // OAuth app (client) id; empty = the shared default (DefaultOAuthClientID)
	Folder        string `yaml:"folder"`              // Folder to monitor (default: "INBOX")
	AutoArchive   bool   `yaml:"auto_archive"`        // Automatically move processed emails to archive folder
	ArchiveFolder string `yaml:"archive_folder"`      // Folder to archive emails to (default: "Eraser")
}

// Pipeline holds settings for the automation pipeline
type Pipeline struct {
	// BrowserHeadless is a pointer so an explicit false survives loading (a
	// plain bool was forced back to true). Read it via Headless().
	BrowserHeadless   *bool `yaml:"browser_headless,omitempty"`
	BrowserTimeoutSec int   `yaml:"browser_timeout_sec"` // Browser operation timeout
}

// Headless returns the effective headless setting, defaulting to true when
// BrowserHeadless was never set in the config.
func (p Pipeline) Headless() bool {
	if p.BrowserHeadless == nil {
		return true
	}
	return *p.BrowserHeadless
}

type Profile struct {
	FirstName string `yaml:"first_name"`
	// MiddleName: some brokers (background-check, financial-b2b) match on
	// full legal name.
	MiddleName string `yaml:"middle_name,omitempty"`
	LastName   string `yaml:"last_name"`
	Email      string `yaml:"email"`
	// AdditionalEmails: older addresses a broker may have indexed you under.
	AdditionalEmails []string `yaml:"additional_emails,omitempty"`
	// NameVariants covers other spellings brokers may have indexed you under -
	// e.g. a diacritic-free version of your name ("Maris" for "Māris"), a
	// maiden name, or a nickname you've used to sign up for things.
	NameVariants []string `yaml:"name_variants,omitempty"`
	// PreviousAddresses: partial ones still help, since matching keys off
	// street/city/postal code.
	PreviousAddresses []string `yaml:"previous_addresses,omitempty"`
	Address           string   `yaml:"address,omitempty"`
	City              string   `yaml:"city,omitempty"`
	State             string   `yaml:"state,omitempty"`
	ZipCode           string   `yaml:"zip_code,omitempty"`
	Country           string   `yaml:"country,omitempty"`
	Phone             string   `yaml:"phone,omitempty"`
	// AdditionalPhones covers other numbers you've used to sign up for
	// things (an old number, a work line) that a broker might have on file
	// instead of your current one.
	AdditionalPhones []string `yaml:"additional_phones,omitempty"`
	DateOfBirth      string   `yaml:"date_of_birth,omitempty"`
}

func (p Profile) FullName() string {
	if p.MiddleName == "" {
		return p.FirstName + " " + p.LastName
	}
	return p.FirstName + " " + p.MiddleName + " " + p.LastName
}

// ExtraDisclosed names, without their values, the details a full removal
// letter gives a broker beyond what a check gave it: what moving a broker from
// the check to removal discloses.
func (p Profile) ExtraDisclosed() []string {
	var out []string
	if p.Address != "" || p.City != "" || p.State != "" || p.ZipCode != "" {
		out = append(out, "your address")
	}
	if len(p.PreviousAddresses) > 0 {
		out = append(out, "your previous addresses")
	}
	if p.Phone != "" || len(p.AdditionalPhones) > 0 {
		out = append(out, "your phone number")
	}
	if p.DateOfBirth != "" {
		out = append(out, "your date of birth")
	}
	if len(p.AdditionalEmails) > 0 {
		out = append(out, "your other email addresses")
	}
	return out
}

// Minimal is the profile a check (a request asking a broker whether it holds
// anything about you) is rendered with: your name, the other names you go by,
// and the email address the broker should answer. Address, phone, date of
// birth, other emails and past addresses are left out, so no template, built
// in or custom, can put them in a check.
func (p Profile) Minimal() Profile {
	return Profile{
		FirstName:    p.FirstName,
		MiddleName:   p.MiddleName,
		LastName:     p.LastName,
		Email:        p.Email,
		NameVariants: append([]string(nil), p.NameVariants...),
	}
}

type EmailConfig struct {
	From string     `yaml:"from"`
	SMTP SMTPConfig `yaml:"smtp,omitempty"`
}

// Configured reports whether a sending account is set up at all.
func (e EmailConfig) Configured() bool {
	return e.SMTP.Host != ""
}

type Email = EmailConfig

type SMTPConfig struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	Username string `yaml:"username"`
	Password string `yaml:"password"` // with auth: oauth2, the refresh token
	// Auth is "oauth2" for providers that refuse passwords (Outlook.com); the
	// refresh token then lives in Password and ClientID names the OAuth app.
	Auth     string `yaml:"auth,omitempty"`
	ClientID string `yaml:"client_id,omitempty"`
	// UseTLS defaults to true; the mode follows the port (465 implicit TLS,
	// anything else STARTTLS). false is only for an unauthenticated local
	// relay. Read it via TLS().
	UseTLS *bool `yaml:"use_tls,omitempty"`
}

// TLS returns the effective use_tls, true unless explicitly turned off.
func (s SMTPConfig) TLS() bool {
	return s.UseTLS == nil || *s.UseTLS
}

type Options struct {
	Template string `yaml:"template"`
	// CustomTemplate is the body of the user-written "custom" template
	// (Go text/template, same fields as the built-ins). An optional first
	// line "Subject: ..." sets the subject. Used when Template is "custom".
	CustomTemplate string `yaml:"custom_template,omitempty"`
	// SendMode:
	//   "" / "smtp" - Delistd sends over the configured SMTP account.
	//   "manual"    - Delistd renders the emails for you to send yourself and
	//                 record with `delistd mark-sent` / "Mark sent". No email:
	//                 block needed; for users who won't share mailbox credentials.
	SendMode    string `yaml:"send_mode,omitempty"`
	DryRun      bool   `yaml:"dry_run,omitempty"`
	RateLimitMs int    `yaml:"rate_limit_ms"`
	// DailySendLimit caps sends per rolling 24h to stay under provider limits
	// (Gmail ~500/day). 0 = 450. Bypass with --ignore-daily-limit.
	DailySendLimit int `yaml:"daily_send_limit,omitempty"`
	// BrokerList: "" / "full" (~720 entries, default) or "verified"
	// (data/brokers-verified.yaml). Overridden by `send --list`; ignored when
	// BrokerFile or --brokers is set.
	BrokerList string `yaml:"broker_list,omitempty"`
	// BrokerFile points the send-family commands at your own broker list,
	// the config equivalent of the global --brokers flag (which still wins).
	// Takes precedence over BrokerList.
	BrokerFile      string   `yaml:"broker_file,omitempty"`
	Regions         []string `yaml:"regions,omitempty"`
	ExcludedBrokers []string `yaml:"excluded_brokers,omitempty"`
	// ExcludedCategories skips brokers by category (case-insensitive), e.g.
	// "requires-id" for brokers that demand an ID document.
	ExcludedCategories []string `yaml:"excluded_categories,omitempty"`
	// Flow is "" / "remove_all" (every broker gets a removal request, as it
	// always has) or "check_first" (brokers go through the check step first,
	// which the Pipeline shows as Step 1). Read it via CheckFirst().
	Flow string `yaml:"flow,omitempty"`
	// CheckSilenceDays is how long a check may go unanswered before the
	// Pipeline shows it as "No reply". 0 = 30.
	CheckSilenceDays int `yaml:"check_silence_days,omitempty"`
	// CustomTemplateLaw names the law the "custom" template invokes ("popia",
	// "gdpr" or "ccpa"), so the evidence report cites the right one. Empty
	// keeps the generic wording.
	CustomTemplateLaw string `yaml:"custom_template_law,omitempty"`
	// RecheckDays is how long after a check's outcome it is checked again:
	// not_found (a site search found nothing, default 90) and no_data (the
	// broker said it holds nothing, default 180). 0 = the default.
	RecheckDays RecheckDays `yaml:"recheck_days,omitempty"`
	// CheckReminder is "once" (the default: one reminder for a check that has
	// gone unanswered past check_silence_days, then it waits for you) or
	// "never".
	CheckReminder string `yaml:"check_reminder,omitempty"`
	// UnverifiableBrokers is what flow: check_first does with brokers no check
	// covers (outside your country's scope, not a people-search site): "hold"
	// (the default: they get nothing until you name them), "minimal" (a
	// removal request with your name and email only) or "full" (the full
	// removal letter, as remove_all sends).
	UnverifiableBrokers string `yaml:"unverifiable_brokers,omitempty"`
	// AutoAdvance lets a scheduled run send removal requests to brokers that
	// are Ready for removal. Off by default: you approve them with advance.
	AutoAdvance bool `yaml:"auto_advance,omitempty"`
	// LoginIdleMinutes logs the web UI out of encrypted profiles after this
	// long without use. 0 = 30.
	LoginIdleMinutes int `yaml:"login_idle_minutes,omitempty"`
	// CheckPlusAddress sends each check letter with a reply address tagged
	// with the broker (you+<broker-id>@example.com) as its Reply-To and in its
	// "please reply to" line, so a broker that later spreads the address can
	// be told apart. Your plain address stays in the letter for lookup.
	CheckPlusAddress bool `yaml:"check_plus_address,omitempty"`
	// WeeklySummary: once a week the unattended run (delistd auto, or the
	// web app's in-app automation) emails you, from your own mail account to
	// itself, what is waiting on you. Counts only: no broker is named.
	WeeklySummary bool `yaml:"weekly_summary,omitempty"`
}

var plusTagChars = regexp.MustCompile(`[^a-z0-9-]+`)

// CheckReplyTo is the reply address a check to brokerID asks for: email
// tagged with the broker ID when options.check_plus_address is on, else "".
func (o Options) CheckReplyTo(email, brokerID string) string {
	if !o.CheckPlusAddress {
		return ""
	}
	return PlusAddress(email, brokerID)
}

// PlusAddress tags email's local part with tag (local+tag@domain). An
// existing tag is replaced. It returns "" for an address it can't tag.
func PlusAddress(email, tag string) string {
	local, domain, ok := strings.Cut(strings.TrimSpace(email), "@")
	tag = strings.Trim(plusTagChars.ReplaceAllString(strings.ToLower(tag), "-"), "-")
	if !ok || local == "" || domain == "" || tag == "" || strings.ContainsAny(email, " <>\r\n") {
		return ""
	}
	if len(tag) > 40 {
		tag = tag[:40]
	}
	local, _, _ = strings.Cut(local, "+")
	return local + "+" + tag + "@" + domain
}

// DefaultLoginIdleMinutes is options.login_idle_minutes when unset.
const DefaultLoginIdleMinutes = 30

// LoginIdle is how long the web UI stays logged in to an encrypted profile
// without use.
func (o Options) LoginIdle() time.Duration {
	m := o.LoginIdleMinutes
	if m <= 0 {
		m = DefaultLoginIdleMinutes
	}
	return time.Duration(m) * time.Minute
}

// RecheckDays is options.recheck_days.
type RecheckDays struct {
	NotFound int `yaml:"not_found,omitempty"`
	NoData   int `yaml:"no_data,omitempty"`
}

// Defaults for options.recheck_days.
const (
	DefaultRecheckNotFoundDays = 90
	DefaultRecheckNoDataDays   = 180
)

// The values of options.unverifiable_brokers.
const (
	UnverifiableHold    = "hold"
	UnverifiableMinimal = "minimal"
	UnverifiableFull    = "full"
)

// Unverifiable is options.unverifiable_brokers, defaulted to hold.
func (o Options) Unverifiable() string {
	if v := strings.ToLower(strings.TrimSpace(o.UnverifiableBrokers)); v != "" {
		return v
	}
	return UnverifiableHold
}

// CheckReminderOn reports whether an unanswered check gets one reminder.
func (o Options) CheckReminderOn() bool {
	return !strings.EqualFold(strings.TrimSpace(o.CheckReminder), "never")
}

// RecheckNotFoundDays is recheck_days.not_found with its default applied.
func (o Options) RecheckNotFoundDays() int {
	if o.RecheckDays.NotFound > 0 {
		return o.RecheckDays.NotFound
	}
	return DefaultRecheckNotFoundDays
}

// RecheckNoDataDays is recheck_days.no_data with its default applied.
func (o Options) RecheckNoDataDays() int {
	if o.RecheckDays.NoData > 0 {
		return o.RecheckDays.NoData
	}
	return DefaultRecheckNoDataDays
}

// The values of Options.Flow.
const (
	FlowRemoveAll  = "remove_all"
	FlowCheckFirst = "check_first"
)

// CheckFirst reports whether brokers go through the check step before removal.
func (o Options) CheckFirst() bool {
	return strings.EqualFold(strings.TrimSpace(o.Flow), FlowCheckFirst)
}

// validateFlowOptions rejects values that would otherwise be silently ignored,
// such as a misspelt flow that leaves the check step switched off.
func (o Options) validateFlowOptions() error {
	switch strings.ToLower(strings.TrimSpace(o.Flow)) {
	case "", FlowRemoveAll, FlowCheckFirst:
	default:
		return fmt.Errorf("options.flow must be %q or %q, not %q", FlowRemoveAll, FlowCheckFirst, o.Flow)
	}
	if o.CheckSilenceDays < 0 || o.CheckSilenceDays > 3650 {
		return fmt.Errorf("options.check_silence_days must be between 0 and 3650, not %d", o.CheckSilenceDays)
	}
	switch strings.ToLower(strings.TrimSpace(o.CustomTemplateLaw)) {
	case "", "popia", "gdpr", "ccpa":
	default:
		return fmt.Errorf("options.custom_template_law must be \"popia\", \"gdpr\" or \"ccpa\", not %q", o.CustomTemplateLaw)
	}
	for name, d := range map[string]int{"recheck_days.not_found": o.RecheckDays.NotFound, "recheck_days.no_data": o.RecheckDays.NoData} {
		if d < 0 || d > 3650 {
			return fmt.Errorf("options.%s must be between 0 and 3650, not %d", name, d)
		}
	}
	if o.LoginIdleMinutes < 0 || o.LoginIdleMinutes > 1440 {
		return fmt.Errorf("options.login_idle_minutes must be between 0 and 1440, not %d", o.LoginIdleMinutes)
	}
	switch strings.ToLower(strings.TrimSpace(o.CheckReminder)) {
	case "", "once", "never":
	default:
		return fmt.Errorf("options.check_reminder must be \"once\" or \"never\", not %q", o.CheckReminder)
	}
	switch o.Unverifiable() {
	case UnverifiableHold, UnverifiableMinimal, UnverifiableFull:
	default:
		return fmt.Errorf("options.unverifiable_brokers must be %q, %q or %q, not %q", UnverifiableHold, UnverifiableMinimal, UnverifiableFull, o.UnverifiableBrokers)
	}
	// The access-* letters only ask whether a broker holds anything. Sent as
	// the removal template they would be recorded as removal requests.
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(o.Template)), "access-") {
		return fmt.Errorf("options.template %q is a check letter, not a removal request; checks are sent with `delistd send --stage check`", o.Template)
	}
	return nil
}

func DefaultConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "config.yaml"
	}
	return filepath.Join(home, ".eraser", "config.yaml")
}

func Load(path string) (*Config, error) {
	if err := checkFilePermissions(path); err != nil {
		fmt.Fprintf(os.Stderr, "WARNING: %v\n", err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config file: %w", err)
	}
	// Encrypted profiles: open the ones unlocked in this process, set the
	// rest aside. Done first, so nothing below ever sees a locked profile.
	if err := cfg.openSealedProfiles(); err != nil {
		return nil, err
	}

	if cfg.Options.Template == "" {
		// Fork default is gdpr, not upstream's generic - see EU-NOTES.md.
		// Only fills in a genuinely missing field; an explicit template in
		// config.yaml (which every real user of this fork will have) wins.
		cfg.Options.Template = "gdpr"
	}
	if cfg.Options.RateLimitMs == 0 {
		cfg.Options.RateLimitMs = defaultRateLimitMs
	}
	if cfg.Options.DailySendLimit == 0 {
		cfg.Options.DailySendLimit = defaultDailySendLimit
	}
	if err := cfg.Options.validateFlowOptions(); err != nil {
		return nil, err
	}

	plaintext := false
	cfg.eachSecret(func(p *string) {
		if *p != "" && !isEncrypted(*p) {
			plaintext = true
			return
		}
		if strings.HasPrefix(*p, secretPrefixV2) {
			return // decrypted by Reveal, when the passphrase is available
		}
		plain, err := decryptSecret(*p)
		if err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: %v; re-enter it with `delistd init` or in Settings\n", err)
			plain = ""
		}
		*p = plain
	})
	migrateFrom1x(path, data, &cfg, plaintext)
	applyInboxDefaults(&cfg.Inbox)
	for i := range cfg.Profiles {
		if cfg.Profiles[i].Mail != nil && cfg.Profiles[i].Mail.Inbox != nil {
			applyInboxDefaults(cfg.Profiles[i].Mail.Inbox)
		}
	}

	if cfg.Pipeline.BrowserTimeoutSec == 0 {
		cfg.Pipeline.BrowserTimeoutSec = 30
	}
	// BrowserHeadless is intentionally left as-is here (nil if unset) -
	// see Pipeline.Headless(), which applies the true default without
	// clobbering an explicit false.

	return &cfg, nil
}

// maskPasswords blanks every non-empty password: value in a config document, so
// the 1.x backup never keeps a password in plain text. A document without any
// comes back byte for byte; one it can't parse yields nothing rather than risk
// keeping a password.
func maskPasswords(doc []byte) []byte {
	var root yaml.Node
	if err := yaml.Unmarshal(doc, &root); err != nil {
		return nil
	}
	masked := 0
	var walk func(n *yaml.Node)
	walk = func(n *yaml.Node) {
		if n.Kind == yaml.MappingNode {
			for i := 0; i+1 < len(n.Content); i += 2 {
				if v := n.Content[i+1]; n.Content[i].Value == "password" && v.Kind == yaml.ScalarNode && v.Value != "" {
					v.Value, v.Tag = "", "!!str"
					masked++
				}
			}
		}
		for _, c := range n.Content {
			walk(c)
		}
	}
	walk(&root)
	if masked == 0 {
		return doc
	}
	out, err := yaml.Marshal(&root)
	if err != nil {
		return nil
	}
	return out
}

// migrateFrom1x upgrades a 1.x config in memory and on disk: the pre-0.11
// top-level profile: block becomes profiles: [{id: default}], and free-text
// profile countries become ISO alpha-2 codes. Before the first rewrite the
// original file is kept as <path>.1x.bak. A country that doesn't resolve is
// left alone and warned about. email.provider needs no step: it is no longer
// read and drops out on the next save.
func migrateFrom1x(path string, orig []byte, cfg *Config, plaintextSecrets bool) {
	changed := plaintextSecrets
	var legacy struct {
		Profile Profile `yaml:"profile"`
	}
	if len(cfg.Profiles) == 0 && yaml.Unmarshal(orig, &legacy) == nil && !reflect.ValueOf(legacy.Profile).IsZero() {
		cfg.Profiles, changed = []NamedProfile{{ID: DefaultProfileID, Profile: legacy.Profile}}, true
	}
	for i := range cfg.Profiles {
		p := &cfg.Profiles[i]
		if p.Country == "" {
			continue
		}
		code, ok := country.Code(p.Country)
		if !ok {
			fmt.Fprintf(os.Stderr, "WARNING: profile %q: country %q isn't a known country; fix it with `delistd profile edit` (country-scoped brokers aren't filtered until then)\n", p.ID, p.Country)
			continue
		}
		if code != p.Country {
			p.Country, changed = code, true
		}
	}
	if !changed {
		return
	}
	bak := path + ".1x.bak"
	if _, err := os.Stat(bak); err != nil {
		masked := maskPasswords(orig)
		if masked == nil {
			fmt.Fprintf(os.Stderr, "WARNING: could not back up config before migrating it from 1.x; leaving it unchanged\n")
			return
		}
		if err := os.WriteFile(bak, masked, 0600); err != nil {
			fmt.Fprintf(os.Stderr, "WARNING: could not back up config before migrating it from 1.x: %v\n", err)
			return
		}
	}
	if err := Save(path, cfg); err != nil {
		fmt.Fprintf(os.Stderr, "WARNING: could not save the migrated config: %v\n", err)
		return
	}
	fmt.Fprintf(os.Stderr, "Upgraded %s from 1.x (country codes, encrypted passwords). The original is kept as %s with passwords blanked.\n", filepath.Base(path), filepath.Base(bak))
}

// applyInboxDefaults fills Folder/ArchiveFolder and, for known providers,
// Server/Port. Shared by the top-level inbox and per-profile overrides.
func applyInboxDefaults(inbox *InboxConfig) {
	if inbox.Folder == "" {
		inbox.Folder = "INBOX"
	}
	if inbox.ArchiveFolder == "" {
		inbox.ArchiveFolder = "Eraser"
	}
	if inbox.Server != "" {
		return
	}
	if p, ok := ProviderByID(inbox.Provider); ok && p.IMAPHost != "" {
		inbox.Server, inbox.Port = p.IMAPHost, p.IMAPPort
	} else if inbox.Provider == "outlook" { // pre-preset configs; Microsoft has since dropped basic auth
		inbox.Server, inbox.Port = "outlook.office365.com", 993
	}
}

// ApplyInboxDefaults is applyInboxDefaults for configs edited at runtime
// (Load's defaults only run at startup).
func ApplyInboxDefaults(inbox *InboxConfig) { applyInboxDefaults(inbox) }

func Save(path string, cfg *Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}

	out := cfg.cloneForSecrets() // cfg may be the live config others read
	// A new password is encrypted with the passphrase this process holds. If
	// that no longer opens the others (changed elsewhere since), saving would
	// leave them under two passphrases, and neither would then open them all.
	newPlain := false
	out.eachSecret(func(p *string) { newPlain = newPlain || (*p != "" && !isEncrypted(*p)) })
	if out.PassphraseProtected && newPlain && !out.HeldPassphraseFits() {
		SetPassphrase("")
		return fmt.Errorf("failed to protect passwords: %w", errStalePassphrase)
	}
	if err := out.secretFields(func(p *string) error {
		if out.PassphraseProtected && *p != "" && !isEncrypted(*p) {
			pass, err := passphrase()
			if err != nil {
				return err
			}
			*p = encryptV2(*p, pass)
			return nil
		}
		*p = encryptSecret(*p)
		return nil
	}); err != nil {
		return fmt.Errorf("failed to protect passwords: %w", err)
	}
	// After the passwords: a sealed profile's mail passwords go into its
	// ciphertext already encrypted.
	if err := out.sealProfiles(); err != nil {
		return fmt.Errorf("failed to protect encrypted profiles: %w", err)
	}
	data, err := yaml.Marshal(out)
	if err != nil {
		return fmt.Errorf("failed to serialize config: %w", err)
	}
	return os.WriteFile(path, data, 0600)
}

func (c *Config) Validate() error {
	profiles := c.GetProfiles()
	seen := make(map[string]bool, len(profiles))
	manual := c.IsManualSend()
	for _, np := range profiles {
		if np.ID == "" {
			return fmt.Errorf("profiles: every profile needs an id")
		}
		key := strings.ToLower(np.ID)
		if seen[key] {
			return fmt.Errorf("profiles: duplicate profile id %q", np.ID)
		}
		seen[key] = true
		if np.FirstName == "" || np.LastName == "" {
			return fmt.Errorf("profile %q: first_name and last_name are required", np.ID)
		}
		if np.Email == "" {
			return fmt.Errorf("profile %q: email is required", np.ID)
		}
		if !manual && np.Mail != nil && np.Mail.Email != nil {
			if err := validateEmailConfig(*np.Mail.Email); err != nil {
				return fmt.Errorf("profile %q: mail.email: %w", np.ID, err)
			}
		}
	}

	// Manual mode sends nothing itself, so it needs no email configuration.
	if manual {
		return nil
	}

	return validateEmailConfig(c.Email)
}

func validateEmailConfig(e EmailConfig) error {
	if !e.Configured() {
		return fmt.Errorf("email.smtp: host is required (or set options.send_mode: manual)")
	}
	if e.From == "" {
		return fmt.Errorf("email: from address is required")
	}
	if e.SMTP.Port == 0 {
		return fmt.Errorf("email.smtp: port is required")
	}
	if e.SMTP.Auth != "" && e.SMTP.Auth != AuthOAuth2 {
		return fmt.Errorf("email.smtp: unknown auth %q (use oauth2 or leave empty)", e.SMTP.Auth)
	}
	if e.SMTP.Auth == AuthOAuth2 {
		if OAuthClientID(e.SMTP.ClientID) == "" {
			return fmt.Errorf("email.smtp: client_id is required with auth: oauth2")
		}
		if e.SMTP.Password == "" {
			return fmt.Errorf("email.smtp: not signed in yet: run `delistd oauth login`")
		}
	}
	if !e.SMTP.TLS() && e.SMTP.Username != "" {
		return fmt.Errorf("email.smtp: use_tls: false can't be combined with a username (passwords are never sent unencrypted)")
	}
	return nil
}

// IsManualSend reports whether the user opted out of automated sending -
// Delistd renders the emails but never transmits them.
func (c *Config) IsManualSend() bool {
	return strings.EqualFold(c.Options.SendMode, "manual")
}

// ValidateInbox validates inbox configuration (only called when inbox monitoring is used)
func (c *Config) ValidateInbox() error {
	return validateInboxConfig(c.Inbox)
}

func validateInboxConfig(inbox InboxConfig) error {
	if !inbox.Enabled {
		return fmt.Errorf("inbox: monitoring is not enabled in config")
	}
	if inbox.Email == "" {
		return fmt.Errorf("inbox: email address is required")
	}
	if inbox.Password == "" {
		if inbox.Auth == AuthOAuth2 {
			return fmt.Errorf("inbox: not signed in yet: run `delistd oauth login`")
		}
		return fmt.Errorf("inbox: password (app password) is required")
	}
	if inbox.Auth != "" && inbox.Auth != AuthOAuth2 {
		return fmt.Errorf("inbox: unknown auth %q (use oauth2 or leave empty)", inbox.Auth)
	}
	if inbox.Auth == AuthOAuth2 && OAuthClientID(inbox.ClientID) == "" {
		return fmt.Errorf("inbox: client_id is required with auth: oauth2")
	}
	if inbox.Server == "" {
		if inbox.Provider != "" {
			return fmt.Errorf("inbox: unknown provider %q - set server and port, or use one of: %s", inbox.Provider, strings.Join(providerIDsWithIMAP(), ", "))
		}
		return fmt.Errorf("inbox: server is required (or a provider preset: %s)", strings.Join(providerIDsWithIMAP(), ", "))
	}
	if inbox.Port == 0 {
		return fmt.Errorf("inbox: IMAP port is required")
	}
	return nil
}
