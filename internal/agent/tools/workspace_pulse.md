Inspect live workspace telemetry in one bounded call without blocking on LSP startup:

- Git branch, upstream ahead/behind counts, and dirty file paths (staged, modified, untracked, conflicted)
- Cached LSP errors and warnings across project files
- Recently read files in the current session
- Cross-language reverse dependents (Go, TypeScript/JavaScript, Python, Rust) of the dirty files

Set `refresh_map` to `true` to incrementally refresh the project map before computing `impacted_files`.
