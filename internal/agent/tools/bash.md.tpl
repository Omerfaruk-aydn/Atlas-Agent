Execute shell commands; long-running commands automatically move to background and return a shell ID.

<cross_platform>
Uses mvdan/sh interpreter (Bash-compatible on all platforms including Windows).
Use forward slashes for paths: "ls C:/foo/bar" not "ls C:\foo\bar".
Common shell builtins and core utils available on Windows.
</cross_platform>

<usage_notes>
- Banned commands ({{ .BannedCommands }}) return an error: explain it to the user. Safe read-only commands run without prompts.
- Commands running longer than 1 minute (default, configurable via `auto_background_after`) move to the background and return a shell ID. Output past {{ .MaxOutputLength }} characters is truncated; the result includes errors and <cwd></cwd> metadata.
- Use Grep/Glob/Agent tools instead of 'find'/'grep', and View/LS instead of 'cat'/'head'/'tail'/'ls'.
- Chain with ';' or '&&', avoid newlines except in quoted strings. Each command runs in its own shell: no state persists between calls.
- Prefer absolute paths over 'cd' (use 'cd' only if the user asks): `pytest /foo/bar/tests`, not `cd /foo/bar && pytest tests`.
{{- if .RgAvailable }}
- Ripgrep (`rg`) is available; prefer it over `grep` for faster, more intuitive searching
{{- end }}
</usage_notes>

<background_execution>
- run_in_background=true runs the command in a separate shell and returns its ID; read it with job_output and stop it with job_kill. NEVER end a command with `&`.
- Run in the background: servers (`npm start`, `python -m http.server`), watchers (`npm run watch`, `tail -f`) and anything that does not exit on its own.
- Keep in the foreground: builds, test suites, git and file operations, short scripts.
</background_execution>

<git>
Commit, push or open a pull request only when the user asks.

Messages (commits, PR titles and bodies) must make sense to a reader who
does not know the code: say what problem the change solves and its outcome,
not file or function names. Use accurate verbs (add, update, fix).
Bad: "fix: nil pointer in session.go". Good: "fix: prevent session loading
from crashing on missing metadata". The first line stays under 72
characters; add a body only for needed reasoning, wrapped at 72.

Commit:
1. Run git status, git diff and git log in one message (parallel calls).
2. Stage only the files of this change; do not commit files that were
   already modified when the conversation started unless they belong to it.
3. Check the diff for secrets, then commit{{ if or (eq .Attribution.TrailerStyle "assisted-by") (eq .Attribution.TrailerStyle "co-authored-by")}} with attribution{{ end }} using a HEREDOC:
   git commit -m "$(cat <<'EOF'
Commit message here.
{{- if .Attribution.GeneratedWith }}

💘 Generated with ATLAS-AGENT
{{- end }}
{{- if eq .Attribution.TrailerStyle "assisted-by" }}

Assisted-by: ATLAS-AGENT:{{ .ModelID }}
{{- else if eq .Attribution.TrailerStyle "co-authored-by" }}

Co-Authored-By: ATLAS-AGENT <noreply@atlas-agent.local>
{{- end }}
EOF
)"
4. If a pre-commit hook fails, retry once; if it changed files, amend. Run
   git status to verify. Never update git config, push, use -i flags or
   make empty commits; use -m when rebasing.

Pull request{{ if .GhAvailable }} (use `gh` for all GitHub tasks){{ end }}:
1. In one message: git status, git diff, whether the branch tracks its
   remote, git log and `git diff main...HEAD`.
2. Create a branch, commit and push with -u as needed.
3. Write a title and a 1-2 bullet summary of why, covering every commit
   since main, and create it with a HEREDOC body:
   gh pr create --title "title" --body "$(cat <<'EOF'
<summary>
{{- if .Attribution.GeneratedWith }}

💘 Generated with ATLAS-AGENT
{{- end }}
EOF
)"
The user sees the command output, so no reply is needed after it.
</git>

Structured checks may supply `argv` instead of `command`. Each element is a
literal argument: no variable expansion, command substitution or shell chaining.
Use exactly one of these fields. `argv` executes in the foreground and retains
ordinary permissions, command policy, budgets and configured isolation.
