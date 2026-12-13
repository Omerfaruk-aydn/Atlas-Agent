Materializes the embedded `security-audit` builtin skill (Cloudflare
security-audit-skill) onto disk so its Node scripts can run. The skill
ships inside the Atlas binary; this tool writes the whole skill tree to
`.atlas/security-audit/` in the working directory (only files that differ)
and returns the absolute skill directory to use as `$SKILL_DIR` in the
skill's `node "$SKILL_DIR/..."` commands. Call it once, before running any
security-audit script. The directory is inside Atlas's own folder, so it
never counts as the user's change.
