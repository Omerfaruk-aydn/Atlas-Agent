Discover and load enabled deferred tools or lazy skills. Search by capability (`{"query":"browser screenshot"}`), exact names (`{"names":["browser"]}`), or lazy skills (`{"skills_query":"pdf"}` -> read SKILL.md with `view`).

Results are short summaries, not schemas. In deferred mode, results marked
loaded=true become callable on your NEXT step with their complete schemas;
then call the tool directly. Do not guess the arguments of a tool whose schema
you have not seen.

For full help without running a tool, use exact names and detail:
{"names":["browser"],"detail":"description"} returns its live instructions;
{"names":["tool_pipeline"],"detail":"schema"} includes the live input schema.
A loaded tool carries its complete definition from your next step, so long
descriptions and schemas come back here as a brief plus parameter names.
Detailed requests accept 1-4 names and no query. Only enabled tools appear.

Loading only makes a schema visible. It never runs the tool, grants a
permission or enables a disabled tool: approvals, hooks and workspace limits
still apply when you call it. Disabled tools and other agents' tools are never
returned. Example: {"query":"browser navigate click"} -> next step call browser.
