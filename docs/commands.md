# Commands & Configuration

## Common Commands

```bash
# Build the project
go build -o delistd ./cmd/delistd

# Run tests
go test ./...

# CLI
./delistd init                          # Interactive config setup
./delistd send [--dry-run] [--resend] [--ignore-daily-limit] [--list full|verified] [--broker id] [--region eu] [--category financial-b2b] [--exclude id] [--status eligible|never|failed|all]
./delistd list-brokers [--region eu,global] [--category financial-b2b] [--search kargo] [--missing-email] [--all-countries]  # hides brokers that only handle other countries than your profile's; --all-countries shows them
./delistd monitor [--days 7] [--watch] [--reclassify]   # scan the inbox for replies; --reclassify re-runs the classifier over every saved reply
./delistd status [--limit 50]
./delistd draft [<broker-id>...] [--region eu] [--category people-search] [-o ./out]  # render emails to send by hand
./delistd mark-sent <broker-id>... [--region eu] [--category ...] [--dry-run]         # record a hand-sent request
./delistd passphrase set|clear       # optional extra gate on the stored mail passwords (see README, Security Notes)
./delistd backup now|list            # encrypted backup of history, config and screenshots to the backup folder
./delistd backup check|restore <file>  # open a backup with its password; restore moves the current files aside first
./delistd send --manual                 # walk the list, mark each one as you send it yourself
./delistd send --stage check            # Step 1: ask the brokers scoped to your country whether they hold anything (name and email only)
./delistd mark-checked [<id> --found <link> | --not-found | --blocked]  # Step 1 for people-search sites: record your own search of the site
./delistd advance                       # Step 2 for the brokers that said yes: review, then send their removal requests
./delistd complaint [<broker-id>] [-o file.html]  # brokers past their reply deadline; a printable complaint pack for one
./delistd review [--accept <id> | --dismiss <id>]  # replies waiting under Needs Review: accept moves the broker, dismiss changes nothing
./delistd add-broker
./delistd mark-bounced <broker-id>...   # correct the record when an email actually bounced
./delistd cleanup-bounces               # find + clear bounced broker emails
./delistd audit-brokers [--region eu] [--category financial-b2b] [--timeout 15] [--fail-on-dead] [--fix]  # MX/website liveness check; --fix clears dead email domains
./delistd validate-brokers [file]      # structural check: ids, names, regions, emails, URLs (exit non-zero on any problem); no arg checks both built-in lists
./delistd update-brokers [--check]      # fetch the latest broker list (conditional; writes ~/.eraser/brokers.yaml)
./delistd monitor                       # IMAP inbox monitoring for broker replies
./delistd auto [--once] [--every 6h]    # unattended cycle: send what's due (all profiles), then scan inboxes
./delistd schedule install|remove|status  # have launchd/systemd run 'auto --once' every 6 hours
./delistd pipeline                      # which brokers need manual follow-up
./delistd export [-o file] [--format html|json] [--since 2026-01-01]  # evidence report for a DPA/noyb complaint
./delistd confirm                       # click confirmation links from broker emails
./delistd fill                          # browser-automate opt-out forms (DELISTD_CHROME_URL=http://host:9222 attaches to an existing Chrome instead of launching one; docs/docker.md)
./delistd                              # same as serve (what double-clicking the binary runs)
./delistd serve [-p 3000] [--listen 0.0.0.0] [--allowed-hosts "lan,local"]  # web UI; --listen and --allowed-hosts are for containers/LAN (the image defaults to lan,local; docs/docker.md)
./delistd mcp [--demo] [--headless] [--chrome-path /path/to/chrome]  # local MCP over stdio (experimental)
./delistd mcp approve <id>              # approve a batch or retry the agent prepared (needs a terminal)
./delistd mcp pending                   # list batches and retries waiting for approval
./delistd profile list                  # list configured profiles
./delistd profile add [--seal]          # add a second/third named profile; --seal encrypts it with its own passphrase
./delistd profile seal|unseal <id>      # encrypt a profile's details with a passphrase, or store them plainly again
./delistd profile remember|forget <id>  # keep an encrypted profile's key in your login keyring so scheduled runs can use it
```

The broker list is embedded in the binary. For the send-family commands (`send`, `draft`, `mark-sent`, `serve`) the resolution order is: `--brokers <path>` flag → `options.broker_file` → `options.broker_list: verified` (the smaller registry-sourced list, `data/brokers-verified.yaml`) → `~/.eraser/brokers.yaml` (written by `update-brokers`) → the embedded full list. `send --list full|verified` overrides `options.broker_list` per run. `--region` and `--category` are repeatable or comma-separated on `send`, `draft`, `mark-sent`, `list-brokers` and `audit-brokers` (values OR together within a flag, AND across flags); `send` also takes `--broker` and `--exclude` the same way. `--status eligible` is the safe default (never sent, failed, or last success at least 25 days old); `never`, `failed`, and `all` are explicit alternatives. Other commands (`audit-brokers`, `list-brokers`, reply processing) always act on the full list. `add-broker` and `cleanup-bounces` edit `./data/brokers.yaml` in a source checkout (or the `--brokers` file). In an installed copy they write your own entries to `~/.eraser/brokers.local.yaml` instead, which is merged over whichever list is in use (same id = yours wins) and which `update-brokers` never touches - writing into `~/.eraser/brokers.yaml` used to be wiped by the next update.

`auto` runs one cycle per call with `--once`, or loops every `--every` (min 1h) in the foreground. `schedule install` writes a launchd agent (`~/Library/LaunchAgents/com.drumandbytes.eraser.auto.plist`, output in `auto.log` next to the config) or a systemd user timer (`eraser-auto.timer`, output in the journal) that runs `auto --once --config <abs path>` at 00/06/12/18:07; missed slots run on wake. Every 6 hours rather than daily because `daily_send_limit` is a rolling 24h window: a run exactly 24h after the last one would find the cap still used up. All modes share `auto.lock` in the config directory, so cycles never overlap, and write the last result to `auto-state.json` (shown by `schedule status`). The loop refuses to start while the OS job is installed. A schedule installed before 2.4 ran the old `eraser` alias; `delistd` rewrites it to run the `delistd` binary beside it the next time any command (or the scheduled run) executes, and prints one line when it does. On macOS a rewrite from inside the scheduled run is reloaded by a detached helper after that run finishes, because unloading a launchd agent would kill the run that's doing it. With `send_mode: manual`, cycles only scan the inbox.

The web UI's Settings → Automation card does the same without a terminal: install/remove the OS job, turn on the in-app scheduler (`schedule.enabled`: `serve` runs `delistd auto --once` as a child process every 6 hours while it's open), or run a cycle now. It covers every profile, not just the active one. "Send all" refuses while a cycle holds the lock, and a daily-cap-paused job resumed at startup skips brokers sent since it paused.

Every command above (except `profile`, `add-broker`, `list-brokers`) accepts a global `--profile <id>` flag. It can be omitted entirely for the common single-profile setup; it's required once more than one profile is configured. See [multi-profile.md](multi-profile.md) for the full model.

Web UI equivalents for the per-profile commands: `export` → History → Export evidence (HTML or JSON); `mark-bounced` → the "bounced?" link next to a Sent status on Brokers; `update-brokers` → Settings → Broker List (also reloads the running server's list); `add-broker` → Brokers → + Add broker. Shared-list maintenance (`audit-brokers`, `validate-brokers`, `cleanup-bounces`) and browser automation (`fill`, `confirm`) stay CLI-only.

## Configuration

`mcp` shares the web UI's configuration, selected broker list, profiles, and
history database. Its browser stays visible by default so a user can complete
verification. `--demo` uses an isolated temporary profile and five local forms;
it never accesses real mail or broker sites. Batches and retries start only after
you approve them, on the web UI's Automation page or with `mcp approve <id>` in a
terminal; `mcp pending` lists what is waiting. `mcp` is experimental and outside
the stability contract. See [mcp.md](mcp.md) for the tool reference.

`delistd oauth login [--client-id ID] [--email ADDRESS]` signs in to Outlook.com / Hotmail / Live with a device code and stores the sign-in as both the sending and the inbox account ([outlook.md](outlook.md)). It needs an existing config (`delistd init`). With no `--client-id` or config value it uses Delistd's shared Microsoft app; `DELISTD_OAUTH_CLIENT_ID` overrides that.

Which of these keys and commands are covered by the compatibility promise: [stability.md](stability.md).

User config is stored at `~/.eraser/config.yaml` (see `config.example.yaml` for the full schema). Key sections:

- `profiles` - one entry per person: `id` (stable, stored in history - `default` for the one `delistd init` creates) + name/address/email + `additional_emails`/`name_variants`/`previous_addresses`/`additional_phones` for catching records indexed under old identities (editable in `delistd init` / `delistd profile edit` and on the web profile form, one per line). Each entry can set its own `mail.email`/`mail.inbox` to send/monitor through a dedicated account instead of the shared blocks below - see [multi-profile.md](multi-profile.md). `passphrase_protected` (top level) is set by `delistd passphrase set` and marks mail passwords as passphrase-protected. An encrypted profile is stored as `id` plus `sealed: enc:p1:...` and nothing else (see [multi-profile.md](multi-profile.md#encrypted-profiles-internalconfigsealedgo)). `country` is an ISO 3166-1 alpha-2 code (`init` and the web form accept a name and store the code). A 1.x config (top-level `profile:` block, free-text country, `email.provider`) is migrated on first load
- `email` - `from` + `smtp` (`host`, `port`, `username`, `password`). TLS is on by default: port 465 = implicit TLS, any other port = mandatory STARTTLS; `use_tls: false` is only accepted without a username (a local relay). Loopback hosts (Proton Mail Bridge) skip certificate verification. `provider:` is optional (only `smtp` is accepted). Setup presets live in `internal/config/providers.go`
- `options` - `template` (`gdpr`/`ccpa`/`generic`, or `custom` to use your own `custom_template` text: Go template with the built-in fields, optional first line `Subject: ...`), `rate_limit_ms`, `daily_send_limit`, `broker_list` (`full`/`verified`), `broker_file` (path to your own list), `regions`, `excluded_brokers`, `excluded_categories` (skip every broker in a category, e.g. `requires-id`), `send_mode` (`manual` = Delistd never sends; render with `draft` / `send --manual`, record with `mark-sent`; no `email:` block needed), `flow` (`remove_all`, the default, or `check_first`: the Pipeline gains a Step 1 for a minimal-information check ahead of the removal steps; see [Pipeline steps](#pipeline-steps)), `check_silence_days` (how long a check may go unanswered before the Pipeline shows "No reply"; 0 = 30), `custom_template_law` (`popia`/`gdpr`/`ccpa`: the law your `custom_template` invokes, so `export` cites the right one instead of its generic wording), `check_reminder` (`once`, the default: one reminder for a check unanswered past `check_silence_days`; or `never`), `recheck_days` (`not_found`, default 90, and `no_data`, default 180: when a check's outcome is due to be checked again), `unverifiable_brokers` (`hold`, the default, `minimal` or `full`: what `check_first` does with brokers no check covers), `auto_advance` (default false: let a scheduled run send removal requests to brokers that are Ready for removal), `login_idle_minutes` (default 30: the web UI logs out of encrypted profiles after this long without use), `check_plus_address` (default false: check letters ask for replies at you+<broker-id>@your-domain, set as Reply-To, so a broker that spreads the address can be identified; your plain address stays in the letter for the lookup, and replies to the tagged address are matched to the broker by the tag), `weekly_summary` (default false: once a week a scheduled run, `delistd auto` or the web app's in-app automation, emails your own sending address what is waiting on you and the week's numbers, counts only with no broker named, in the web app's look with a plain-text version for mail apps that don't show HTML; its buttons open http://localhost:8080, serve's default port; on/off and "Send one now" are in Settings > Sending > Automation, and `summary-state.json` beside the config records when each profile's last one went out). See [Follow-ups and the scheduled run](#follow-ups-and-the-scheduled-run)
- `email.smtp` / `inbox` also take `auth: oauth2` and `client_id` for Outlook.com, written by `delistd oauth login` (the refresh token is kept, encrypted, in `password`). See [outlook.md](outlook.md)
- `inbox` - IMAP settings (`provider` = a preset id that fills `server`/`port`, or set them directly; 993 = TLS, other ports = STARTTLS), for `monitor`/`pipeline`/the web UI's inbox scan. Shared by default across every profile that doesn't set its own `mail.inbox` override (see [multi-profile.md](multi-profile.md#shared-inbox)); `monitor` scans every distinct inbox in one run, the web UI's scan/rescan only the active profile's own
- `pipeline` - browser automation settings for `fill`
- `schedule` - `enabled: true` makes a running `delistd serve` run an automated cycle every 6 hours (the in-app fallback when the OS job from `schedule install` isn't set up; ignored while it is). Set from the web UI's Settings → Automation card too
- `backup` - `folder` (full path; created if the folder it sits in exists, so an unplugged drive fails instead of filling the internal disk), `password` (the backup password, at least 10 characters, stored encrypted like the mail passwords), `weekly` (the scheduled run makes a backup when the newest in `folder` is a week old), `keep` (backups kept, default 12). Set in Settings > Data > Backups. See [Backups](#backups)

## Pipeline steps

By default every request is a removal request and the Pipeline has the stages it has always had. With `options.flow: check_first` the Pipeline gains a **Step 1 · Check** ahead of them: a minimal-information check that asks a broker whether it holds anything about you, or searches the site, before any removal request is sent. Brokers move on to **Step 2 · Removal** only when you approve it.

Each step is its own row in `removal_requests` (`stage` is `check` or `remove`; rows from before the column existed are removal requests). The Pipeline counts each broker once, by its latest row, so a broker whose check was followed by a removal request is counted under the removal's status and the check row stays in the history.

| Status | Pipeline card | Meaning |
|---|---|---|
| `check_sent` | Check Sent | Check letter sent |
| `check_needs_you` | Needs You | The broker wants ID or a form, or your search of its site was blocked |
| `check_holds_data` | Ready for Removal | The broker holds data, or the search found you |
| `check_not_found` | Not Found | The search found nothing. Not the same as `no_data_held`, which is the broker saying it holds nothing |
| `check_no_reply` | No Reply | Derived, never stored: a `check_sent` row older than `check_silence_days` |

`no_data_held` and `rejected` apply to either step. `confirmed` (the broker confirmed the removal) is the end of the removal step and sits under **Outcome** on the Pipeline page with the other ways a broker can end.

The Step 1 group appears on the Pipeline page and in `delistd pipeline` when `flow` is `check_first` or any broker is already in the check step; otherwise nothing changes.

### Sending the check

`delistd send --stage check` sends the check: a letter that only asks whether the broker holds anything about you. It is rendered from a minimal profile (your name, name variants and email), so no template, built in or custom, can put your address, phone number, date of birth or other emails in it. The letter follows the broker's jurisdiction: `access-popia` (POPIA section 23(1)(a)) for a broker scoped to South Africa, `access-gdpr` (GDPR Article 15) for an EU broker, and `access-generic`, which names no law, for the rest.

- With no `--broker`, `--region` or `--category`, a check goes to the brokers scoped to your profile's country (their `countries` list names it). Brokers with no email address are skipped: a check is a letter.
- A check is sent once. `--resend` sends another. It doesn't start the 25-day removal cooldown, and a removal request doesn't count as a check; the daily send limit counts both.
- `delistd draft --stage check` and `delistd mark-sent --stage check` are the hand-send pair, and `send --stage check --manual` walks the list in manual mode.
- In the web UI, **Run check** on the Pipeline page lists the same brokers, shows each letter before anything is sent, and sends the ticked ones as a background job (or offers Mark sent in manual mode).

With `flow: check_first`, removal requests only go to brokers you name: `send --broker`, a broker's own Send button, or Send to All with brokers picked. `send` without `--broker` (and so a scheduled `auto` cycle) sends none, and lists the brokers that are Ready for removal with the command to send them. In the evidence report (`export`) each request carries its `stage`, the removal deadline is worked out from the first removal request, and a check gets its own `check_deadline_date`.

### Reading the replies

A reply is read as an answer to the newest request sent before it arrived, so a check's reply is judged as a check (and moves the check row) even if a removal request has gone out since. On top of the usual verdicts, a reply to a check can be `holds_data` (the broker says it holds information about you) or `identity_required` (it wants proof of identity first). Only the broker's own words count: quoted text is dropped, because the check letter asks exactly these questions.

| Reply to a check | Check moves to |
|---|---|
| `holds_data` | Ready for Removal (`check_holds_data`) |
| `identity_required`, `form_required`, `confirmation_required` | Check needs you (`check_needs_you`) |
| `no_data_held` | No data held |
| `rejected` | Rejected |
| anything flagged for review, `pending`, `unknown` | stays where it was; the reply waits under Needs Review |

A reply flagged for review moves nothing until you decide. On its Review page (or with `delistd review`) choose:
- **Accept** agrees with the reply's reading. The broker's latest request in the step the reply answered moves to that status (for example No data held, Ready for removal or Rejected), recorded as your decision (`pipeline_set_by: human` in the export), and the reply leaves Needs Review. It applies even when a newer request has gone out since the reply, which the automatic path never does. The page says what it will move before you press it.
- **Dismiss** takes the reply off Needs Review and changes nothing else.

Replies that settle nothing (acknowledgements, unknown, bounces) only offer Mark Reviewed.

Brokers at Ready for Removal or Check needs you are listed under Action Required, and `delistd pipeline` prints the Ready for Removal brokers with the `send --broker` command for them. A rescan (`monitor --reclassify`, or Reclassify in the Pipeline) re-reads each reply the same way. The check patterns are deliberately narrow and were written before any real replies were collected; widen them in `internal/inbox/classifier_check.go` from real replies.

### Searching the people-search sites

The `people-search` brokers have a public search page, so for them the check can be a search instead of a letter: you search the site for yourself in your own browser, then record what it showed. Nothing is sent to the site.

- `delistd mark-checked` with no arguments lists the people-search sites, where to search each one, and the last result you recorded.
- `delistd mark-checked <id> --found <link>` records a listing, with the link to the page that shows you. The link must be on the broker's own site (its `website` or `opt_out_url` host, or a subdomain of one), with no user name or password in it. The broker moves to Ready for Removal.
- `--not-found` records no listing: the broker shows as Not Found, which is not the same as `no_data_held`. `--blocked` records that a bot check, CAPTCHA, login or paywall stopped you: the broker shows as Check needs you. Never get round the block.
- `--not-found` and `--blocked` take several brokers at once; `--found` takes one, with its link. Brokers outside `people-search` are refused: send them a check letter instead.
- In the web UI, **Search sites** on the Pipeline page (and a link on the Run check page) does the same, one form per site.

Each result is a check row of its own (`sent_method` is `search`, and the link is kept in `listing_url`), so an earlier result stays in the history. A search sends no mail, so it doesn't count toward `daily_send_limit`. In `export` it appears as a search, with `site_search`, `search_result` and `listing_url`, and no recipient, legal basis, reconstructed letter or reply deadline; it isn't counted as a request or as contacting the broker.

### Follow-ups and the scheduled run

A check that goes unanswered, or an answer that gets old, becomes a due item. Due items are worked out from the history each time, so the CLI, the web UI and a scheduled run agree:

| Due item | When | How it gets done |
|---|---|---|
| Reminder | The latest request is a check letter unanswered for more than `check_silence_days` (default 30), and no reminder has gone out for it yet | The next `send --stage check` sends it: the same check letter (name and email only), with "Reminder:" on the subject and a first line giving the date of the first one. After one reminder the broker stays at No reply until you decide. `check_reminder: never` turns reminders off |
| Re-check | The latest request ended No data held more than `recheck_days.no_data` (180) days ago, or Not found more than `recheck_days.not_found` (90) days ago | The next `send --stage check` sends a new check, for brokers in your country's scope; name others with `--broker` |
| Search again | The same, for a site you searched yourself | You search it again and record it with `mark-checked`, or on **Search sites** |

Ages run from when the request was sent. `delistd pipeline` lists the due items under "Due in the check step", the Pipeline page lists them under Action Required, the Run check page ticks the brokers due a reminder or a re-check and shows the reminder's wording, and Search sites marks the sites due a new search. The agent's `send_check` follows the same rules: a broker already checked is sent another only when it is due a reminder or a re-check, a reminder goes out with the reminder wording, and the batch preview shows that letter with `due` set.

With `flow: check_first`, `delistd auto` (and so the OS schedule and the web UI's automation) runs the check step instead of sending removal requests to everyone:

1. `send --stage check`: first checks to the brokers scoped to your country, plus the reminders and re-checks that are due.
2. `send`: removal requests only as `unverifiable_brokers` allows. `hold` (the default) sends none. `minimal` sends the brokers no check covers (not scoped to your country, not a people-search site, never sent a check) a removal request with your name and email only; the row is marked `minimal_profile`, and `export` rebuilds it that way. `full` sends them the full letter.
3. Only with `auto_advance: true`: removal requests (the full letter) to the brokers that are Ready for removal, as `advance --yes` would. Without it they wait for you.

The daily send limit covers all three. With `flow: remove_all` a cycle is exactly as before.

### Backups

A backup is one file, `expunge-backup-<date>-<time>.expunge-backup`, holding a snapshot of `history.db`, `config.yaml`, `brokers.local.yaml`, a downloaded `brokers.yaml`, `summary-state.json` and `screenshots/`. Logs and older `.bak` files are left out. It is AES-256-GCM under a key from the backup password (PBKDF2-SHA256, 600,000 rounds). The key is not tied to this computer, so a backup opens on a new one. The mail passwords inside `config.yaml` stay encrypted to the computer they came from, so after restoring elsewhere they are entered again.

- **Making them:** **Back up now** in Settings > Data > Backups, `delistd backup now`, or `backup.weekly` with the scheduled run. The newest `keep` stay and older ones are deleted; nothing else in the folder is touched. Once backups are set up, the dashboard says when the newest is more than two weeks old or the drive isn't connected.
- **Checking one:** `delistd backup check <file>` asks for the password and lists what it holds, changing nothing.
- **Restoring:** stop `delistd serve` and any scheduled run, then `delistd backup restore <file>`. The current files go into `before-restore-<time>/` beside them, not deleted. There is no restore in the web app, since it has the history open.

### Yearly reminders

Some things come round on a calendar rather than from a broker. They are listed under **Yearly reminders** on the Tasks page, and the dashboard and weekly summary mention one when it is due. **I've done it** records the date, and it comes back 12 months later.

- **National Opt-Out Registry** (profiles with `country: ZA`): the National Consumer Commission's free register under the Consumer Protection Act, for blocking direct-marketing calls, SMSes and other electronic messages. It opened to direct marketers in October 2026, and consumers can sign up from May 2027, so it is first due on 1 May 2027. It is separate from POPIA removal requests, which make brokers delete data.

### Complaints about brokers that don't answer

A broker whose reply deadline passed without a substantive answer is listed by `delistd complaint`, and under Action Required as **Past deadline → Prepare complaint**. The deadline is the one the export uses: 30 days for a POPIA letter, one month for GDPR, 45 days for CCPA.

`delistd complaint <broker-id>` (or that button) writes a printable complaint pack:
- the complaint form's fields, filled in from your profile, with the identity number left for you to add;
- the organisation's details;
- a factual draft of the reasons, which you can edit before printing;
- your letters and its replies, as the documentary evidence to attach.

For a South African profile it follows the Information Regulator's Form 5 (POPIA Regulation 7, a section 74 complaint) and points to the Regulator's eService Portal. The Regulator's Rules of Procedure (October 2021) say it acknowledges a complaint with a reference number within 14 days, and may not accept one lodged more than three years after the matter arose. For other countries the pack names the supervisory authority from `data/authorities.yaml`.

Nothing is sent: you submit the complaint yourself. It isn't legal advice.

### Moving to removal

`delistd advance` lists the brokers that are Ready for Removal, says which details the full removal letter gives them beyond the check (address, phone number, date of birth, other emails: names only, never the values), and sends a removal request to each one you approve. `--yes` approves them all, `--dry-run` shows what would go out, and `--broker` limits it to named ready brokers. The requests go through `send`, so the daily limit, rate limit, manual mode and history apply as usual. In the web UI the same review is **Send removal (N ready)** on the Pipeline page, or **Review and send** on the broker's Action Required item; it shows each full letter before sending. The agent's `get_status` lists the ready brokers as `ready_for_removal`; a removal batch for them is prepared under `broker_ids` and approved as usual.

A people-search site your search found that has no email on file can't be sent a letter: `advance` names it and skips it, and the web page shows its opt-out form and a **Mark sent** button instead of a checkbox. Use your listing link on the form, then record it with `delistd mark-sent <id>`.

Under `flow: check_first` this is the decision removal requests wait for. Once a broker's removal request goes out it leaves Ready for Removal, and the Requests view shows its journey, for example `Check: Ready for removal 3 Dec → Removal: Email sent 11 Dec`.
