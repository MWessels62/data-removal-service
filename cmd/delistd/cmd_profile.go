package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/drumandbytes/delistd/internal/config"
	"github.com/drumandbytes/delistd/internal/history"
	"github.com/spf13/cobra"
)

func profileCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "profile",
		Short: "Manage multiple profiles (e.g. separate household members)",
		Long: `Most installs only ever need one profile - the one set up by 'delistd init'.
Use these subcommands only if you want to send removal requests for more
than one identity (e.g. a spouse or family member) from this same install,
sharing one config file, broker database, and inbox.`,
	}

	cmd.AddCommand(profileListCmd())
	cmd.AddCommand(profileAddCmd())
	cmd.AddCommand(profileEditCmd())
	cmd.AddCommand(profileRemoveCmd())
	cmd.AddCommand(profileSealCmd())
	cmd.AddCommand(profileUnsealCmd())
	cmd.AddCommand(profileRememberCmd())
	cmd.AddCommand(profileForgetCmd())

	return cmd
}

func profileListCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List configured profiles",
		RunE: func(cmd *cobra.Command, args []string) error {
			return runProfileList()
		},
	}
}

func profileAddCmd() *cobra.Command {
	var seal bool
	cmd := &cobra.Command{
		Use:   "add",
		Short: "Add a new named profile",
		Long: `Interactively add a new named profile to the config file, so you can send
removal requests, check status, etc. for a second identity via --profile <id>.

With --seal the profile is encrypted with a passphrase of its own before
anything is written: its details never reach the disk in plain text. Commands
that name it with --profile ask for the passphrase; in the web UI you log in.`,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runProfileAdd(seal)
		},
	}
	cmd.Flags().BoolVar(&seal, "seal", false, "encrypt the profile with its own passphrase")
	return cmd
}

func profileSealCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "seal <id>",
		Short: "Encrypt a profile's details with a passphrase of its own",
		Long: `Encrypts the profile's details in the config file (AES-256-GCM, with a key
from the passphrase and this machine). From then on commands that name it ask
for the passphrase, the web UI asks you to log in to it, and scheduled runs
skip it. Plain-text copies made before (backups of config.yaml) aren't touched.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runProfileSeal(args[0])
		},
	}
}

func profileRememberCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "remember <id>",
		Short: "Keep an encrypted profile's key in your login keyring, so scheduled runs can use it",
		Long: `Stores the encrypted profile's key (not its passphrase) in your desktop
login keyring (GNOME Keyring or KWallet, the macOS Keychain, or the Windows
Credential Manager). Scheduled runs ('delistd auto', the OS schedule and the
web UI's automation) then open the profile for each cycle, so its checks,
reminders and removal requests go out unattended. The web UI still asks you
to log in. Anyone using your logged-in desktop session can read the keyring;
'delistd profile forget <id>' removes it.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runProfileRemember(args[0])
		},
	}
}

func profileForgetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "forget <id>",
		Short: "Remove an encrypted profile's key from your login keyring",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := config.ForgetProfile(args[0]); err != nil {
				return err
			}
			fmt.Printf("✅ Profile %q is no longer remembered; scheduled runs skip it while it's locked.\n", args[0])
			return nil
		},
	}
}

func profileUnsealCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "unseal <id>",
		Short: "Remove the encryption from a profile (its details are stored in plain text again)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runProfileUnseal(args[0])
		},
	}
}

func profileEditCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "edit <id>",
		Short: "Edit an existing profile's details",
		Long: `Interactively update a profile's name, email, and address fields. The
profile's ID itself can't be changed here - it's stored verbatim in
history.db, so changing it would orphan that profile's existing send
history.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runProfileEdit(args[0])
		},
	}
}

func profileRemoveCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "remove <id>",
		Aliases: []string{"rm", "delete"},
		Short:   "Remove a profile",
		Long: `Removes a profile from the config file. This does not delete its existing
send history - removal_requests rows stay in history.db tagged with the
now-orphaned profile ID, and become visible again if a profile with the
same ID is re-added. You can't remove the only configured profile.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runProfileRemove(args[0])
		},
	}
}

func runProfileList() error {
	cfg, err := config.Load(resolveConfigPath())
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	profiles := cfg.GetProfiles()

	fmt.Println("👤 Configured Profiles")
	fmt.Println("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	for _, p := range profiles {
		fmt.Printf("\n%s\n", p.ID)
		fmt.Printf("  %s <%s>\n", p.FullName(), p.Email)
	}
	for _, id := range cfg.LockedProfileIDs() {
		fmt.Printf("\n%s\n  🔒 encrypted and locked: name it with --profile %s to enter its passphrase\n", id, id)
	}
	fmt.Println()

	if len(profiles) == 1 {
		fmt.Println("Only one profile configured - --profile can be omitted anywhere.")
	} else {
		fmt.Println("Use --profile <id> on send/status/monitor/pipeline/fill/confirm/mark-bounced to select one.")
	}

	return nil
}

func runProfileAdd(seal bool) error {
	reader := bufio.NewReader(os.Stdin)
	configPath := resolveConfigPath()

	cfg, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("failed to load config (run 'delistd init' first): %w", err)
	}

	existingProfiles := cfg.GetProfiles()

	fmt.Println("➕ Add Profile")
	fmt.Println("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	fmt.Println()

	rawID := strings.TrimSpace(prompt(reader, "Profile ID (short, unique, e.g. 'spouse', 'kid1'): "))
	if rawID == "" {
		return fmt.Errorf("profile ID is required")
	}
	// same charset rule as web-generated IDs (non-ASCII breaks the profile cookie)
	id := config.SlugifyID(rawID)
	for _, p := range existingProfiles {
		if strings.EqualFold(p.ID, id) {
			return fmt.Errorf("profile %q already exists", id)
		}
	}

	np := config.NamedProfile{ID: id}
	np.FirstName = prompt(reader, "First name: ")
	np.MiddleName = prompt(reader, "Middle name (optional): ")
	np.LastName = prompt(reader, "Last name: ")
	np.Email = prompt(reader, "Email address: ")
	np.Address = prompt(reader, "Street address (optional): ")
	np.City = prompt(reader, "City (optional): ")
	np.State = prompt(reader, "State/Province (optional): ")
	np.ZipCode = prompt(reader, "ZIP/Postal code (optional): ")
	np.Country = promptCountry(reader, "Country (optional)", "")
	np.Phone = prompt(reader, "Phone number (optional): ")
	np.DateOfBirth = prompt(reader, "Date of birth, YYYY-MM-DD (optional): ")
	np.Mail = promptMailOverride(reader, nil)

	cfg.Profiles = append(existingProfiles, np)
	if seal {
		// Sealed before the first save, so the details never reach the disk unencrypted.
		pass, err := askNewProfilePassphrase(id)
		if err != nil {
			return err
		}
		if err := cfg.SealProfile(id, pass); err != nil {
			return err
		}
	}

	if err := config.Save(configPath, cfg); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	fmt.Println()
	if seal {
		fmt.Printf("✅ Added profile %q, encrypted 🔒\n", id)
		fmt.Println(sealedHeadsUp)
	} else {
		fmt.Printf("✅ Added profile %q\n", id)
	}
	fmt.Printf("Use it with: delistd send --profile %s\n", id)

	return nil
}

func runProfileEdit(id string) error {
	reader := bufio.NewReader(os.Stdin)
	configPath := resolveConfigPath()

	cfg, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	if err := unlockIfLocked(cfg, id); err != nil {
		return err
	}
	existing, err := cfg.GetProfile(id)
	if err != nil {
		return err
	}

	fmt.Printf("✏️  Edit Profile %q\n", existing.ID)
	fmt.Println("━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━━")
	fmt.Println("Press Enter on any question to keep its current value, shown in [brackets].")
	fmt.Println()

	updated := existing
	updated.FirstName = promptWithDefault(reader, "First name", existing.FirstName)
	updated.MiddleName = promptWithDefault(reader, "Middle name (optional)", existing.MiddleName)
	updated.LastName = promptWithDefault(reader, "Last name", existing.LastName)
	updated.Email = promptWithDefault(reader, "Email address", existing.Email)
	updated.Address = promptWithDefault(reader, "Street address (optional)", existing.Address)
	updated.City = promptWithDefault(reader, "City (optional)", existing.City)
	updated.State = promptWithDefault(reader, "State/Province (optional)", existing.State)
	updated.ZipCode = promptWithDefault(reader, "ZIP/Postal code (optional)", existing.ZipCode)
	updated.Country = promptCountry(reader, "Country (optional)", existing.Country)
	updated.Phone = promptWithDefault(reader, "Phone number (optional)", existing.Phone)
	updated.Mail = promptMailOverride(reader, existing.Mail)

	profiles := append([]config.NamedProfile(nil), cfg.GetProfiles()...)
	for i, p := range profiles {
		if strings.EqualFold(p.ID, existing.ID) {
			profiles[i] = updated
		}
	}
	cfg.Profiles = profiles

	if err := config.Save(configPath, cfg); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	fmt.Println()
	fmt.Printf("✅ Updated profile %q\n", existing.ID)

	return nil
}

func runProfileRemove(id string) error {
	reader := bufio.NewReader(os.Stdin)
	configPath := resolveConfigPath()

	cfg, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}

	if cfg.IsLocked(id) {
		// Removing a locked profile needs no passphrase: it is how you get rid
		// of one whose passphrase is lost.
		answer := prompt(reader, fmt.Sprintf("Remove the encrypted profile %q? Its details are deleted for good (its send history stays in history.db). Type the profile ID to confirm: ", id))
		if !strings.EqualFold(strings.TrimSpace(answer), id) {
			fmt.Println("Cancelled.")
			return nil
		}
		cfg.RemoveLockedProfile(id)
		if err := config.Save(configPath, cfg); err != nil {
			return fmt.Errorf("failed to save config: %w", err)
		}
		fmt.Printf("✅ Removed profile %q\n", id)
		return nil
	}

	profiles := cfg.GetProfiles()
	if len(profiles) <= 1 {
		return fmt.Errorf("can't remove the only configured profile")
	}

	existing, err := cfg.GetProfile(id)
	if err != nil {
		return err
	}

	answer := prompt(reader, fmt.Sprintf(
		"Remove profile %q (%s <%s>)? This does not delete its existing send history - just the profile itself. Type 'yes' to confirm: ",
		existing.ID, existing.FullName(), existing.Email,
	))
	if strings.ToLower(strings.TrimSpace(answer)) != "yes" {
		fmt.Println("Cancelled.")
		return nil
	}

	remaining := make([]config.NamedProfile, 0, len(profiles)-1)
	for _, p := range profiles {
		if !strings.EqualFold(p.ID, existing.ID) {
			remaining = append(remaining, p)
		}
	}
	cfg.Profiles = remaining

	if err := config.Save(configPath, cfg); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}

	fmt.Printf("✅ Removed profile %q\n", existing.ID)

	return nil
}

// promptMailOverride optionally sets a dedicated account (SMTP + IMAP, any
// provider preset) for one profile. nil = share the top-level blocks.
func promptMailOverride(reader *bufio.Reader, existing *config.MailConfig) *config.MailConfig {
	fmt.Println()
	existingAddr := ""
	if existing != nil && existing.Email != nil {
		existingAddr = existing.Email.From
	}

	if existingAddr != "" {
		answer := strings.ToLower(strings.TrimSpace(prompt(reader, fmt.Sprintf(
			"This profile has its own email account (%s). Keep it? Enter to keep, 'change' to replace it, or 'remove' to go back to the shared account: ", existingAddr))))
		switch answer {
		case "", "keep":
			return existing
		case "remove":
			return nil
		}
		// Anything else (including "change") falls through to re-entering it below.
	} else {
		answer := strings.ToLower(strings.TrimSpace(prompt(reader,
			"Use a separate email account for this profile's sends and reply monitoring, instead of the shared one? (y/N): ")))
		if !strings.HasPrefix(answer, "y") {
			return nil
		}
	}

	var prev config.EmailConfig
	if existing != nil && existing.Email != nil {
		prev = *existing.Email
	}
	e, inbox := promptMailAccount(reader, "", prev)
	// SES and IMAP-less custom accounts are send-only: replies stay on the shared inbox.
	return &config.MailConfig{Email: &e, Inbox: inbox}
}

func runProfileSeal(id string) error {
	configPath := resolveConfigPath()
	cfg, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}
	if cfg.IsLocked(id) {
		return fmt.Errorf("profile %q is already encrypted", id)
	}
	if _, err := cfg.GetProfile(id); err != nil {
		return err
	}
	if cfg.IsSealed(id) {
		return fmt.Errorf("profile %q is already encrypted", id)
	}
	pass, err := askNewProfilePassphrase(id)
	if err != nil {
		return err
	}
	if err := cfg.SealProfile(id, pass); err != nil {
		return err
	}
	if err := config.Save(configPath, cfg); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}
	fmt.Printf("✅ Profile %q is encrypted 🔒\n", id)
	if n, err := sealStoredReplies(id); err != nil {
		fmt.Printf("⚠️  Its stored replies are still in plain text: %v\n", err)
	} else if n > 0 {
		fmt.Printf("   %d stored repl(ies) encrypted too.\n", n)
	}
	fmt.Println(sealedHeadsUp)
	fmt.Println("Copies of config.yaml made before now (backups) still hold the details in plain text; delete them if you don't need them.")
	return nil
}

func runProfileUnseal(id string) error {
	reader := bufio.NewReader(os.Stdin)
	configPath := resolveConfigPath()
	cfg, err := config.Load(configPath)
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}
	if err := unlockIfLocked(cfg, id); err != nil {
		return err
	}
	if !cfg.IsSealed(id) {
		return fmt.Errorf("profile %q isn't encrypted", id)
	}
	answer := prompt(reader, fmt.Sprintf("Store profile %q's details in plain text again? Type 'yes' to confirm: ", id))
	if strings.ToLower(strings.TrimSpace(answer)) != "yes" {
		fmt.Println("Cancelled.")
		return nil
	}
	// Its stored replies are decrypted first, while the key is still here.
	store, err := openHistoryStore(history.DBPathFor(configPath))
	if err != nil {
		return fmt.Errorf("failed to open history: %w", err)
	}
	_, err = store.UnsealRepliesFor(id)
	_ = store.Close()
	if err != nil {
		return fmt.Errorf("failed to decrypt its stored replies (nothing changed): %w", err)
	}
	if err := cfg.UnsealProfile(id); err != nil {
		return err
	}
	if err := config.Save(configPath, cfg); err != nil {
		return fmt.Errorf("failed to save config: %w", err)
	}
	fmt.Printf("✅ Profile %q is no longer encrypted\n", id)
	return nil
}

// sealStoredReplies encrypts the profile's replies already in history.db.
func sealStoredReplies(id string) (int, error) {
	store, err := openHistoryStore(history.DBPathFor(resolveConfigPath()))
	if err != nil {
		return 0, err
	}
	defer func() { _ = store.Close() }()
	return store.SealRepliesFor(id)
}

func runProfileRemember(id string) error {
	cfg, err := config.Load(resolveConfigPath())
	if err != nil {
		return fmt.Errorf("failed to load config: %w", err)
	}
	if err := unlockIfLocked(cfg, id); err != nil {
		return err
	}
	if err := cfg.RememberProfile(id); err != nil {
		return err
	}
	fmt.Printf("✅ Profile %q is remembered in your login keyring: scheduled runs open it for each cycle.\n", id)
	fmt.Println("   Anyone using your logged-in desktop session can read it. Undo with: delistd profile forget " + id)
	return nil
}
