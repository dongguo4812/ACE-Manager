# Architecture

## Initial implementation boundary

Milestone 1 is an observation-only Windows prototype. It measures which Riot process event is a reliable trigger and inventories local ACE candidates. It does not launch, stop, replace, patch, or reconfigure ACE.

## Components

- Process monitor: runtime WMI Win32_ProcessStartTrace subscriptions for RiotClientServices.exe and LeagueClient.exe as candidate triggers, plus SGuard64.exe and SGuardSvc64.exe as reference events. These are not permanent WMI subscriptions.
- ACE discovery: bounded-depth scan of common game/software roots; user-managed roots will follow.
- Instance inspection: PE header, SHA-256, file version and Authenticode metadata. A valid signature alone does not prove that an instance is active or compatible.
- State engine (planned): correlate Riot/LCU/game lifecycle with the actual ACE process image path and service state.
- Optimizer (planned): reversible, opt-in CPU/I/O scheduling controls. No killing, suspending, service disabling, driver changes, or anti-cheat bypass.

## Trigger evaluation

Collect UTC timestamps and executable paths for all four process types across several clean launch/exit cycles. RiotClientServices.exe and LeagueClient.exe are candidates; SGuard64.exe and SGuardSvc64.exe establish the observed ACE startup boundary. Do not select a trigger from one run. The eventual trigger should be the earliest Riot event consistently observed before ACE initialization, while avoiding false positives from Riot Client background activity.

## Planned structure

- cmd/ace-manager: CLI prototype and eventual app entry
- internal/ace: ACE candidate discovery and verification
- internal/monitor: Windows process event monitoring
- internal/game: Riot/LCU/game lifecycle correlation
- internal/optimizer: reversible CPU/I/O tuning
- internal/service: optional Windows service host
- internal/config: user configuration
- scripts: PowerShell support scripts
- docs: architecture and test plans
