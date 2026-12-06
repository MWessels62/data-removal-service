# Web UI and CLI parity

Everything a person needs should be doable from either surface. This is the state after the 2.0 work, and what is deliberately one-sided.

## Both

| Task | CLI | Web UI |
|---|---|---|
| First-time setup | `init` | Setup wizard |
| Profiles (add, edit, delete) | `profile` | Settings, Profiles |
| Remember an encrypted profile for scheduled runs, or forget it | `profile remember <id>`, `profile forget <id>` | Login page "Remember on this computer"; Settings, Forget |
| Encrypted profiles: add, log in, log out | `profile add --seal`, `profile seal`/`unseal`, `--profile <id>` asks the passphrase | Add Profile (Encrypt option), header Log in / Log out, switcher |
| Country (stored as ISO code) | prompts accept a name or code | dropdown |
| Browse brokers, with country scope | `list-brokers` (hides out-of-scope; `--all-countries`) | Brokers (badges, "N hidden") |
| Send removal requests | `send` | Send, Send to All |
| Hand-send a request | `draft`, `mark-sent` | per-broker email page, Mark sent |
| Send the check (Step 1: name and email only) | `send --stage check` | Pipeline, Run check |
| Hand-send a check | `draft --stage check`, `mark-sent --stage check` | Run check (manual mode), Mark sent |
| Record your own search of a people-search site (Step 1) | `mark-checked` | Pipeline, Search sites |
| Complaint pack for a broker past its reply deadline | `complaint [<broker-id>]` | Pipeline, Action Required: Prepare complaint |
| A broker's history, in date order | `export` (the whole profile) | Pipeline, the broker's name opens its timeline |
| Accept or dismiss a reply waiting under Needs Review | `review --accept <id>`, `review --dismiss <id>` | Pipeline, Review response: Accept / Dismiss |
| See check follow-ups that are due (reminders, re-checks, sites to search again) | `pipeline` | Pipeline, Action Required; Run check; Search sites |
| Send due reminders and re-checks | `send --stage check` | Run check (due brokers ticked) |
| Removal requests for brokers no check covers (`unverifiable_brokers: minimal`/`full`) | `send`, `auto` | Settings, Automation (its runs are `auto`) |
| Send removal requests to brokers whose check says they hold data | `advance` | Pipeline, Send removal (N ready); Action Required, Review and send |
| Mark a bounce | `mark-bounced` | Mark bounced |
| Add / update brokers | `add-broker`, `update-brokers` | Add broker, Settings, Broker List |
| Read replies | `monitor` | Inbox scan, rescan |
| Pipeline and form tasks | `pipeline`, `fill` | Pipeline, Tasks, Forms |
| Evidence report | `export` | Export |
| Automation | `auto`, `schedule` | Settings, Automation |
| Passphrase for mail passwords | `passphrase set\|clear` | Settings, Passphrase; `/unlock` page |
| Agent batch approvals | `mcp approve` | Automation approvals |
| Re-run the reply classifier | `monitor --reclassify` | Pipeline, Reclassify |
| Clear dead broker addresses (bounces) | `cleanup-bounces [--remove]` | Pipeline, Check bounces, Clear |
| Drafts to send by hand, in bulk | `draft -o dir` | Brokers, Download drafts (.zip) |
| Config upgraded from 1.x | message on first run | dismissible notice |
| Config edited elsewhere | read on each run | reloaded automatically while serving |

## One-sided today

| Task | Where | Why |
|---|---|---|
| `confirm` (open confirmation links in a browser) | CLI only | Needs the headless-browser automation, which the web server doesn't drive; the web UI lists confirmation links as tasks to do by hand |
| `audit-brokers`, `validate-brokers`, `guides` | CLI only | List maintenance and site generation, not end-user tasks |
| `serve`, `mcp` server | CLI only | They start the other surfaces |
