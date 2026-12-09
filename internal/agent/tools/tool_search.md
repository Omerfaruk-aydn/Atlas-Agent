Discover and load enabled deferred tools or lazy skills. Search by capability (`{"query":"browser screenshot"}`), exact names (`{"names":["browser"]}`), or lazy skills (`{"skills_query":"pdf"}` -> read SKILL.md with `view`).

In deferred mode, `loaded=true` tools become callable on your NEXT step (or immediately via returned instructions). Never guess unseen schemas.
Use `action` (e.g. `{"names":["browser"],"action":"click"}`) or `compact:true` for mega-tools to load only the needed sub-action schema; use `detail:"description"` or `detail:"schema"` (1-4 exact names, no query) for full definitions. Only enabled tools are returned; approvals and workspace limits still apply.
