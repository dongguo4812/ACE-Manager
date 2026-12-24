# ACE Manager

Windows desktop application for ACE (AntiCheatExpert) instance discovery, process lifecycle monitoring, and conservative system optimization.

> Current status: desktop foundation in development. Existing CLI tools are retained for observation and diagnostics. The application does not launch, stop, replace, or modify ACE components.

## Technology

- Wails v3.2.0
- Go 1.26+
- Vue 3 + TypeScript + Vite
- Structured application logging with Go slog (DEBUG by default in development, INFO in production)

## Development

Requirements:

- Windows 10 or later
- Go 1.26+
- Node.js 22+ and npm
- Wails v3 CLI (wails3)
- Task

Start the desktop application:

```powershell
task dev
```

Other commands:

```powershell
task build       # Build the desktop application
task test        # Run Go tests
task scan        # Run the existing ACE candidate scanner CLI
task watch       # Run the existing process observation CLI
task cli:build   # Build the standalone CLI prototype
```

## Logging

The desktop application writes all modules to one daily log file under the user's application configuration directory:

```text
ACE Manager/
└── logs/
    ├── ACE-Manager-YYYY-MM-DD.log
    └── ...
```

Development builds record DEBUG-level details; production builds default to INFO. The log retention period is configurable in the application. The default is 30 days; setting it to 0 keeps logs indefinitely. Old logs are cleaned when the application starts and when the retention setting changes.

Development builds record DEBUG-level details and mirror logs to the development console. Production builds default to INFO and write to the log file without requiring a console. Each record includes a timestamp, severity, and structured fields such as the module and event name. Sensitive credentials and tokens must not be written to logs.

## Current implementation boundary

- The desktop shell and settings service are being established.
- The existing scanner and WMI watcher remain CLI-only until their behavior is reviewed and integrated into application lifecycle management.
- ACE file presence, a valid PE header, a hash, or a valid signature does not by itself prove that an instance is active or compatible.
- No anti-cheat process, service, or driver is terminated, suspended, disabled, replaced, or patched.
- CPU affinity and I/O scheduling changes remain disabled until measured and implemented as reversible, opt-in operations.

See docs/architecture.md for the architecture and docs/development-roadmap.md for milestones.
