# Architecture

## Initial implementation boundary

Milestone 1 is an observation-only Windows prototype. It measures which Riot process event is a reliable trigger and inventories local ACE candidates. It does not launch, stop, replace, patch, or reconfigure ACE.

## Components

- Process monitor: runtime WMI Win32_ProcessStartTrace subscriptions for RiotClientServices.exe and LeagueClient.exe. These are not permanent WMI subscriptions.
- ACE discovery: bounded-depth scan of common game/software roots; user-managed roots will follow.
- Instance inspection: PE header, SHA-256, file version and Authenticode status. A valid signature alone does not prove that an instance is active or compatible.
- State engine (planned): correlate Riot/LCU/game lifecycle with the actual ACE process image path and service state.
- Optimizer (planned): reversible, opt-in CPU/I/O scheduling controls. No killing, suspending, service disabling, driver changes, or anti-cheat bypass.

## Trigger evaluation

Collect timestamps and executable paths for both event types across several clean launch/exit cycles. Do not select a trigger from one run. The eventual trigger should be the earliest event consistently observed before ACE initialization, while avoiding false positives from Riot Client background activity.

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
