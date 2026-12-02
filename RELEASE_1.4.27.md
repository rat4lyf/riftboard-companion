# Riftboard Companion 1.4.27

- Replaces the embedded encoded PowerShell setup with a compiled native Win32 interface.
- Replaces the PowerShell/CIM League install discovery fallback with native Windows APIs.
- Protects saved companion tokens with user-scoped DPAPI and atomically migrates valid legacy settings.
- Makes startup opt-in for new users, preserves existing startup choices, and adds an explicit disable control.
- Adds Windows version/product metadata, a project icon and an asInvoker manifest.
- Keeps same-backend settings/session identity, match collection, rank/results, quests and backend uploads compatible with 1.4.26.
- Preserves an unsigned distribution status until a legitimate publisher signing identity is supplied. The exact scan result belongs to the final executable hash and is recorded separately.

Native UI async operations are bounded. The UI remains responsive during network checks and worker restarts; closing is deferred while an operation is active so it cannot interrupt a restart halfway through.

Validation and scan evidence are supplied with the release. No live League match or broadcaster account was used in the automated validation.
