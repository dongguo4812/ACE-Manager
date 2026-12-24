# ACE Manager

Windows ACE (AntiCheatExpert) instance discovery, process lifecycle monitoring, and conservative system optimization.

> Current status: prototype / observation-only. The first milestone monitors Riot process starts and inventories local ACE candidates. It does not launch, stop, replace, or modify ACE components.

## First milestone

- Runtime WMI monitoring for RiotClientServices.exe and LeagueClient.exe as candidate triggers.
- Observe SGuard64.exe and SGuardSvc64.exe as reference events to compare startup order; they are not trigger actions.
- Log UTC timestamp, process name, PID, parent PID, session ID, and executable path when available.
- Scan common game/software directories for SGuard64.exe.
- Record PE validity, SHA-256, and Windows file version / Authenticode metadata when available.

## Build and run

Requires Go 1.23+, Windows PowerShell 5.1+, and [Task](https://taskfile.dev/) installed.

From the repository root, start the development watcher with:

```powershell
task dev
```

Other convenience commands:

```powershell
task scan
task test
task build
```

Equivalent direct commands are `go run ./cmd/ace-manager --watch` and `go run ./cmd/ace-manager --scan`.

The watcher uses temporary WMI event subscriptions owned by the running process. Closing the program unregisters them. It is not a permanent WMI subscription.

## Safety and scope

- Discovery is read-only. The scanner never launches an ACE executable.
- No anti-cheat process/service/driver is terminated, suspended, disabled, replaced, or patched.
- File presence or a valid signature does not prove that the candidate is the active or compatible ACE instance.
- CPU affinity and I/O priority remain disabled until measured and implemented as reversible, opt-in settings.

See docs/architecture.md for the design and trigger evaluation plan.
