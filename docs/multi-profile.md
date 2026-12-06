# Multi-Profile Support

Lets one install send/track removal requests for more than one identity (e.g. a spouse or family member) sharing the same config file, broker database, and inbox, while keeping every profile's history, pipeline status, and background send jobs fully isolated from the others.

Most installs only ever need one profile - the one set up by `delistd init`. Everything below only matters once a second profile has been added via `delistd profile add`.

## Backward compatibility

This was designed so a single-profile install needs zero changes:

- **Config**: `config.Load` moves a legacy top-level `profile:` block (pre-0.11) into `profiles:` as `id: default` and rewrites the file once, keeping the original as `config.yaml.1x.bak`. `Config.GetProfiles()` returns one empty `default` profile before setup.
- **History**: a new `profile_id TEXT NOT NULL DEFAULT 'default'` column was added to `removal_requests`, `broker_responses`, and `pending_tasks` via `ALTER TABLE ... ADD COLUMN ... DEFAULT`, which auto-backfills every pre-existing row to `"default"` - no manual migration step. `internal/history/history_test.go`'s `TestMigrationBackfillsExistingRowsToDefaultProfile` verifies this directly by creating a legacy pre-migration table and confirming old rows survive.

## Config model (`internal/config/config.go`)

```yaml
profiles:
  - id: default        # the primary profile, created by `delistd init` / web setup
    first_name: ...
  - id: spouse
    first_name: ...
```

- `NamedProfile` = `ID string` + inlined `Profile`
- `Config.GetProfiles() []NamedProfile` - the resolved list (see above)
- `Config.PrimaryProfile() NamedProfile` - the `default` entry, else the first; what `delistd init` edits
- `Config.GetProfile(id string) (NamedProfile, error)` - resolves one profile:
  - `id == ""` with exactly one configured profile → that profile
  - `id == ""` with more than one configured → error listing available IDs (this is what makes `--profile` "required if ambiguous")
  - non-empty `id` → case-insensitive match, or an error listing available IDs
- `Config.Validate()` iterates `GetProfiles()` and validates every one (unique case-insensitive IDs, required name/email fields)

## History scoping (`internal/history/history.go`)

Nearly every `Store` method takes a `profileID string` and filters by it. Two are deliberately **global** (no profile filter): `ClearBrokerResponses` and `GetAllBrokerResponses`. These operate on the one shared IMAP inbox that serves every profile together - a full-inbox rescan/reclassify isn't a per-profile view.

### Shared inbox

A shared mailbox carries replies for every profile's sent requests together. When processing an inbound reply, attribute it to whichever profile actually emailed that broker - not to whatever profile happens to be "active" in the CLI/web session doing the scan. That's what `Store.ResolveProfileForBroker(brokerID string) (string, error)` is for: it looks up the most recent `removal_requests` row for that broker across *all* profiles and returns its `profile_id` (falling back to `"default"` if the broker was never emailed by anyone). `inbox.RecordReply` (used by `Monitor.ScanAndStore` for the CLI monitor, the web scan/rescan and automated cycles) calls this per email before storing the classified response.

## Per-profile email accounts (`internal/config/config.go`)

By default every profile shares the top-level `email:` (SMTP, for sending)
and `inbox:` (IMAP, for monitoring replies) blocks. A profile can instead set
its own `mail:` block to send and get its replies monitored through a
dedicated account - e.g. so each household member's requests don't all pile
onto one address, lowering per-broker send limits and making it harder to
tell whose reply is whose ([#75](https://github.com/drumandbytes/delistd/issues/75)):

```yaml
profiles:
  - id: spouse
    first_name: ...
    mail:
      email:              # overrides the shared email: block for this profile's sends
        from: spouse@example.org
        smtp:
          host: smtp.fastmail.com
          port: 465
          username: spouse@example.org
          password: app-password
      inbox:               # overrides the shared inbox: block for this profile's replies
        enabled: true
        provider: fastmail # preset id fills server/port; or set server + port
        email: spouse@example.org
        password: app-password
```

Either field can be set independently - a profile can override just `email`
(send from its own account, still share the default inbox for replies) or
just `inbox`. Send-only providers (Amazon SES) get only `email`, so their
replies fall back to the shared inbox.

- `Config.EmailForProfile(p NamedProfile) EmailConfig` / `Config.InboxForProfile(p NamedProfile) InboxConfig` - resolve the effective config for one profile (its `mail.email`/`mail.inbox` override if set, otherwise the shared top-level block). Every send call site (CLI `send`, the web UI's send-one/send-all/resume-job paths) goes through `EmailForProfile` instead of reading `Config.Email` directly.
- `Config.ConfiguredInboxes() []InboxConfig` - every distinct enabled inbox across all profiles, deduplicated by email address. `delistd monitor` scans each one in turn (concurrently, only under `--watch`, since each watch blocks); the web UI's inbox scan/rescan/reclassify only cover the active profile's own inbox (`InboxForProfile`) per request - run `delistd monitor` for full multi-inbox coverage.
- `delistd profile add`/`profile edit` (CLI `promptMailAccount`) and the web UI's add/edit profile forms (`partials/mail-account.html`, `internal/web/mailform.go`) set/change/remove a profile's `mail` override with the same provider presets as setup (`config.Providers`).
- `Config.Validate()` validates a profile's `mail.email` override with the same rules as the shared `email:` block.

## CLI (`cmd/delistd/`)

- Global persistent `--profile <id>` flag, resolved via `resolveProfile(cfg)` → `cfg.GetProfile(profileFlag)`
- Threaded through: `send`, `status`, `monitor`, `pipeline`, `fill`, `confirm`, `mark-bounced`, `export`, `draft`, `mark-sent`
- `delistd profile list` - prints configured profiles
- `delistd profile add` - interactively appends a new `NamedProfile` to `config.Profiles`
- `delistd init`, when re-run on an existing config, preserves `existing.Profiles` (previously it silently dropped anything added via `profile add`); if a `"default"` entry exists among them, it's kept in sync with whatever `profile:` fields were just re-entered

## Web UI (`internal/web/`, `templates/layout.html`)

- Active profile is tracked via a plain (non-secret) cookie, `eraser_profile` - **not** the `SessionStore` in `internal/web/session.go`, which is purpose-built for the ephemeral setup-wizard flow only
- `Server.activeProfile(r *http.Request) config.NamedProfile` (in `server.go`) reads/validates the cookie against `config.GetProfiles()`, falling back to the first configured profile
- `POST /api/profile` (`handleAPISwitchProfile`, in `handlers_profile.go`) validates `profile_id`, sets the cookie, and redirects to a same-origin `redirect` form value
- `renderWithCSRF` injects `Profiles`/`ActiveProfile`/`CurrentPath` into every page's template data, so `layout.html`'s nav can render the switcher unconditionally without every handler wiring it manually
- The switcher itself is a `<select>` inside a small auto-submitting `<form>` (desktop nav + mobile nav), only rendered when `len(.Profiles) > 1`
- Background send jobs (`internal/web/job.go`) carry `ProfileID`; `JobManager.GetActive(profileID)` and `.Create(total, profileID)` are profile-scoped, so two profiles can have a send running concurrently without colliding on "job already active"

## Encrypted profiles (`internal/config/sealed.go`)

A profile can be encrypted with a passphrase of its own, so its details (name, emails, address, phone, date of birth, its `mail:` block) are never on disk in plain text. This is for keeping your real details apart from a test profile, or a household member's from yours.

- **Storage.** In `config.yaml` an encrypted profile is just `id:` plus `sealed: enc:p1:<base64(salt || nonce || ciphertext)>`.
  - The ciphertext is AES-256-GCM over the profile's YAML.
  - The key is PBKDF2-SHA256 (600,000 rounds) of the passphrase plus this machine's secret. That's the same derivation as passphrase-protected mail passwords, so a copied config can't be opened elsewhere even with the passphrase.
  - The profile ID is bound in as additional data, so a sealed value moved under another ID won't open.
  - The minimum passphrase length is 10 characters (`config.MinProfilePassphrase`). There is no recovery.
- **Unlocking.** `Config.UnlockProfile(id, pass)` keeps only the derived key (and its salt) in process memory, never the passphrase. Later `config.Load` calls in that process open the profile again. `config.LockProfile` / `LockAllProfiles` overwrite the key bytes and forget it.
- **Locked profiles are invisible.** `Load` moves a profile it can't open into the unexported `Config.locked`, outside `Config.Profiles`. So `GetProfiles`, sends, lists, validation, `auto` and the MCP server never see one.
  - `GetProfile(id)` returns a `*LockedError`.
  - `LockedProfileIDs()` lists them for the UI.
  - `Save` writes locked profiles back exactly as read, and re-encrypts every unlocked one (`NamedProfile.Sealed` non-empty) on every save, with a fresh nonce.
- **Anything that builds a fresh `Config`** to save over an existing one, instead of copying the loaded one, must call `cfg.CarryLocked(existing)`, or the save drops the locked profiles. `delistd init` and the first-run web setup do. The web handlers copy the loaded config, so they keep them automatically.
- **CLI.**
  - `delistd profile add --seal` encrypts before the first save.
  - `delistd profile seal <id>` / `unseal <id>` add or remove the encryption.
  - Naming a locked profile with `--profile` asks for its passphrase on the terminal (three tries, nothing echoed), and the key lasts for that run only.
  - `profile list` shows locked profiles with 🔒.
  - `profile remove <id>` removes a locked one without the passphrase, after you type its ID.
- **Web.**
  - **Log in** (`/login`) unlocks one in the server process and makes it the active profile.
  - **Log out** (`/logout`) wipes every key and reloads the config from disk, so the opened details leave memory.
  - The switcher lists locked profiles with 🔒; choosing one goes to the login page.
  - Add Profile has an "Encrypt this profile" option.
  - Login attempts are limited to 5 a minute.
  - With only locked profiles, every page goes to the login page instead of first-run setup.
- **Unattended runs skip them** unless remembered (below). `delistd auto` (and so the OS schedule and in-app automation, which run it) can't ask for a passphrase, so it prints that it skipped each locked profile. Replies for a locked profile's brokers are still filed under its ID, because attribution reads `history.db`.
- **Reply texts are encrypted too** (`config/replycrypt.go`). Brokers often quote your letter, with your address and date of birth, so an encrypted profile's reply bodies are stored encrypted in `history.db`.
  - Each encrypted profile has an X25519 key pair. The public half is `reply_key` in `config.yaml`, so an inbox scan can encrypt a reply while the profile is locked. The private half is inside `sealed`.
  - Each body is stored as `enc:r1:` + an ephemeral X25519 agreement, HKDF-SHA256 and AES-256-GCM, with the profile ID bound in.
  - `history.Replies` (installed by `cmd/delistd`) encrypts on write and opens on read. While the profile is locked, `BrokerResponse.Sealed` is true and `EmailBody` is empty, and a re-classify leaves those replies' verdicts alone.
  - `profile seal` encrypts the profile's existing replies, and `profile unseal` decrypts them first.
  - Reply **subjects** stay readable, because they identify duplicate replies. delistd's own letter subjects carry no name.
- **Idle logout.** The web UI logs out of every encrypted profile after `options.login_idle_minutes` (default 30) without use. Job-status polling by an open tab doesn't count as use.
- **Remembering a profile for scheduled runs** (`config/remember.go`).
  - `delistd profile remember <id>`, or **Remember on this computer** on the login page, stores the profile's derived key (salt and key, never the passphrase) in the desktop login keyring: GNOME Keyring or KWallet through the Secret Service, the macOS Keychain, or the Windows Credential Manager, via `github.com/zalando/go-keyring`.
  - `delistd auto` opens remembered profiles at the start of each cycle and locks them again at the end. The web UI still asks you to log in.
  - Anyone using your logged-in desktop session can read the keyring, so this is opt-in per profile.
  - `delistd profile forget <id>`, or Forget in Settings, removes it. Removing a profile's encryption forgets it too, and a remembered key that no longer opens the profile is dropped.
- **Not encrypted:** which brokers a profile wrote to (`removal_requests`) and reply subjects, readable by your user account only (file mode 0600). Backups of `config.yaml` made before a profile was sealed still hold its details in plain text.

## Adding a new per-profile data path

If you add a new `history.Store` method or web/CLI code path that reads or writes user-specific data, give it a `profileID` parameter and filter by it - follow the pattern of the existing methods rather than introducing a new scoping mechanism. If the data instead comes from the shared inbox (like broker replies), resolve the owning profile via `ResolveProfileForBroker` rather than using "whatever profile is active right now".
