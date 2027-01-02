# euicc

Manage an eSIM from an interactive terminal or a script. The application supports
PC/SC readers and QMI modem control ports on Linux.

## Install and run

From this directory, run `go install .`. Once a version containing the application
has been published, install it with `go install github.com/damonto/euicc-go/cmd/euicc@latest`.
Start `euicc` without arguments for the TUI, or pass a subcommand to use the CLI.
RSP authentication defaults to v2. To use v3, start the TUI with
`euicc --rsp-version v3` or pass `--rsp-version v3` before a CLI subcommand.
The version stays fixed when reconnecting or switching cards. Signed SM-DS
discovery, RPM, profile transfer and recovery require v3.

```sh
euicc device list
euicc --device "your reader name" card info
euicc --driver qmi --device /dev/cdc-wdm0 --slot 1 profile list
euicc --device "your reader name" profile show "$ICCID"
euicc --device "your reader name" profile enable "$ICCID"
euicc --help
```

Use a full ICCID for profile commands. Device selection accepts a PC/SC reader
name or QMI port. Set both driver and device for a direct connection. A complete
scan with a single matching candidate selects it automatically. QMI defaults to
slot 1. A successful CLI subcommand writes one JSON result to stdout. Empty lists return
`[]`, and successful actions with no result fields return `{}`.
Help, prompts, progress and diagnostics go to stderr.
Exit codes are 0 for success, 1 for an operation failure, and 2 for usage or
device selection errors.

`card info` reports the configured SM-DP+ and SM-DS addresses, card versions,
memory, capabilities, CI key identifiers and certification data the card supplies.
`profile show ICCID` includes operator identifiers, policy rules, notification
settings, icons and vendor extensions when present. If one card query fails,
`card info` returns the fields it could read, includes `read_errors` in the
result, and exits with status 1.

## Interactive management

The device picker and `euicc device list` show the reader or modem name and each
enabled profile's nickname, name, provider and ICCID. QMI entries include the
physical slot number. A preview reads the active slots without switching slots.
If a reader is empty or inaccessible, its entry shows the read error. Press
`r` in the picker to read the devices again. For QMI devices the picker keeps active slots and
inactive slots with a reported ICCID, excluding inactive slots marked absent.
A single selectable slot opens directly. When several qualify, choose by their
physical slot numbers. If the modem cannot report its slots, enter a slot
number manually.

The card header shows the full EID and free nonvolatile storage in binary units
starting at KiB. At 80 × 24 the list and profile summary appear side by side.
The summary follows the highlighted profile and shows identity, network and
policy information reported by the card. Use Page Up/Page Down for longer
summaries. Narrow windows collapse to a single list. The TUI adapts to terminals
that report a light or dark background. Set `NO_COLOR=1` to turn off color.

| From the profile list | Action |
| --- | --- |
| ↑ / ↓ | Select a profile |
| Enter | Open full details, including metadata and raw data |
| Space | Open the action menu, then use ↑ / ↓ and Enter |
| `/` / Esc | Filter profiles or clear the active filter |
| `a` / `g` | Download with an activation code or the card's default SM-DP+ |
| `e` / `D` | Review enabling or disabling the selected profile |
| `i` / `n` | View card information or pending notifications |
| `s` / `d` | Discover profiles via SM-DS or switch devices |
| `r` / `q` | Refresh the card or quit |

In card and profile details, scroll with ↑/↓ or Page Up/Page Down. Home and End
jump to the first and last fields. Long identifiers wrap across terminal lines.
In profile details, `r` jumps to raw data, `n` renames the profile, and `e` or
`d` opens the enable or disable confirmation. Only disabled profiles can be
deleted with `x`. Deletion requires two confirmations.
After a write, the app reads the card again. If the card accepted the change but
the refresh failed, press `r` to reconnect and verify the result.

## Download and discovery

Supply the device's 8-digit TAC or 15-digit IMEI with `--identity`.
These examples assume a single available device. Add device options before
the subcommand when multiple devices are present.

```sh
euicc --identity "$TAC" profile download --default
euicc --identity "$TAC" profile download --smdp "$HOST" --activation-code "$MATCHING_ID"
euicc --identity "$TAC" profile download --activation-code "$LPA_CODE" --confirmation-code "$CONFIRMATION_CODE"
euicc --identity "$TAC" discovery list
euicc --identity "$TAC" discovery process "$HOST" "$EVENT_ID"
euicc --rsp-version v3 --identity "$TAC" discovery list
euicc --rsp-version v3 --identity "$TAC" discovery process "$HOST" "$EVENT_ID" "$SOURCE_OID" "$EVENT_TYPE"
euicc --rsp-version v3 --identity "$TAC" profile recover "$DELETED_ICCID"
euicc notification list
euicc notification send
```

The TUI download wizard has four steps.

1. **Activation.** Press `a` and paste a full LPA code, or use Tab and Shift+Tab
   to move between the SM-DP+ hostname, matching ID and confirmation code.
   Ctrl+U clears the focused field. F3 discards these fields and switches to the
   card's default SM-DP+. Pressing `g` from the profile list goes there directly.
2. **Device identity.** Enter an 8-digit TAC or 15-digit IMEI. F2 changes the
   form factor in SEP mode. F3 returns to activation details. Press Enter to
   authenticate. The TUI masks the matching ID, confirmation code and device identity.
3. **Review.** Check the name, provider, full ICCID, operator message and policy.
   Use ↑/↓, Page Up/Page Down or Home/End for long messages. Press `y` to confirm,
   `n` to reject or Esc to postpone. The operator may require a second
   confirmation or an additional code.
4. **Install.** The progress bar tracks authentication, preparation and writing
   to the card. If notification delivery is pending, press `s` to retry delivery.
   Enter returns to the list and refreshes the card after installation. The app
   selects the new ICCID when available and leaves activation to you.

For CLI downloads, pass the SM-DP+ hostname with `--smdp` and the operator's
matching ID with `--activation-code`. Omit the matching ID for an order that
requires only the hostname. A complete LPA activation code already includes the
hostname and can be passed directly with `--activation-code`. Add
`--confirmation-code` if your operator requires one.
Review the profile name, provider and ICCID, then enter `y` to install or
`n` to cancel. Pressing Enter also cancels.
In scripts, `--yes` accepts ordinary installation and profile-switch consent. Strong installation consent requires a repeated confirmation in an interactive terminal. For deletion the CLI prompts for consent and the full ICCID. Discovery defaults to the root SM-DS on the selected card; selecting a
discovery event may return more events or start installation.

The installation result includes `installed`, `notification_pending` and, when
available, `isdp_aid`. An installed profile may still have a pending delivery notification. Use
`notification send` on the same card to retry the queue. The TUI offers the same
action on the installation result page.

Use `card set-default [--ci-key-id HEX] HOST` or `card clear-default` to update the configured address. The optional CI key identifier has 40 hexadecimal digits. The `card reset` command accepts explicit selections for operational profiles, field-loaded test profiles and the default address. Enter the selected card’s EID to confirm a reset. Resetting field-loaded test profiles requires `euicc --test-mode card reset --test-profiles`.

For a device in Device Test Mode, pass `--rsp-version v3 --test-mode` before the subcommand. The LPA reports this state during v3 authentication when the card supports extended device information. v2 requests omit this field.

For Vesta interoperability tests, pass the test CI explicitly. This certificate is the TLS trust anchor for this invocation, including notification delivery. The card uses the credentials in Vesta's identity directory for RSP authentication. TLS hostname and revocation checks still apply. The device test-mode indication is configured separately with `--test-mode`.

```sh
euicc --test-ci "$lab/sysmocom-identity/ci.der" --identity 12345678 profile download \
  --smdp smdpp.test.rsp.sysmocom.de --activation-code TS48V2-SAIP2-1-NOBERTLV-UNIQUE
```

## Ports, RPM and device change

For a PC/SC card that supports multiple enabled profiles, select its MEP mode.
In A1, select the profile's target port using `--port`. A2 lets the card assign
the port. In B, `--port` selects the command port, which is also used for a local
profile enable. In the TUI, press `p` from the profile list. An enabled profile's
reported port appears in the list and profile details.

```sh
euicc --driver ccid --device "$READER" --mep a1 --port 1 profile enable "$ICCID"
euicc --rsp-version v3 --identity "$TAC" rpm run --default
euicc --rsp-version v3 --identity "$TAC" rpm run --activation-code "$LPA_CODE"
euicc --rsp-version v3 --identity "$SOURCE_TAC" profile transfer --target-eid "$DEST_EID" --target-tac "$DEST_TAC" "$ICCID"
euicc --rsp-version v3 --identity "$DEST_TAC" profile download --activation-code "$TRANSFER_CODE"
```

Use `euicc --rsp-version v3 --identity "$TAC" profile update "$ICCID"` to poll the address stored by the profile. In the TUI, press `u` on the profile detail page. The terminal follows signed RPM discovery events in order. Each contacted server receives the selected ICCID under the profile’s CI restriction.

RPM displays the command list before sending the package to the card. Use
`u` from the TUI profile list for an RPM activation code. Processing a signed
SM-DS event can also open an RPM confirmation.

For device change, supply the destination EID and TAC when the profile requires
them. The CLI writes each successful transfer's `iccid` and `activation_code` to
a JSON array before starting the next transfer. If a transfer fails or you cancel
the batch, the array includes the completed transfers. For the TUI, select the source profile
and press `t`. If notification delivery fails after deletion, repeat the transfer command with the original ICCID or press `t` from the profile list. The tool resumes delivery using its private handoff record. Enter the returned code on the destination device. The old
device stores recovery records in `$XDG_STATE_HOME/euicc/recovery` (default
`~/.local/state/euicc/recovery`). Use `profile recover` or the TUI's `v` action
on the original card if the operator permits recovery after a failed migration.

If the source eUICC deletes the profile during online transfer and the terminal loses the verification response before saving it, the terminal retains a record of the interrupted transfer. Contact the managing SM-DP+ to resolve that case.
