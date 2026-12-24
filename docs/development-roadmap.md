# ACE Manager development roadmap

This roadmap follows the dependencies between the desktop shell, evidence collection, process correlation, launch behavior, and reversible optimization. Percentages are not used until a milestone has verifiable acceptance criteria.

| Stage | Status | Scope | Acceptance criteria |
|---|---|---|---|
| 1. Desktop foundation | In progress | Wails 3 + Vue 3 + TypeScript, app shell, Go services, settings, unified daily logs | task dev opens the desktop app; settings persist; logs rotate by date and retention works; CI builds the app |
| 2. ACE instance discovery | Not started | Existing scanner integrated into the app; custom roots; PE/hash/version/signer evidence | UI shows each candidate with evidence and errors; inaccessible paths are not silently treated as clean |
| 3. Process observation | Not started | Integrate WMI events with application lifecycle; start/exit events; event history | Start/stop is cancellable; no orphan PowerShell process; PID reuse and missing executable paths are handled |
| 4. Game/ACE correlation | Not started | Correlate Riot/League launch phases with ACE process image path and service state | Multiple clean launch/exit cycles produce reproducible timing evidence; background client activity is not a false trigger |
| 5. Launch management | Not started | Evaluate safe use of a selected game-directory ACE instance | Supported launch behavior is demonstrated on the target PC; no forced takeover or interference with existing ACE |
| 6. Performance optimization | Not started | CPU priority/affinity and I/O scheduling experiments | Baselines and before/after measurements exist; each change is opt-in and reversible |
| 7. Release readiness | Not started | Integration tests, diagnostics, packaging, versioning, upgrade behavior | Windows clean-machine build succeeds; user-facing limitations and recovery steps are documented |

## Reference project findings

- LeaguePal: Electron + Vue 3 + TypeScript. Its ACE module uses WMI process-start notifications plus polling, checks for SGuard64/SGuardSvc64, and exposes a configured ACE path. It also contains an E-core affinity assumption and broad process-name checks; those parts are not copied as authoritative behavior.
- game.launcher.iWonder: archived and explicitly warns that recent WeGame updates may terminate its pre-started SGuard64 process and relaunch ACE. Its scripts help explain launch order and environment checks, but the project is not treated as a current supported solution.
- Wails: use the official v3 Vue template conventions, generated TypeScript bindings, Taskfile-based dev/build tasks, and embedded frontend assets.

## Development rule

Do not mark a feature complete merely because its UI exists. Each stage requires working backend behavior, structured logs, tests, and an acceptance check. The user performs target-PC validation after the relevant stage is ready.
