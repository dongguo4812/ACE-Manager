# ACE Manager architecture

## Current boundary

The first desktop milestone establishes the Wails shell, application service boundary, settings persistence, and one unified daily log. The existing CLI scanner and WMI watcher remain separate until they are integrated with cancellation, application lifecycle, and structured event handling.

## Technology decisions and references

- Desktop shell: Wails v3.2.0 official Vue + TypeScript + Vite template. Go owns system integration and application services; Vue owns presentation.
- ACE behavior research: LeaguePal is an Electron + Vue project. Its process watcher, ACE path configuration, and monitoring UI are useful references, but its process-priority and affinity assumptions are not copied.
- Launch sequence research: game.launcher.iWonder is archived. Its launcher scripts and explicit WeGame warning are historical evidence only, not a supported implementation to reproduce.
- Existing prototype: cmd/ace-manager remains a CLI entry for scanner and process observation; the Wails application has its own main.go entry point.

## Logging

All application modules use one slog-based logger. Files are named ACE-Manager-YYYY-MM-DD.log in the user's application data directory. The retention period defaults to 30 days and is configurable; 0 means retain indefinitely. The logger rotates on local calendar date, prunes expired files on startup and when retention changes, and writes structured fields to the same file.

## Planned components

- App service: settings and application-level operations exposed to Vue through generated Wails bindings.
- ACE discovery: candidate scanning, PE inspection, cryptographic hash, signer validation, and evidence-based instance classification.
- Process monitor: runtime process-start and process-exit observations with explicit cancellation and restart behavior.
- Game lifecycle correlation: distinguish Riot background activity from a game launch and correlate actual ACE image paths and service state.
- Launch management: only after supported behavior is verified on the target machine; no forced takeover or interference with existing ACE.
- Optimizer: measured, opt-in, reversible scheduling changes with before/after state and recovery.

## Safety constraints

- Never terminate, suspend, disable, replace, patch, or reconfigure ACE services or drivers as a shortcut.
- Do not infer the active ACE instance from process name alone; verify executable path and corroborating service/process evidence.
- A file's presence, PE header, SHA-256, or Authenticode result alone does not establish that it is the active or compatible instance.
- Unknown or inaccessible state is reported as unknown, not as success.
- Every state-changing optimization must have an explicit user action, record the original state, and provide rollback.

## Milestones

See docs/development-roadmap.md.
